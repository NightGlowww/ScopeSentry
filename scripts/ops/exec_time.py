#!/usr/bin/env python3
"""真实执行时长：TaskInfo:start:<id> → TaskInfo:time:<id>（在应用主机上跑）。

为什么需要（2026-12-05）：库里只有 creatTime（创建/入队）和 endTime，两者之差含排队。
队列 40 深时中位 70 分钟，而实际执行只有几分钟 —— 拿它当执行时长会误判性能。
节点现在在任务真正开始时写 TaskInfo:start，配合已有的 TaskInfo:time 才能算真实时长。
"""
import statistics
import subprocess
import sys
from datetime import datetime

PASS = 'ac6b0cf473fb8d23a0e13ff3'


def rcli(*args):
    cmd = ['sudo', '-n', 'docker', 'exec', 'scopesentry-redis', 'redis-cli', '-a', PASS, '--no-auth-warning'] + list(args)
    return subprocess.run(cmd, capture_output=True, text=True).stdout.strip()


def scan(pattern):
    return [k for k in rcli('--scan', '--pattern', pattern).splitlines() if k]


def fmt(delta):
    return '%.1f' % delta


def main():
    starts = scan('TaskInfo:start:*')
    rows = []
    for k in starts:
        tid = k.split(':', 2)[2]
        s = rcli('get', k)
        e = rcli('get', 'TaskInfo:time:' + tid)
        if not s or not e:
            continue
        try:
            d = (datetime.fromisoformat(e) - datetime.fromisoformat(s)).total_seconds() / 60.0
        except ValueError:
            continue
        if d >= 0:
            rows.append((tid, d))

    if not rows:
        print('no paired tasks yet (start=%d) — 任务还没跑完，等一轮再看' % len(starts))
        return 0

    durs = sorted(d for _, d in rows)
    n = len(durs)
    print('paired tasks: %d' % n)
    print('true exec time (min): median %s  p25 %s  p75 %s  min %s  max %s'
          % (fmt(statistics.median(durs)), fmt(durs[n // 4]), fmt(durs[n * 3 // 4]), fmt(durs[0]), fmt(durs[-1])))
    slow = sorted(rows, key=lambda r: -r[1])[:5]
    print('slowest: ' + ', '.join('%s=%smin' % (t[:8], fmt(d)) for t, d in slow))
    return 0


if __name__ == '__main__':
    sys.exit(main())
