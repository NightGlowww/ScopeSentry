#!/usr/bin/env python3
"""按需补测绘任务：挑出「今天没扫过、且不是泛解析」的根域，用 default 档建任务。

用法（在本地跑，通过 ssh + 管理 API 操作生产）：
  python3 scripts/ops/mapping_feeder.py --limit 6 --dry-run
  python3 scripts/ops/mapping_feeder.py --limit 6

选根域规则（2026-11-29 固化）：
  1. 候选来自 subdomain 集合的根域聚合（条数 >= 5）；
  2. 排除今天已经在任务里扫过的根域（task.creatTime >= 今天，逐行解析 target）；
  3. 排除泛解析根域：库里 wildcard 标签占比 >= 50%，或从生产主机随机标签能解析出地址；
  4. 剩余按条数倒序取前 limit 个，用 default（纯测绘档，无目录扫描/漏洞扫描）建任务。

为什么要有它：根域重复测绘几乎没有新发现（实测 6 个已扫根域 10 分钟只多 13 条子域），
产出量级由「新根域的数量」决定。手动一个个建不现实，所以把它固化成脚本。
"""
import argparse, json, subprocess, sys, urllib.request

BASE = 'http://100.115.186.92:8082'
SSH = ['ssh', '-o', 'ConnectTimeout=25', 'prod-tx-sh-app-01']
# --local：直接在本机（生产机）上跑，不再 ssh 自己。定时任务用这个模式。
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
    remote = ' '.join(MONGO) + ' --eval ' + shlex.quote(js)
    p = subprocess.run(SSH + [remote], capture_output=True, text=True)
    return (p.stdout or p.stderr).strip()


def candidates(limit):
    js = ("const d=new Date();const pad=n=>(n<10?'0':'')+n;"
          "const today=d.getFullYear()+'-'+pad(d.getMonth()+1)+'-'+pad(d.getDate())+' 00:00:00';"
          "const recent=new Set();db.task.find({creatTime:{$gte:today}},{target:1}).forEach(t=>{"
          "(t.target||'').split('\\n').forEach(l=>{l=l.trim().toLowerCase();if(l)recent.add(l);});});"
          "const rows=db.subdomain.aggregate([{$match:{rootDomain:{$nin:[null,'']}}},"
          "{$group:{_id:'$rootDomain',n:{$sum:1},wc:{$sum:{$cond:[{$in:['wildcard',{$ifNull:['$tags',[]]}]},1,0]}}}},"
          "{$match:{n:{$gte:5}}},{$sort:{n:-1}},{$limit:300}]).toArray();"
          "rows.filter(r=>!recent.has(String(r._id).toLowerCase())&&(r.wc/r.n)<0.5)"
          ".slice(0,%d).forEach(r=>print(r._id+'|'+r.n));" % (limit * 3))
    out = []
    # mongosh 在 --eval 里会把脚本本身回显到 stdout，必须按「根域|数字」的形状严格过滤，
    # 否则会把脚本源码当成候选（2026-11-29 实测踩过）。
    for line in mongo_eval(js).splitlines():
        s = line.strip()
        if s.count('|') != 1:
            continue
        root, n = s.split('|')
        if not n.isdigit() or '.' not in root or ' ' in root or '(' in root:
            continue
        out.append((root, int(n)))
    return out


def is_wildcard(root):
    label = 'sswc%d.%s' % (__import__('random').randint(10**6, 10**7), root)
    p = subprocess.run(SSH + ['getent hosts %s >/dev/null && echo WILDCARD || echo CLEAN' % label],
                       capture_output=True, text=True)
    return 'WILDCARD' in p.stdout


def create_task(tok, root, idx):
    import time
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
    ap.add_argument('--limit', type=int, default=6)
    ap.add_argument('--dry-run', action='store_true')
    ap.add_argument('--local', action='store_true',
                    help='在生产机上直接跑（cron 用），不走 ssh')
    ap.add_argument('--max-queue', type=int, default=5,
                    help='节点队列积压达到这个数就不再补任务（默认 5）')
    args = ap.parse_args()
    global SSH, LOCAL
    if args.local:
        SSH = []
        LOCAL = True
    depth = queue_depth()
    if depth >= args.max_queue:
        print('queue depth %d >= %d, skip feeding' % (depth, args.max_queue))
        return 0
    cand = candidates(args.limit)
    picked = []
    for root, n in cand:
        if is_wildcard(root):
            print('skip wildcard root:', root)
            continue
        picked.append((root, n))
        if len(picked) >= args.limit:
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