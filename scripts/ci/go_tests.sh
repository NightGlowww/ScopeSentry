#!/usr/bin/env bash
# Go 单测门禁。
#
# 背景（2026-11-30）：verify_all 的 go 这一项一直只跑 build + vet，**TestXxx 从未进门禁**。
# 结果是「模板核心模块口径」这类断言早就红了也没人知道——口径改了、测试还在按旧口径断言。
# 这里跑全量 go test（需要 Mongo/Redis 的集成用例会自己 skip），有 FAIL 就挂。
set -uo pipefail
cd "$(dirname "$0")/../.." || exit 2
out=$(timeout 900 go test ./... 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && ! printf '%s' "$out" | grep -q "^FAIL"; then
  printf '%s\n' "$out" | grep -c "^ok" | sed 's/^/  通过包数: /'
  echo "GO_TESTS=PASS"
else
  printf '%s\n' "$out" | grep -E "^(FAIL|--- FAIL)" | head -20
  echo "GO_TESTS=FAIL"
  exit 1
fi
