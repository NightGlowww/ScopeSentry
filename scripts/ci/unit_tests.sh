#!/usr/bin/env bash
# 前端单测门禁：150 个用例（146 旧 + 本轮 4 个 ipRowHint）以前只在手工 npx vitest run 时跑过，
# 2026-11-30 发现有一条一直是红的（failReason 列表漏了 stalledNoProgress）——说明没进门禁的测试等于没有。
set -uo pipefail
# 用绝对根目录：脚本中途会 cd，再用相对路径就会解析到 frontend/scripts/ci 下面
# 这里不用 $(pwd)：本机 shell 的 pwd 被包了一层，会打印两行，ROOT 直接带上换行。
cd "$(dirname "$0")/../.." || exit 2
ROOT="$PWD"
cd "$ROOT/frontend" || exit 2
out=$(timeout 600 npx vitest run 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && printf '%s' "$out" | grep -q "Tests .* passed"; then
  printf '%s\n' "$out" | grep -E "Test Files|Tests " | tail -2
else
  printf '%s\n' "$out" | tail -25
  echo "UNIT_TESTS=FAIL"
  exit 1
fi

# 运维脚本的纯函数回归（mapping_feeder 的泛解析判据 / 低产记忆判据）：
# 这些判据写错会直接把真根域挡在门外，属于「静默少扫」，比跑挂更难发现。
cd "$ROOT/scripts/ops" || exit 2
pyout=$(python3 test_mapping_feeder.py 2>&1)
pyr=$?
if [ "$pyr" -eq 0 ]; then
  printf '%s\n' "$pyout" | tail -3 | head -2
  echo "FEEDER_TESTS=PASS"
else
  printf '%s\n' "$pyout" | tail -20
  echo "UNIT_TESTS=FAIL"
  exit 1
fi
echo "UNIT_TESTS=PASS"