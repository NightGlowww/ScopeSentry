#!/usr/bin/env python3
"""按需补测绘任务：挑出「还没扫过、且不是泛解析」的根域，用 default 档建任务。

两种候选来源，优先用外部根域清单（huntdeck scope 派生的全部在范围根域）：
  1. --roots-file（默认同目录 roots.txt）：每行一个根域，这是房源；
  2. 库内 subdomain 根域聚合（条数 >= 5），补充历史已有的根域。

用法：
  python3 mapping_feeder.py --local --limit 8 --max-queue 12 --dry-run
  python3 mapping_feeder.py --local --limit 8 --max-queue 12
本地跑（走 ssh）去掉 --local。

选根域规则（2026-11-29 修订）：
  1. 候选来自 roots.txt（外部清单，优先）+ 库内根域聚合（补充）；
  2. 排除 task.target 里出现过的根域（扫过的不重复扫，重复测绘实测几乎没有新产出）；
  3. 排除泛解析根域：库里 wildcard 标签占比 >= 50%，或从生产主机随机标签能解析出地址；
  4. 按清单顺序/条数倒序取前 limit 个，用 default（纯测绘档）建任务。

为什么要有它：根域重复测绘几乎没有新发现（实测 6 个已扫根域 10 分钟只多 13 条子域），
产出量级由「新根域的数量」决定。库内只有 189 个根域，外部清单有 2000+，所以清单是主房源。
"""
import argparse
import atexit
import signal
import datetime, json, os, random, subprocess, sys, time, urllib.request

from roots import looks_like_suffix, registrable

BASE = os.environ.get('SS_BASE', 'http://100.115.186.92:8082')
SSH = ['ssh', '-o', 'ConnectTimeout=25', os.environ.get('SS_SSH_HOST', 'prod-tx-sh-app-01')]
LOCAL = False
NODE_TASK_KEY = 'NodeTask:node-jp-01'
MONGO = ['docker', 'exec', '-i', 'scopesentry-mongodb', 'mongosh', 'ScopeSentry', '--quiet']


def _load_dotenv():
    """读取脚本同目录（或 SS_ENV_FILE）的 .env 文件，只做轻量 KEY=VALUE 解析。"""
    candidates = []
    if os.environ.get('SS_ENV_FILE'):
        candidates.append(os.environ['SS_ENV_FILE'])
    here = os.path.dirname(os.path.abspath(__file__))
    candidates.append(os.path.join(here, '.env'))
    candidates.append(os.path.abspath(os.path.join(here, '..', '..', '.env')))
    out = {}
    for path in candidates:
        if not path or not os.path.isfile(path):
            continue
        try:
            with open(path, 'r', encoding='utf-8', errors='ignore') as fh:
                for raw in fh:
                    line = raw.strip()
                    if not line or line.startswith('#') or '=' not in line:
                        continue
                    k, v = line.split('=', 1)
                    k = k.strip()
                    v = v.strip()
                    if len(v) >= 2 and ((v[0] == v[-1] == '"') or (v[0] == v[-1] == "'")):
                        v = v[1:-1]
                    if k and k not in out:
                        out[k] = v
        except OSError:
            continue
    return out


def _get_secret(keys, default=''):
    """按环境变量 -> .env -> 默认值的顺序取值，绝不回显凭据。"""
    for k in keys:
        v = os.environ.get(k)
        if v:
            return v
    env_map = _load_dotenv()
    for k in keys:
        v = env_map.get(k)
        if v:
            return v
    return default


