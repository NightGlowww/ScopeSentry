#!/usr/bin/env bash
# 部署 + 验证一条命令：把「部署成功 ≠ 功能没坏」变成可重复的动作。
#
# 为什么需要（2026-11-30）：这一轮里出现过「冒烟 PASS、32 道本地门禁绿，但线上某个工具已经静默消失」
# 和「行跨度被预算裁剪砍断」——两者的共同点是**只有对着线上跑才看得见**。
# verify_all 的 9 条线上门禁 + mcp_rowspan/mcp_registry 这类断言，必须每次部署后都真的跑一遍。
#
# 用法：
#   SS_BASE=http://<host>:8082 SS_USER=... SS_PASS=... bash scripts/ci/deploy_and_verify.sh
#   SKIP_DEPLOY=1 ...   # 只验证，不重新部署（排查时用）
#   DEPLOY_HOST=dev-tx-sh-app-01 DEPLOY_CMD="bash ~/ss-build/deploy.sh main" 可覆盖
set -uo pipefail
cd "$(dirname "$0")/../.." || exit 2

HOST=${DEPLOY_HOST:-dev-tx-sh-app-01}
CMD=${DEPLOY_CMD:-bash ~/ss-build/deploy.sh main}
FAIL=0

# 0) 工作区必须是干净的，且 HEAD 已经在远端 —— 否则部署的和你验证的不是同一份代码
if [ -n "$(git status --porcelain)" ]; then
  echo "  ! 工作区有未提交改动，先提交再部署（否则验证的不是你手上的代码）"
  git status --porcelain | head -5
  echo "DEPLOY_VERIFIED=FAIL"
  exit 1
fi
if ! git diff --quiet origin/HEAD HEAD 2>/dev/null; then
  echo "  ! HEAD 未推送（origin/HEAD 落后），远端 deploy 拉不到这次提交"
  echo "DEPLOY_VERIFIED=FAIL"
  exit 1
fi

# 1) 部署（ssh 偶发被掐断，重试几次）
if [ "${SKIP_DEPLOY:-}" = "1" ]; then
  echo "== 跳过部署（SKIP_DEPLOY=1）=="
else
  echo "== 部署到 $HOST =="
  OK=0
  for i in 1 2 3 4 5; do
    out=$(ssh -o ConnectTimeout=20 -o ServerAliveInterval=15 "$HOST" "$CMD" 2>&1)
    if printf "%s" "$out" | grep -q "result=PASS"; then
      printf "%s\n" "$out" | tail -4
      OK=1
      break
    fi
    echo "  --- 第 $i 次尝试未通过 ---"
    printf "%s\n" "$out" | tail -4
    sleep 8
  done
  if [ "$OK" != "1" ]; then
    echo "DEPLOY_VERIFIED=FAIL（部署本身没通过）"
    exit 1
  fi
fi

# 2) 验证：本地 32 道 + 线上 9 条
echo "== 部署后验证 =="
vout=$(python3 scripts/ci/verify_prod.py 2>&1); vrc=$?
printf "%s\n" "$vout" | grep -E "^(  OK|  FAIL|  SKIP)" | tail -40
if [ "$vrc" != "0" ] || ! printf "%s" "$vout" | grep -q "VERIFY_PROD=PASS"; then FAIL=1; fi

if [ "$FAIL" = "0" ]; then echo "DEPLOY_VERIFIED=PASS"; else echo "DEPLOY_VERIFIED=FAIL"; fi
exit $FAIL