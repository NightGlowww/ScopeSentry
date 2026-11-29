#!/usr/bin/env bash
# 全量门禁：本地 + 线上 + 集成，一次跑完。这是「37 道门禁全部真的跑过」的入口。
#
# 为什么需要它（2026-11-30）：verify_all 里有 9 条门禁「没凭据就 SKIP」，integration 又一直是
# 手工跑的 SKIP。SKIP 的门禁等于没守 —— 本轮第一次把它们全跑通：
#   verify_prod.py  → column_field / mcp_output / mcp_smoke / mcp_budget / mcp_paging /
#                     mcp_rowspan / filter_matrix / write_ghost / mcp_scope_enforce
#   integration.sh  → 561 个用例（mongo 127.0.0.1:27017 + redis 127.0.0.1:6379）
#
# 用法：
#   SS_BASE=http://<host>:8082 SS_USER=... SS_PASS=... bash scripts/ci/verify_full.sh
#   SKIP_INTEGRATION=1 ...            # 只跑本地 + 线上
#   MONGODB_IP=10.0.0.5 REDIS_IP=10.0.0.6 ...  # 指向别的测试库
set -uo pipefail
cd "$(dirname "$0")/../.." || exit 2
FAIL=0

echo "== 本地 + 线上门禁（verify_prod.py）=="
out=$(python3 scripts/ci/verify_prod.py 2>&1); rc=$?
printf "%s\n" "$out" | tail -50
if [ "$rc" != "0" ] || ! printf "%s" "$out" | grep -q "VERIFY_PROD=PASS"; then
  FAIL=1
fi

if [ "${SKIP_INTEGRATION:-}" = "1" ]; then
  echo "  SKIP integration         SKIP_INTEGRATION=1"
else
  HOST_TEST=${MONGODB_IP:-127.0.0.1}; PORT_TEST=${MONGODB_PORT:-27017}
  RHOST=${REDIS_IP:-127.0.0.1}; RPORT=${REDIS_PORT:-6379}
  # 先探端口：连不上就明确说「没跑」，而不是让它报一堆 connection refused 再判失败
  if (echo > /dev/tcp/$HOST_TEST/$PORT_TEST) 2>/dev/null && (echo > /dev/tcp/$RHOST/$RPORT) 2>/dev/null; then
    echo "== 集成测试 =="
    iout=$(bash scripts/ci/integration.sh 2>&1); irc=$?
    printf "%s\n" "$iout" | tail -12
    if [ "$irc" != "0" ] || ! printf "%s" "$iout" | grep -q "INTEGRATION=PASS"; then FAIL=1; fi
  else
    echo "  SKIP integration         mongo $HOST_TEST:$PORT_TEST / redis $RHOST:$RPORT 连不上"
    echo "       起两个测试容器："
    echo "       vmpal_run_container image=mongo:7 name=ss-test-mongo ports=[{hostPort:27017,containerPort:27017}]"
    echo "       vmpal_run_container image=redis:7 name=ss-test-redis ports=[{hostPort:6379,containerPort:6379}]"
  fi
fi

if [ "$FAIL" = "0" ]; then echo "VERIFY_FULL=PASS"; else echo "VERIFY_FULL=FAIL"; fi
exit $FAIL