def login(user=None, password=None):
    user = user or _get_secret(['SS_ADMIN_USER'], 'ScopeSentry')
    password = password or _get_secret(['SS_ADMIN_PASS'])
    if not password:
        raise RuntimeError('missing SS_ADMIN_PASS (set env var or .env next to mapping_feeder.py)')
    req = urllib.request.Request(BASE + '/api/user/login',
                                 data=json.dumps({'username': user, 'password': password}).encode(),
                                 method='POST', headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.load(resp)['data']['access_token']


def queue_depth():
    """当前节点队列长度：补任务前先看积压，堆太深就不投。"""
    import shlex
    redis_pass = _get_secret(['SS_REDIS_PASS', 'REDIS_PASSWORD'])
    if LOCAL:
        if redis_pass:
            p = subprocess.run(
                ['docker', 'exec', '-e', 'REDISCLI_AUTH=' + redis_pass,
                 'scopesentry-redis', 'redis-cli', '--no-auth-warning', 'LLEN', NODE_TASK_KEY],
                capture_output=True, text=True)
        else:
            p = subprocess.run(
                ['docker', 'exec', 'scopesentry-redis', 'sh', '-c',
                 'REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli --no-auth-warning LLEN "$1"',
                 '_', NODE_TASK_KEY],
                capture_output=True, text=True)
    else:
        if redis_pass:
            remote = ('IFS= read -r REDISCLI_AUTH; export REDISCLI_AUTH; '
                      'exec docker exec -i -e REDISCLI_AUTH scopesentry-redis '
                      'redis-cli --no-auth-warning LLEN ' + shlex.quote(NODE_TASK_KEY))
            p = subprocess.run(SSH + ['sh -c ' + shlex.quote(remote)],
                               input=redis_pass + '\n', capture_output=True, text=True)
        else:
            inner = 'REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli --no-auth-warning LLEN ' + shlex.quote(NODE_TASK_KEY)
            remote = 'docker exec scopesentry-redis sh -c ' + shlex.quote(inner)
            p = subprocess.run(SSH + [remote], capture_output=True, text=True)
    try:
        return int((p.stdout or '0').strip() or 0)
    except ValueError:
        return 0


def mongo_eval(js):
    import shlex
    mongo_user = _get_secret(['SS_MONGO_USER', 'MONGO_INITDB_ROOT_USERNAME'], 'admin')
    mongo_pass = _get_secret(['SS_MONGO_PASS', 'MONGO_PASS', 'MONGO_INITDB_ROOT_PASSWORD'])
    auth_js = (
        'const __u = process.env.SS_MU || process.env.MONGO_INITDB_ROOT_USERNAME || "admin";\n'
        'const __p = process.env.SS_MP || process.env.MONGO_INITDB_ROOT_PASSWORD || "";\n'
        'if (__p && !db.getSiblingDB("admin").auth(__u, __p)) { throw new Error("mongo auth failed"); }\n'
    )
    payload = auth_js + js + '\n'
    if LOCAL:
        cmd = ['docker', 'exec', '-i', '-e', 'SS_MU=' + mongo_user]
        if mongo_pass:
            cmd += ['-e', 'SS_MP=' + mongo_pass]
        cmd += ['scopesentry-mongodb', 'mongosh', 'ScopeSentry', '--quiet']
        p = subprocess.run(cmd, input=payload, capture_output=True, text=True)
    else:
        if mongo_pass:
            remote = ('IFS= read -r SS_MP; export SS_MP; export SS_MU=' + shlex.quote(mongo_user) + '; '
                      'exec docker exec -i -e SS_MU -e SS_MP scopesentry-mongodb mongosh ScopeSentry --quiet')
            p = subprocess.run(SSH + ['sh -c ' + shlex.quote(remote)],
                               input=mongo_pass + '\n' + payload, capture_output=True, text=True)
        else:
            remote = 'docker exec -i scopesentry-mongodb mongosh ScopeSentry --quiet'
            p = subprocess.run(SSH + [remote], input=payload, capture_output=True, text=True)
    return (p.stdout or p.stderr).strip()


def scanned_and_stats(rescan_days):
    """一次取回：最近 N 天内扫过的根域集合 + 库内根域的 (条数, wildcard 条数)。

    为什么是「最近 N 天」而不是「历史上扫过」：
    2026-12-03 实测，把「从没扫过」当唯一准入条件之后，可选池子迅速枯竭——
    库里 6~299 条子域的根域共 812 个，其中 7 天内扫过的就占了大多数，剩下的全是死域名，
    于是 feeder 只能往「库存 0」那批死域名里挑，平均产出 0 个资产。
    允许一个周期后重扫，池子立刻回来（当时可解锁 200 个有活口的根域）。
    """
    cutoff = (datetime.datetime.now() - datetime.timedelta(days=rescan_days)).strftime('%Y-%m-%d %H:%M:%S')
    js = ("const cut='" + cutoff + "';const scanned=new Set();db.task.find({creatTime:{$gte:cut}},{target:1}).forEach(t=>{"
          "(t.target||'').split('\\n').forEach(l=>{l=l.trim().toLowerCase();if(l)scanned.add(l);});});"
          "scanned.forEach(r=>print('S|'+r));"
          "db.subdomain.aggregate([{$match:{rootDomain:{$nin:[null,'']}}},"
          "{$group:{_id:'$rootDomain',n:{$sum:1},wc:{$sum:{$cond:[{$in:['wildcard',{$ifNull:['$tags',[]]}]},1,0]}}}}]).forEach("
          "r=>print('R|'+r._id+'|'+r.n+'|'+r.wc));")
    scanned, stats = set(), {}
    for line in mongo_eval(js).splitlines():
        s = line.strip()
        if s.startswith('S|'):
            v = s[2:].strip().lower()
            if v and '.' in v and ' ' not in v and '(' not in v:
                scanned.add(v)
        elif s.startswith('R|'):
            parts = s.split('|')
            if len(parts) == 4 and parts[2].isdigit() and parts[3].isdigit():
                stats[parts[1].strip().lower()] = (int(parts[2]), int(parts[3]))
    return scanned, stats


# 保留域名（RFC 2606 / 6761）：这些永远不该被当成测绘目标。
# 2026-12-03 实测：库里 example.com 有 8 条子域（来自早期接口测试），
# feeder 把它当成「6~19 档的合法候选」挑去扫了一遍 —— 纯浪费槽位。
# 测试残留会一直躺在库里，所以过滤必须做在选源这一层，而不是指望库里干净。
RESERVED_TLDS = ('test', 'example', 'invalid', 'localhost', 'local')
RESERVED_NAMES = ('example.com', 'example.net', 'example.org')


GIANT_STATE = os.path.join(os.path.dirname(os.path.abspath(__file__)), '.last_giant')
GIANT_INTERVAL = int(os.environ.get('GIANT_INTERVAL_MIN', '60')) * 60
# 大根域阈值。必须放在模块级：create_giant_if_due 是模块级函数，看不到 main() 里的局部变量。
# 2026-12-03 实测：原先写在 main() 里，播种那次改动让 create_giant_if_due 引用了它，
# 于是每轮 cron 都在 `NameError: name 'GIANT' is not defined` 处崩掉 —— feeder 静默停摆。
GIANT = 300


# 单实例锁。
#
# 2026-12-03 实测：一轮选源要跑 1-4 分钟（候选多时要逐个做 DNS/TCP/wildcard 探测），
# 而 cron 是每 5 分钟一次 —— 一旦某轮超时，下一轮会和它**重叠执行**，
# 两轮各自算了一遍「哪些根域没扫过」，于是同一个根域可能被建两次任务。
LOCK_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), '.feeder.lock')
LOCK_STALE_SEC = 8 * 60


