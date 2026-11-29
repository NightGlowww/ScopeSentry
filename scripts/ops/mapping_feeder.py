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
import argparse, json, os, random, subprocess, sys, time, urllib.request

BASE = 'http://100.115.186.92:8082'
SSH = ['ssh', '-o', 'ConnectTimeout=25', 'prod-tx-sh-app-01']
LOCAL = False
NODE_TASK_KEY = 'NodeTask:node-jp-01'
MONGO = ['docker', 'exec', 'scopesentry-mongodb', 'mongosh', '-u', 'admin', '-p',
         'a873b84b7830de8b6bc296ee', '--authenticationDatabase', 'admin', 'ScopeSentry', '--quiet']


def login(user='ScopeSentry', password='Ss-Hi9xGw448BHS'):
    req = urllib.request.Request(BASE + '/api/user/login',
                                 data=json.dumps({'username': user, 'password': password}).encode(),
                                 method='POST', headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.load(resp)['data']['access_token']


def queue_depth():
    """当前节点队列长度：补任务前先看积压，堆太深就不投。"""
    p = subprocess.run(SSH + ['docker', 'exec', 'scopesentry-redis', 'redis-cli',
                              '-a', 'ac6b0cf473fb8d23a0e13ff3', '--no-auth-warning',
                              'LLEN', NODE_TASK_KEY], capture_output=True, text=True)
    try:
        return int((p.stdout or '0').strip() or 0)
    except ValueError:
        return 0


def mongo_eval(js):
    # ssh 会把剩余参数拼成一条远端 shell 命令，所以 JS 必须整体做 shell 引用，
    # 否则 JS 里的括号和引号会被远端 bash 吃掉（2026-11-29 实测：print('a|12') 直接语法错）。
    import shlex
    if LOCAL:
        # 本机直跑：把 mongosh 和命令分开传，绝不能拼成一条字符串当可执行文件
        # （2026-11-29 实测：--local 下拼串报 OSError: File name too long）。
        p = subprocess.run(MONGO + ['--eval', js], capture_output=True, text=True)
    else:
        remote = ' '.join(MONGO) + ' --eval ' + shlex.quote(js)
        p = subprocess.run(SSH + [remote], capture_output=True, text=True)
    return (p.stdout or p.stderr).strip()


def scanned_and_stats():
    """一次取回：已扫根域集合 + 库内根域的 (条数, wildcard 条数)。"""
    js = ("const scanned=new Set();db.task.find({},{target:1}).forEach(t=>{"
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


def read_roots_file(path):
    if not path or not os.path.exists(path):
        return []
    out = []
    with open(path, 'r', encoding='utf-8', errors='ignore') as fh:
        for line in fh:
            v = line.strip().lower()
            if not v or v.startswith('#') or '.' not in v or ' ' in v:
                continue
            if v in PUBLIC_SUFFIXES or v.startswith('www.'):
                continue
            out.append(v)
    return out


def db_candidates(limit):
    """库内根域补充房源：按条数倒序，命中已扫/泛解析占优的在调用方过滤。"""
    js = ("db.subdomain.aggregate([{$match:{rootDomain:{$nin:[null,'']}}},"
          "{$group:{_id:'$rootDomain',n:{$sum:1},wc:{$sum:{$cond:[{$in:['wildcard',{$ifNull:['$tags',[]]}]},1,0]}}}},"
          "{$match:{n:{$gte:5}}},{$sort:{n:-1}},{$limit:%d}]).toArray()"
          ".forEach(r=>print('C|'+r._id+'|'+r.n+'|'+r.wc));" % max(limit * 4, 200))
    out = []
    for line in mongo_eval(js).splitlines():
        s = line.strip()
        if not s.startswith('C|'):
            continue
        parts = s.split('|')
        if len(parts) == 4 and parts[2].isdigit() and parts[3].isdigit():
            out.append((parts[1].strip().lower(), int(parts[2]), int(parts[3])))
    return out


def apex_alive(root):
    """apex 和 www 都不解析的根域，扫一遍只会空产出（2026-11-29 实测：死域任务 1~2 分钟后零新增）。"""
    cmd = 'getent hosts %s >/dev/null 2>&1 || getent hosts www.%s >/dev/null 2>&1' % (root, root)
    if LOCAL:
        p = subprocess.run(cmd, shell=True, capture_output=True, text=True)
    else:
        p = subprocess.run(SSH + [cmd], capture_output=True, text=True)
    return p.returncode == 0


def is_wildcard(root):
    label = 'sswc%d.%s' % (random.randint(10**6, 10**7), root)
    cmd = 'getent hosts %s >/dev/null 2>&1 && echo WILDCARD || echo CLEAN' % label
    if LOCAL:
        p = subprocess.run(cmd, shell=True, capture_output=True, text=True)
    else:
        p = subprocess.run(SSH + [cmd], capture_output=True, text=True)
    return 'WILDCARD' in p.stdout


def create_task(tok, root, idx):
    body = {'name': 'map-auto-%d-%d' % (int(time.time()), idx), 'target': root, 'ignore': '',
            'template': 'default', 'allNode': True, 'node': [], 'project': [], 'duplicates': ''}
    req = urllib.request.Request(BASE + '/api/task/add', data=json.dumps(body).encode(), method='POST',
                                 headers={'Content-Type': 'application/json', 'Authorization': 'Bearer ' + tok})
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return json.load(resp).get('message')
    except Exception as e:
        return 'FAIL %s' % str(e)[:80]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--limit', type=int, default=8)
    ap.add_argument('--dry-run', action='store_true')
    ap.add_argument('--local', action='store_true',
                    help='在生产机上直接跑（cron 用），不走 ssh')
    ap.add_argument('--max-queue', type=int, default=5,
                    help='节点队列积压达到这个数就不再补任务（默认 5）')
    ap.add_argument('--roots-file', default=None,
                    help='外部根域清单，默认脚本同目录 roots.txt')
    args = ap.parse_args()
    global SSH, LOCAL
    if args.local:
        SSH = []
        LOCAL = True
    depth = queue_depth()
    if depth >= args.max_queue:
        print('queue depth %d >= %d, skip feeding' % (depth, args.max_queue))
        return 0
    # 只补到队列上限为止：limit 8 + 空队列一次灌 8 条会让队列瞬间越过上限，
    # 之后 15 分钟都因为越限而停摆（2026-11-29 实测 queue 9 -> 13）。
    headroom = args.max_queue - depth
    if args.limit > headroom:
        print('limit %d -> %d (queue headroom)' % (args.limit, headroom))
        args.limit = headroom
    roots_path = args.roots_file or os.path.join(os.path.dirname(os.path.abspath(__file__)), 'roots.txt')
    ext_roots = read_roots_file(roots_path)
    scanned, stats = scanned_and_stats()
    ipstat = ip_condensation()
    print('roots-file=%d scanned=%d known-roots=%d queue=%d' % (len(ext_roots), len(scanned), len(stats), depth))

    # 大根域单独放一条慢车道：已知子域 >=300 的根域，单个任务要跑几十分钟到几小时，
    # 一旦两个并发槽位都被它占住，整条流水线的完成数就归零（2026-11-29 实测：
    # telenor.se 627 条 + nubank.com.br 239 条同时开跑，一小时零任务完成、资产增长停滞）。
    # 新根域通常只有几条到几十条子域，跑得快、产出密度高，应该优先。
    GIANT = 300
    giants = [(r, stats[r][0]) for r in ext_roots if r not in scanned and stats.get(r, (0, 0))[0] >= GIANT]
    picked = []
    for root in ext_roots:
        if root in scanned:
            continue
        n, wc = stats.get(root, (0, 0))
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

    if len(picked) < args.limit:
        for root, n, wc in db_candidates(args.limit * 5):
            if len(picked) >= args.limit:
                break
            if root in scanned or any(p[0] == root for p in picked):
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

    # 慢车道：只有在队列快见底（余量 >= 一半上限）时才放一个大根域进去占坑，
    # 让「空闲的并发槽位」被大根域吃掉，而不是让它把两条车道都堵死。
    if len(picked) < args.limit and giants and args.max_queue - depth >= max(2, args.max_queue // 2):
        for root, n in giants:
            if is_wildcard(root):
                print('skip wildcard giant:', root)
                continue
            print('slow lane giant:', root, '(known subs %d)' % n)
            picked.append((root, n))
            break

    print('picked:', picked)
    if args.dry_run or not picked:
        return 0
    tok = login()
    for i, (root, _n) in enumerate(picked):
        print(root, '->', create_task(tok, root, i))
    return 0


if __name__ == '__main__':
    sys.exit(main())
