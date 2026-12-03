#!/usr/bin/env bash
# 巡检一键版：按 docs/ops/PATROL_CHECKLIST.md 的五项依次检查并给出结论。
#
# 用法：SS_REDIS_PASS=xxx bash scripts/ops/patrol.sh
#
# 设计取舍：**只读**。任何异常只报告、不自动修 —— 今晚两次自伤都发生在「看到异常顺手改一下」。
set -uo pipefail

JUMP="dev-tx-sh-app-01"
APP="ubuntu@1.15.46.212"
NODE="prod-cb-tyo-app-01"

if [ -z "${SS_REDIS_PASS:-}" ]; then
  echo "需要 SS_REDIS_PASS（服务端 redis 密码）" >&2
  exit 2
fi

RC="redis-cli -a ${SS_REDIS_PASS} --no-auth-warning"

echo "== 1. 队列与运行中"
Q=$(ssh -o BatchMode=yes -o ConnectTimeout=20 -o ProxyJump="$JUMP" "$APP" "sudo -n docker exec scopesentry-redis ${RC} llen NodeTask:node-jp-01" | tr -d "\r")
R=$(ssh -o BatchMode=yes -o ConnectTimeout=20 -o ProxyJump="$JUMP" "$APP" "sudo -n docker exec scopesentry-redis ${RC} scard node:node-jp-01:runningTasks" | tr -d "\r")
echo "   queue=${Q:-?} running=${R:-?}"
case "${R:-0}" in ""|*[!0-9]*) echo "   ! 读不到 running";; *) [ "$R" -lt 6 ] && echo "   ! running 偏低（<6）";; esac
case "${Q:-0}" in ""|*[!0-9]*) echo "   ! 读不到队列";; *) [ "$Q" -lt 5 ] && echo "   ! 队列见底（<5）";; esac

echo "== 2. running 与节点自报是否一致"
NR=$(ssh -o BatchMode=yes -o ConnectTimeout=20 "$NODE" 'sudo docker logs --since 15m scopesentry-scan 2>&1 | grep "Running start value" | tail -1' | grep -oE "value: [0-9]+" | grep -oE "[0-9]+" | tail -1)
echo "   node=${NR:-unknown} redis=${R:-?}"
if [ -n "${NR:-}" ] && [ -n "${R:-}" ] && [ "${R:-0}" -gt 0 ]; then
  D=$(( NR > R ? NR - R : R - NR ))
  [ "$D" -gt 2 ] && echo "   ! 两者差 ${D}：检查节点是否有 task dispatcher started（快照 goroutine）"
fi

echo "== 3. 产出与质量（零产出率是最重要的健康指标）"
cd "$(dirname "$0")/../.." || exit 1
python3 scripts/ops/yield_report.py --hours 3 2>&1 | head -4

echo "== 4. pending 与队列比值（需 SS_BASE/SS_TOKEN 才能读，跳过则为可选）"
echo "   queue=${Q:-?}（pending 用 /api/system/mapping-status 的 queue.pending 对比；只涨不落才是泄漏）"

echo "== 5. 节点资源"
ssh -o BatchMode=yes -o ConnectTimeout=20 "$NODE" 'timeout 15 sudo docker stats --no-stream --format "cpu={{.CPUPerc}} mem={{.MemUsage}}" scopesentry-scan'
echo
echo "== 6. 配置漂移（同一个参数在多处出现时，值必须一致）"
SRV_NODE_CAP=$(ssh -o BatchMode=yes -o ConnectTimeout=20 -o ProxyJump="$JUMP" "$APP" 'sudo -n docker exec scope-sentry printenv TASK_QUEUE_MAX_PER_NODE' 2>/dev/null | tr -d "\r")
SRV_PREFIX_CAP=$(ssh -o BatchMode=yes -o ConnectTimeout=20 -o ProxyJump="$JUMP" "$APP" 'sudo -n docker exec scope-sentry printenv TASK_QUEUE_MAX_PER_PREFIX' 2>/dev/null | tr -d "\r")
FEED_CAP=$(ssh -o BatchMode=yes -o ConnectTimeout=20 -o ProxyJump="$JUMP" "$APP" 'crontab -l 2>/dev/null | grep -oE "\-\-max-queue [0-9]+" | head -1' 2>/dev/null | grep -oE "[0-9]+" | tr -d "\r")
echo "   队列上限：服务端=${SRV_NODE_CAP:-?} feeder=${FEED_CAP:-?}"
if [ -n "${SRV_NODE_CAP:-}" ] && [ -n "${FEED_CAP:-}" ] && [ "$SRV_NODE_CAP" != "$FEED_CAP" ]; then
  echo "   ! 队列上限两处不一致：feeder 比服务端保守会浪费缓冲（今晚踩过 20 vs 40）"
fi
echo "   同前缀上限：${SRV_PREFIX_CAP:-?}（应 >= 队列上限，否则大批量派发会被拒）"

echo "== 7. 节点模块并发（权威源是 Redis hash，不是本地文件）"
NODE_CFG=$(ssh -o BatchMode=yes -o ConnectTimeout=20 -o ProxyJump="$JUMP" "$APP" "sudo -n docker exec scopesentry-redis ${RC} hget node:node-jp-01 modulesConfig" 2>/dev/null | tr -d "\r")
AM=$(echo "$NODE_CFG" | grep -A1 "^assetMapping:" | grep -oE "[0-9]+" | head -1)
AH=$(echo "$NODE_CFG" | grep -A1 "^assetHandle:" | grep -oE "[0-9]+" | head -1)
MGC=$(echo "$NODE_CFG" | grep "^maxGoroutineCount:" | grep -oE "[0-9]+" | head -1)
echo "   maxGoroutineCount=${MGC:-?} assetMapping=${AM:-?} assetHandle=${AH:-?}"
case "${AM:-}" in ""|*[!0-9]*) ;; *) [ "$AM" -lt 10 ] && echo "   ! assetMapping=${AM} 偏低（<10）：这是 2026-12-04 之前的老值，单目标会跑十几分钟";; esac

echo "结论：只有带 ! 的项需要动；没有 ! 就不要改任何参数。"