DRY_RUN_FLAG = [False]


def _release_on_signal(signum, frame):
    release_lock()
    raise SystemExit(0)


def acquire_lock():
    """拿锁；拿到返回 True。超过 15 分钟的锁视为陈旧（进程被杀留下），直接接管。"""
    try:
        if os.path.exists(LOCK_FILE) and time.time() - os.path.getmtime(LOCK_FILE) < LOCK_STALE_SEC:
            return False
        with open(LOCK_FILE, 'w') as fh:
            fh.write(str(os.getpid()))
        # 进程正常退出时释放；异常退出则依赖 15 分钟的陈旧判定接管。
        atexit.register(release_lock)
        signal.signal(signal.SIGTERM, _release_on_signal)
        signal.signal(signal.SIGINT, _release_on_signal)
        return True
    except OSError:
        return True


def release_lock():
    try:
        os.unlink(LOCK_FILE)
    except OSError:
        pass


def main_guard():
    if not acquire_lock():
        print('another feeder run is in progress, skip')
        return True
    return False


def giant_slot_available():
    """慢车道节流：距上次放大根域至少 GIANT_INTERVAL 秒（默认 60 分钟）。

    为什么用文件时间戳而不是查库：大根域一旦派出去就进了 scanned（3 天窗口内不再选），
    这里只需要控制**派发频率**，避免一小时派出十几个把槽位全占住。
    """
    try:
        last = os.path.getmtime(GIANT_STATE)
        return (time.time() - last) >= GIANT_INTERVAL
    except OSError:
        return True


def mark_giant_picked():
    # dry-run 不写节流时间戳：dry-run 只是「看看会选什么」，不该影响真实派发节奏。
    # 2026-12-03 实测：我跑了一次 dry-run，它把 .last_giant 更新到当时，
    # 于是下一次真实派发被节流推迟了一小时。
    if DRY_RUN_FLAG[0]:
        return
    try:
        with open(GIANT_STATE, 'w') as fh:
            fh.write(str(int(time.time())))
    except OSError:
        pass


# 共享基础设施域名：它们的「子域」是**别人的租户**，不是这家公司的资产。
# 2026-12-03 实测 feeder 派出 amazonaws.com(14) —— 扫出来的只会是各种客户的 bucket，
# 既不是目标企业的资产，也会把队列塞满。和保留域名一样，在选源这一层挡掉。
INFRA_DOMAINS = (
    'amazonaws.com', 's3.amazonaws.com', 'cloudfront.net', 'azurewebsites.net',
    'cloudapp.net', 'trafficmanager.net', 'blob.core.windows.net', 'azureedge.net',
    'herokuapp.com', 'appspot.com', 'sharepoint.com', 'github.io', 'netlify.app',
    'vercel.app', 'pages.dev', 'workers.dev', 'fastly.net', 'akamaihd.net',
    'cloudflare.net', 'googleusercontent.com', 'storage.googleapis.com',
)


def is_infra(root):
    r = (root or '').strip().lower().rstrip('.')
    if not r:
        return True
    for base in INFRA_DOMAINS:
        if r == base or r.endswith('.' + base):
            return True
    return False


def is_reserved(root):
    r = (root or '').strip().lower().rstrip('.')
    if not r:
        return True
    for base in RESERVED_NAMES:
        if r == base or r.endswith('.' + base):
            return True
    if r.rsplit('.', 1)[-1] in RESERVED_TLDS:
        return True
    return r.endswith('.example') or r.endswith('.invalid') or r.endswith('.localhost')


# 公共后缀本身不是根域：清单里若混进 *.co.il 这类条目，会选出一个永远空跑的靶。
PUBLIC_SUFFIXES = {
    'co.il', 'com.au', 'net.au', 'org.au', 'co.uk', 'org.uk', 'ac.uk', 'gov.uk', 'co.jp', 'or.jp',
    'ne.jp', 'co.kr', 'or.kr', 'com.br', 'com.mx', 'com.ar', 'com.tr', 'com.sg', 'com.hk', 'com.tw',
    'com.cn', 'net.cn', 'org.cn', 'gov.cn', 'co.nz', 'co.za', 'co.in', 'co.id', 'com.my', 'com.ph',
    'com.vn', 'com.pk', 'com.eg', 'com.sa', 'com.ua', 'com.pl', 'co.at', 'or.at', 'co.no', 'co.il',
}


def ip_condensation():
    """按数据判断泛解析：一个根域的几千条子域落在极少数 IP 上，就是泛解析。

    为什么不能只靠随机标签探测（2026-11-29 实测）：getdelta.io / lansweeper.com /
    felixforus.ca / swapcard.com 的野生 CNAME 只挂在特定层级（如 *.portal.x.com），
    apex 下的随机标签解析不出来，探测判「干净」，于是这些根域被反复排进队列，
    每次扫出上万条同源子域，把队列和资产表都灌满。
    coinmarketcap.com 这类 apex 泛解析能被探测抓到，剩下这类只能靠数据形状。
    """
    js = ("db.subdomain.aggregate(["
          "{$match:{rootDomain:{$nin:[null,'']},ip:{$nin:[null,'']}}},"
          "{$group:{_id:{r:'$rootDomain',ip:'$ip'},n:{$sum:1}}},"
          "{$group:{_id:'$_id.r',ips:{$sum:1},hits:{$sum:'$n'}}}"
          "]).forEach(x=>print('I|'+x._id+'|'+x.ips+'|'+x.hits));")
    out = {}
    for line in mongo_eval(js).splitlines():
        s = line.strip()
        if not s.startswith('I|'):
            continue
        parts = s.split('|')
        if len(parts) == 4 and parts[2].isdigit() and parts[3].isdigit():
            out[parts[1].strip().lower()] = (int(parts[2]), int(parts[3]))
    return out


