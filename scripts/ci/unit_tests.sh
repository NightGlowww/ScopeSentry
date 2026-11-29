#!/usr/bin/env bash
# 前端单测门禁：150 个用例（146 旧 + 本轮 4 个 ipRowHint）以前只在手工 npx vitest run 时跑过，
# 2026-11-30 发现有一条一直是红的（failReason 列表漏了 stalledNoProgress）——说明没进门禁的测试等于没有。
set -uo pipefail
cd "$(dirname "$0")/../../frontend" || exit 2
out=$(timeout 600 npx vitest run 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && printf '%s' "$out" | grep -q "Tests .* passed"; then
  printf '%s\n' "$out" | grep -E "Test Files|Tests " | tail -2
  echo "UNIT_TESTS=PASS"
else
  printf '%s\n' "$out" | tail -25
  echo "UNIT_TESTS=FAIL"
  exit 1
fi