def wildcard_by_data(n, ips):
    """按数据形状判断泛解析（不依赖标签是否已回填）。

    2026-11-29 实测两组形状，两条都算：
      1. 极少数 IP 扛下全部子域：felixforus.ca 13654 条 / 2 个 IP；
      2. 子域数与 IP 密度失衡：getdelta.io 47156 / 596 = 79 条/IP、
         lansweeper.com 7113 / 74 = 96、swapcard.com 12186 / 8 = 1524、
         coinmarketcap.com 21032 / 592 = 35.5。
    合法的大根域不会这样：telenor.se 1153 / 400 = 2.9 条/IP、nubank.com.br 366 / 157 = 2.3。
    所以判据是「每条 IP 摊到的子域数」，而不是「IP 有多少个」。
    """
    if n < 100 or ips <= 0:
        return False
    per_ip = n / float(ips)
    if ips <= 3 and per_ip >= 50:
        return True
    return n >= 5000 and per_ip >= 20



# ---- 低产根域记忆（2026-11-30）----
#
# 实测（近 43 个 map-auto 任务）：6 个任务 stats.asset=0，其中 5 个连子域都只有 1~4 条 ——
# 这些根域解析得到，但基本没有资产面，白占一个并发槽位（节点 MAX_TASKS=3，一个槽位 ~20 分钟）。
# 记忆规则：任务跑完统计 asset<=0 且 subdomain<=2，就把它记进「低产」名单，默认 7 天内不再补。
#
# 为什么不是永久拉黑：根域会变（新上线、DNS 修好、泛解析撤掉），永久拉黑等于自己把房源删了。
def is_low_yield(asset, subdomain, inventory=None):
    """产出是否低到「不值得再排一次」。

    必须同时满足两条：本次任务零产出（asset<=0 且 subdomain<=2），
    **并且**该根域在库里的整体库存也很小（inventory 很小）。

    只按任务产出判断是错的（2026-11-30 实测）：atlassian.com 那次任务 stats 是 asset=0/sub=1，
    但库里这个根域有 64 条子域 / 107 个资产 —— 数据是别的任务发现的，这次只是「没有新增」。
    映射的价值正在于「过一段时间再扫能发现新东西」，把这类根域拉黑等于自断房源。

    缺数据不算低产：stats 没冻结时 asset/subdomain 是 None，按「不知道」处理；
    inventory 未知时同样不下结论。误拉黑一个真房源，比多跑一次贵得多。
    """
    if asset is None or subdomain is None:
        return False
    try:
        a = int(asset)
        s = int(subdomain)
    except (TypeError, ValueError):
        return False
    if a > 0 or s > 2:
        return False
    if inventory is None:
        return False
    try:
        inv = int(inventory)
    except (TypeError, ValueError):
        return False
    return inv <= 5


def low_yield_roots(days=7):
    """近 N 天内跑过、且产出落在低产形状的根域 → 原因说明。

    统计口径用任务冻结快照 stats（不是实时计数）：快照是任务收尾时算的，
    而实时计数会随去重/清理漂移，同一根域两次判断结果不同就没法解释。
    """
    since = (time.strftime('%Y-%m-%d %H:%M:%S', time.localtime(time.time() - days * 86400)))
    # 只认「已收尾且冻结过 stats」的任务：没跑完的任务 stats 是缺的，
    # 缺数据会被 n() 折成 0，看起来就像「零产出」——2026-11-30 实测就这么把
    # amazonaws.com / visa.com / temu.com 这些大站在投递几分钟后误判成低产。
    js = ("db.task.find({creatTime:{$gte:'%s'},name:/^map-/,status:3,stats:{$exists:true}}).forEach(function(t){"
          "var s=t.stats||{};"
          "function n(v){if(v&&typeof v==='object'&&v.low!==undefined)return v.low;return v||0;}"
          "var root=((t.target||'').split('\\n')[0]||'').trim().toLowerCase();"
          "var inv=root?db.subdomain.countDocuments({rootDomain:root}):0;"
          "if(root)print('L|'+root+'|'+n(s.asset)+'|'+n(s.subdomain)+'|'+(t.creatTime||'')+'|'+inv);"
          "});" % since)
    out = {}
    for line in mongo_eval(js).splitlines():
        s = line.strip()
        if not s.startswith('L|'):
            continue
        parts = s.split('|')
        if len(parts) != 6:
            continue
        root = parts[1].strip().lower()
        try:
            asset, sub, inv = int(parts[2]), int(parts[3]), int(parts[5])
        except ValueError:
            continue
        if root and is_low_yield(asset, sub, inv):
            out[root] = 'asset=%d sub=%d inventory=%d last=%s' % (asset, sub, inv, parts[4].strip())
    return out


def read_roots_file(path):
    if not path or not os.path.exists(path):
        return []
    out = []
    seen = set()
    with open(path, 'r', encoding='utf-8', errors='ignore') as fh:
        for line in fh:
            v = line.strip().lower()
            if not v or v.startswith('#') or '.' not in v or ' ' in v:
                continue
            if v in PUBLIC_SUFFIXES or v.startswith('www.'):
                continue
            # `com.do` / `co.cr` 这种整行就是后缀本身：DNS 检查能挡掉，但会白占候选位与一次解析。
            if looks_like_suffix(v):
                continue
            # 归并到可注册域：清单里同时出现 `x.com` 与 `a.x.com` 时不该算两个房源。
            g = registrable(v)
            if g and g not in seen:
                seen.add(g)
                out.append(g)
    return out


# ---- 服务端候选（2026-12-02）----
#
# 以前候选来自 roots.txt + 库内聚合，而库内聚合的归并是 Python 启发式（取最后两段 +
# 28 个多段后缀），与 PSL 不一致：`x.com.ro` / `y.com.ro` 会塌成假根域 `com.ro`。
# 同一个「还有多少没扫」，界面报 2047、feeder 能挑的却是另一批。
#
# 现在优先问服务端（POST /api/system/mapping-candidates，PSL 口径），失败再退回本地清单。
RESCAN_DAYS_ARG = [3]


def candidates_adaptive(limit):
    """先按配置的重扫窗口取候选；不够用时放宽到 1 天。

    为什么（2026-12-04）：3 天窗口的候选被吃干之后，队列掉到 1 条、feeder 只能去 roots.txt
    里捞小站（1944.pl 那种，产出≈0）。而同一时刻 1 天窗口有 500+ 条候选 ——
    差别只是「愿不愿意重扫一两天前扫过的根域」。

    宁可重扫，也不要空转：空转的槽位产出是 0，重扫至少能确认资产还在。
    """
    want = max(limit, 20)
    out = server_candidates(want)
    if len(out) < want // 4 and RESCAN_DAYS_ARG[0] > 1:
        wider = server_candidates(want, days=1)
        if len(wider) > len(out):
            print("  candidate pool thin (%d) -> widen rescan window to 1 day (%d)" % (len(out), len(wider)))
            out = wider
    return out


def server_candidates(limit, days=None):
    """返回 [(root, subs, wildcardPct)]；拿不到就返回空列表（不因此停摆）。"""
    try:
        token = login()
        # 必须带上重扫窗口：服务端默认会用「历史上扫过的全部目标」排除候选，
        # 那样任何扫过一次的根域（包括所有 300+ 大根域）永远进不了候选池。
        body = json.dumps({'limit': max(limit, 20), 'days': (days if days is not None else RESCAN_DAYS_ARG[0])}).encode()
        req = urllib.request.Request(BASE + '/api/system/mapping-candidates', data=body, method='POST',
                                     headers={'Content-Type': 'application/json',
                                              'Authorization': 'Bearer ' + token})
        with urllib.request.urlopen(req, timeout=90) as resp:
            data = json.load(resp).get('data') or {}
        out = []
        for it in data.get('items') or []:
            root = str(it.get('root') or '').strip().lower()
            if root:
                out.append((root, int(it.get('subdomains') or 0), int(it.get('wildcardPct') or 0)))
        return out
    except Exception as exc:  # 服务端不可用不该让补测绘停摆
        print('server candidates unavailable: %s' % exc)
        return []


def db_candidates(limit):
    """库内根域补充房源：按条数倒序，命中已扫/泛解析占优的在调用方过滤。

    归并口径（2026-12-02）：rootDomain 字段里混着 3 段主机名 —— `qaa.priceline.com`、
    `qab.priceline.com` 各自成行，会被当成两个「房源」分别派任务，而它们其实是同一个
    可注册域 priceline.com 的子域。实测库内 8329 个 rootDomain 归并后只有 2192 个
    可注册域（差 3.8 倍）。这里按可注册域合并条数后再排序，避免把子域当房源。
    """
    js = ("db.subdomain.aggregate([{$match:{rootDomain:{$nin:[null,'']}}},"
          "{$group:{_id:'$rootDomain',n:{$sum:1},wc:{$sum:{$cond:[{$in:['wildcard',{$ifNull:['$tags',[]]}]},1,0]}}}},"
          "{$match:{n:{$gte:5}}},{$sort:{n:-1}},{$limit:%d}]).toArray()"
          ".forEach(r=>print('C|'+r._id+'|'+r.n+'|'+r.wc));" % max(limit * 4, 200))
    merged = {}
    for line in mongo_eval(js).splitlines():
        s = line.strip()
        if not s.startswith('C|'):
            continue
        parts = s.split('|')
        if len(parts) == 4 and parts[2].isdigit() and parts[3].isdigit():
            key = registrable(parts[1])
            if not key:
                continue
            n, wc = int(parts[2]), int(parts[3])
            prev = merged.get(key, (0, 0))
            merged[key] = (prev[0] + n, prev[1] + wc)
    out = [(k, v[0], v[1]) for k, v in merged.items()]
    out.sort(key=lambda t: -t[1])
    return out


def apex_alive(root):
    """apex 和 www 都不解析的根域，扫一遍只会空产出（2026-11-29 实测：死域任务 1~2 分钟后零新增）。"""
    cmd = 'getent hosts %s >/dev/null 2>&1 || getent hosts www.%s >/dev/null 2>&1' % (root, root)
    if LOCAL:
        p = subprocess.run(cmd, shell=True, capture_output=True, text=True)
    else:
        p = subprocess.run(SSH + [cmd], capture_output=True, text=True)
    return p.returncode == 0


def http_alive(root, timeout=1.5):
    """apex 或 www 是否有活的 HTTP(S) 服务（TCP 连接，不走代理）。

    2026-12-03 实测：apex_alive 只看 DNS，mef.gov.mz 这类「能解析、但没有任何服务」的域名照样进队，
    跑 40 分钟后产出 0 子域 0 资产 —— 当天 15:00 之后 11 个零产出任务里 3 个是这种。
    端口扫描阶段对着一堆没有回应的 IP 等超时，是这些任务耗时 40 分钟的直接原因。
    """
    import socket
    # 只探三个最可能的入口，超时压到 1.5s：这个检查在候选循环里，慢一点就会拖住整轮选源。
    targets = [(root, 443), (root, 80), ('www.' + root, 443)]
    for h, port in targets:
        try:
            with socket.create_connection((h, port), timeout=timeout):
                return True
        except Exception:
            continue
    return False


def is_wildcard(root):
    label = 'sswc%d.%s' % (random.randint(10**6, 10**7), root)
    cmd = 'getent hosts %s >/dev/null 2>&1 && echo WILDCARD || echo CLEAN' % label
    if LOCAL:
        p = subprocess.run(cmd, shell=True, capture_output=True, text=True)
    else:
        p = subprocess.run(SSH + [cmd], capture_output=True, text=True)
    return 'WILDCARD' in p.stdout


def known_subdomains(root, limit=30):
    """取库里已知的子域列表，用来给大根域**播种**（默认 30 条，不是越多越好）。

    为什么需要：2026-12-03 实测 gitlab.com（库里已知 635 条子域）按「只给 apex」跑，
    14 分钟只产出 1 条子域、2 个资产 —— 子域枚举的公开数据源大面积 403，
    枚举环节一失败，后面所有阶段就没东西可扫。而库里的 635 条子域本来就是资产。
    """
    js = ("db.getSiblingDB('ScopeSentry').subdomain.find({rootDomain:'" + root +
          "'},{host:1}).limit(" + str(int(limit)) + ").forEach(function(d){print('H|'+d.host);});")
    out = []
    for line in mongo_eval(js).splitlines():
        s = line.strip()
        if s.startswith('H|'):
            h = s[2:].strip().lower()
            if h and '.' in h and ' ' not in h:
                out.append(h)
    return out


def create_task(tok, root, idx, prefix='map-auto-', targets=None):
    # 大根域用 `giant-` 前缀：服务端看到这个前缀会把任务插到队列**队首**。
    # 依据是单位槽位产出（300+ 档 5.3 资产/槽位分钟 vs 主力档 1.1），
    # 让大活排在 20 条快任务后面等 100 分钟是纯亏损。
    body = {'name': '%s%d-%d' % (prefix, int(time.time()), idx), 'target': targets or root, 'ignore': '',
            'template': 'default', 'allNode': True, 'node': [], 'project': [], 'duplicates': ''}
    req = urllib.request.Request(BASE + '/api/task/add', data=json.dumps(body).encode(), method='POST',
                                 headers={'Content-Type': 'application/json', 'Authorization': 'Bearer ' + tok})
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return json.load(resp).get('message')
    except Exception as e:
        return 'FAIL %s' % str(e)[:80]


def create_giant_if_due(args):
    """队列满时的慢车道出口：每小时最多派一个大根域（>=300 条已知子域）。

    只在「队列已满」这条早退路径里调用；正常路径的慢车道在 picked 里处理。
    大根域一旦派出就进 scanned（3 天窗口内不再选），所以这里只需控制频率。
    """
    if not giant_slot_available():
        return
    candidates = candidates_adaptive(max(args.limit * 40, 200))
    for root, subs, wc in sorted(candidates, key=lambda c: -c[1]):
        if subs < GIANT:
            continue
        if is_reserved(root) or is_infra(root) or is_wildcard(root):
            continue
        if wc >= 50:
            continue
        tok = login()
        if tok is None:
            return
        print('slow lane giant (queue full):', root, '(known subs %d)' % subs)
        seeds = known_subdomains(root)
        print('  giant seeds:', len(seeds))
        print(root, '->', create_task(tok, root, 0, prefix='giant-', targets='\n'.join([root] + seeds)))
        mark_giant_picked()
        return


def main():
    # dry-run 不拿锁：它不建任务，拿锁只会和 cron 互相干扰（而且被 timeout 杀掉会留下陈旧锁）。
    if not DRY_RUN_FLAG[0] and main_guard():
        return 0
    ap = argparse.ArgumentParser()
    ap.add_argument('--limit', type=int, default=8)
    ap.add_argument('--dry-run', action='store_true')
    ap.add_argument('--rescan-days', type=int, default=int(os.environ.get('RESCAN_DAYS', '3')),
                    help='同一根域多久之后允许重扫（天），默认 7')
    ap.add_argument('--local', action='store_true',
                    help='在生产机上直接跑（cron 用），不走 ssh')
    ap.add_argument('--max-queue', type=int, default=5,
                    help='节点队列积压达到这个数就不再补任务（默认 5）')
    ap.add_argument('--roots-file', default=None,
                    help='外部根域清单，默认脚本同目录 roots.txt')
    ap.add_argument('--low-yield-days', type=int, default=7,
                    help='低产根域的记忆窗口（天，默认 7；0 表示不记忆）')
    ap.add_argument('--include-low-yield', action='store_true',
                    help='无视低产记忆，照常排队（临时验证某个根域是否已恢复）')
    args = ap.parse_args()
    DRY_RUN_FLAG[0] = bool(args.dry_run)
    global SSH, LOCAL
    if args.local:
        SSH = []
        LOCAL = True
    depth = queue_depth()
    if depth >= args.max_queue:
        print('queue depth %d >= %d, skip feeding' % (depth, args.max_queue))
        # 队列满时**仍然**给慢车道一次机会：大根域不占快车道名额，而它每小时最多一条。
        # 2026-12-03 实测：队列长期在 18-20 条（等于上限），这条早退把慢车道彻底挡在门外，
        # 日志里 `slow lane giant` 一条都没有 —— 300+ 档（均产 216 资产）一次没跑过。
        create_giant_if_due(args)
        return 0
    # 只补到队列上限为止：limit 8 + 空队列一次灌 8 条会让队列瞬间越过上限，
    # 之后 15 分钟都因为越限而停摆（2026-11-29 实测 queue 9 -> 13）。
    headroom = args.max_queue - depth
    if args.limit > headroom:
        print('limit %d -> %d (queue headroom)' % (args.limit, headroom))
        args.limit = headroom
    roots_path = args.roots_file or os.path.join(os.path.dirname(os.path.abspath(__file__)), 'roots.txt')
    ext_roots = read_roots_file(roots_path)
    scanned, stats = scanned_and_stats(args.rescan_days)
    RESCAN_DAYS_ARG[0] = args.rescan_days
    ipstat = ip_condensation()
    # 低产记忆：最近跑过、产出落在「零资产 + 几乎零子域」的根域，短期内不再占槽位。
    # 6/43 的实测比例意味着每天有一两个槽位被这类根域吃掉，而槽位只有 3 个。
    low_yield = {} if args.low_yield_days <= 0 else low_yield_roots(args.low_yield_days)
    print('roots-file=%d scanned(last %dd)=%d known-roots=%d queue=%d' % (len(ext_roots), args.rescan_days, len(scanned), len(stats), depth))

    # 大根域单独放一条慢车道：已知子域 >=300 的根域，单个任务要跑几十分钟到几小时，
    # 一旦两个并发槽位都被它占住，整条流水线的完成数就归零（2026-11-29 实测：
    # telenor.se 627 条 + nubank.com.br 239 条同时开跑，一小时零任务完成、资产增长停滞）。
    # 新根域通常只有几条到几十条子域，跑得快、产出密度高，应该优先。
    # 「已知子域 1~5 条」这一段是产出洼地（2026-12-02 按库存分档实测，1182 个完成任务）：
    #   库存 0 条   → 202 个任务，均产出 89，零产出 29%
    #   库存 1~5 条 → 236 个任务，均产出 6.5，零产出 81%，低产 64%   ← 洼地
    #   库存 6~19   → 220 个任务，均产出 14，零产出 45%
    #   库存 20~99  → 323 个任务，均产出 37，零产出 23%
    #   库存 100+   → 221 个任务，均产出 60~159，零产出 11~28%
    # 直觉上「库存 0」像空域，其实那是「新发现、还没铺开」的房源，产出最高；
    # 卡在 1~5 条的多半是半死的域名，扫一遍只花槽位。
    DEAD_BAND = (1, 5)
    giants = [(r, stats[r][0]) for r in ext_roots if r not in scanned and stats.get(r, (0, 0))[0] >= GIANT]
    skipped_low = 0
    picked = []
    # 2026-12-03 实测推翻了两天前的判断：
    #
    #   把「roots.txt 里库内库存 0」放在第一优先，结果当天 138 个完成任务里，
    #   115 个落在（事后看）1~5 档、平均产出 **0** 个资产；全站资产产出从 12,628/6h
    #   掉到 3,781/6h（少 3.3 倍），而子域反而涨到 1.9 倍 —— 拿资产换子域，方向错了。
    #
    #   原因很朴素：那些「库存 0」的根域大多来自喂进来的清单，域名本身早就死了，
    #   扫一遍只能捞到几条子域。而库里已经有 6~299 条子域的根域是有活口的。
    #
    # 所以顺序改成：服务端 20~299 → 服务端 6~19 → roots.txt 6 条以上 → 
    # roots.txt 库存 0（只在名额没填满时兜底，不再优先）。
    # 第二优先：服务端给的候选（PSL 口径），已按 20~299 优先排序，带 wildcard 比例。
    # 服务端按「已知子域条数」倒序，前几名动辄上万条 —— 那是小时级的大活，该进慢车道，
    # 不能占满这一轮的并发槽位。所以这里要一个更大的池子（limit*40），小根域先挑，
    # 大根域收进 giants 交给后面的余量判断。
    #
    # 候选池的分档实况（2026-12-02 取前 500 条）：1~5 条 359 个、6~19 条 117 个、
    # 20~99 条 17 个、100~299 条 4 个、300+ 3 个 —— 洼地占了七成，而**产出最高的「库存 0」
    # 在库里根本不存在**（候选来自 subdomain 聚合，天然至少 1 条）。也就是说：
    # 「新发现、还没铺开」的房源只能来自外部清单（roots.txt），库内候选天生偏穷。
    # 所以顺序是：roots.txt 里库存 0 的 → 服务端 20~299 → 服务端 6~19 → roots.txt 其余。
    server_giants = []
    server_list = candidates_adaptive(max(args.limit * 40, 200))
    # **不要在这里重新排序**：服务端已经按「资产/子域」比值升序给出（2026-12-04 起），
    # 那个顺序才是我们要的——比值低=子域多但没探过。过去这里按「20~299 档优先 + 子域多」重排，
    # 会把服务端的排序完全覆盖，等于那项改动白做。
    #
    # 保留服务端顺序，只在下面按 band/wildcard 过滤即可。
    for root, subs, wc_pct in server_list:
        if len(picked) >= args.limit:
            break
        if is_reserved(root) or is_infra(root):
            continue
        if root in scanned or any(p[0] == root for p in picked):
            continue
        if not args.include_low_yield and root in low_yield:
            print('skip low-yield root: %s (%s)' % (root, low_yield[root]))
            skipped_low += 1
            continue
        if DEAD_BAND[0] <= subs <= DEAD_BAND[1]:
            print('skip dead-band root: %s (%d subs)' % (root, subs))
            continue
        if wc_pct >= 50:
            print('skip wildcard-by-tag root: %s (%d%%, %d subs)' % (root, wc_pct, subs))
            continue
        if subs >= GIANT:
            server_giants.append((root, subs))
            continue
        if not apex_alive(root):
            print('skip dead root:', root)
            continue
        if is_wildcard(root):
            print('skip wildcard root:', root)
            continue
        picked.append((root, subs))

    # 服务端候选里的大根域也进慢车道（roots.txt 里没有的新房源）
    for root, subs in server_giants:
        if root not in scanned and all(g[0] != root for g in giants):
            giants.append((root, subs))
    for root in ext_roots:
        # 服务端候选可能已经把名额用完了：这里先判断，不然后面 append 完再 break 会多放一个
        # （2026-12-02 实测 limit=3 却建了 4 个任务）。
        if len(picked) >= args.limit:
            break
        if is_reserved(root) or is_infra(root):
            continue
        if root in scanned:
            continue
        if not args.include_low_yield and root in low_yield:
            print('skip low-yield root: %s (%s)' % (root, low_yield[root]))
            skipped_low += 1
            continue
        n, wc = stats.get(root, (0, 0))
        if DEAD_BAND[0] <= n <= DEAD_BAND[1]:
            print('skip dead-band root: %s (%d subs)' % (root, n))
            continue
        if n >= GIANT:
            continue
        ips = ipstat.get(root, (0, 0))[0]
        if wildcard_by_data(n, ips):
            print('skip wildcard-by-data root: %s (%d subs / %d ips)' % (root, n, ips))
            continue
        if n and wc / float(n) >= 0.5:
            print('skip wildcard-tagged root: %s (%d/%d)' % (root, wc, n))
            continue
        if not apex_alive(root):
            print('skip dead root:', root)
            continue
        if is_wildcard(root):
            print('skip wildcard root:', root)
            continue
        picked.append((root, n))
        if len(picked) >= args.limit:
            break


    # 最后兜底：roots.txt 里库存 0 的根域。
    # 只在服务端候选与 roots.txt 有货根域都没填满名额时才用 —— 实测这一档平均产出 0。
    if len(picked) < args.limit:
        for root in ext_roots:
            if len(picked) >= args.limit:
                break
            if root in scanned or stats.get(root, (0, 0))[0] != 0:
                continue
            if not args.include_low_yield and root in low_yield:
                continue
            if not apex_alive(root):
                print('skip dead root:', root)
                continue
            # 库存 0 的候选额外要求「真的有 HTTP 服务」：只看 DNS 会放进一堆能解析但没有任何服务的死域名，
            # 它们会占着一个槽位跑满 40 分钟、产出 0（2026-12-03 实测占零产出任务的 3/11）。
            if not http_alive(root):
                print('skip no-http root:', root)
                continue
            if is_wildcard(root):
                print('skip wildcard root:', root)
                continue
            picked.append((root, 0))
    if len(picked) < args.limit:
        for root, n, wc in db_candidates(args.limit * 5):
            if len(picked) >= args.limit:
                break
            if root in scanned or any(p[0] == root for p in picked):
                continue
            if not args.include_low_yield and root in low_yield:
                print('skip low-yield root: %s (%s)' % (root, low_yield[root]))
                skipped_low += 1
                continue
            if n and wc / float(n) >= 0.5:
                continue
            ips = ipstat.get(root, (0, 0))[0]
            if wildcard_by_data(n, ips):
                print('skip wildcard-by-data root: %s (%d subs / %d ips)' % (root, n, ips))
                continue
            if is_wildcard(root):
                print('skip wildcard root:', root)
                continue
            picked.append((root, n))

    # 慢车道：大根域（>=300 条已知子域）单独放行，但不跟快车道抢槽位。
    #
    # 2026-12-03 实测：300+ 档均产 216 个资产，是当前档位（20~299 档均产 41）的 5 倍；
    # 但它们要占一个槽位好几个小时。原来的条件是「队列快见底才放」，而队列现在稳定在
    # 10-18 条，这个条件几乎永远不成立 —— 于是最肥的一档一条都没跑过。
    #
    # 改成**按小时节流**：每小时最多放一个，并写时间戳到 state 文件。
    # 这样 8 个槽位里最多 1-2 个被大根域占着，其余继续跑快车道。
    #
    # 不再要求 `len(picked) < args.limit`：快车道几乎总能把 limit 填满，
    # 于是大根域永远排不上（2026-12-03 实测：日志里一条 slow lane giant 都没有，
    # 而 300+ 档有 39 个可扫根域在等着）。慢车道每小时**额外**加一条，不占快车道名额。
    if giants and giant_slot_available():
        for root, n in giants:
            if root in scanned:
                print('skip already-scanned giant:', root)
                continue
            if is_infra(root) or is_reserved(root):
                print('skip infra/reserved giant:', root)
                continue
            if is_wildcard(root):
                print('skip wildcard giant:', root)
                continue
            print('slow lane giant:', root, '(known subs %d)' % n)
            picked.append((root, n))
            mark_giant_picked()
            break

    print('low-yield memory: %d root(s) known, %d skipped in this round' % (len(low_yield), skipped_low))
    print('picked:', picked)
    if args.dry_run or not picked:
        return 0
    tok = login()
    for i, (root, _n) in enumerate(picked):
        # picked 里的大根域（慢车道）同样用 giant- 前缀，让它插队首。
        pre = 'giant-' if _n >= GIANT else 'map-auto-'
        tg = None
        if pre == 'giant-':
            seeds = known_subdomains(root)
            print('  giant seeds:', len(seeds))
            tg = '\n'.join([root] + seeds)
        print(root, '->', create_task(tok, root, i, prefix=pre, targets=tg))
    return 0


if __name__ == '__main__':
    sys.exit(main())