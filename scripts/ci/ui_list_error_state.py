#!/usr/bin/env python3
"""列表页错误态覆盖率门禁。

背景（2026-11-30）：useTable 以前把加载失败吞成 console.log，界面表现为「空表格」，
用户分不清「没数据」和「加载失败」。已在 useTable 暴露 fetchError，资产页 11 个视图 + 8 个高频页已接线。

这条门禁不要求一次全接完，只要求**缺口不再变大**：
  · 统计所有用 useTable 的视图；
  · 统计其中绑了 empty-text / useEmptyHint / listEmptyText 的；
  · 缺口数 > BASELINE 就失败；缺口缩小则提示把 BASELINE 调小。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
VIEWS = ROOT / "frontend" / "src" / "views"

# 只允许下降：接线新的视图后把这里改成新的缺口数
BASELINE_MISSING = 23

MARKERS = ("empty-text", "useEmptyHint", "emptyText", "listEmptyText")


def main():
    total = 0
    wired = []
    missing = []
    for path in sorted(VIEWS.rglob("*.vue")):
        text = path.read_text(encoding="utf-8", errors="ignore")
        if "useTable(" not in text:
            continue
        total += 1
        rel = str(path.relative_to(ROOT))
        if any(m in text for m in MARKERS):
            wired.append(rel)
        else:
            missing.append(rel)
    print("用 useTable 的视图 %d 个：已接错误态 %d 个，缺口 %d 个（基线 %d）"
          % (total, len(wired), len(missing), BASELINE_MISSING))
    if len(missing) > BASELINE_MISSING:
        print("缺口变大，新增的视图没有接错误态：")
        for rel in missing[:12]:
            print("  ! " + rel)
        print("UI_LIST_ERROR_STATE=FAIL")
        return 1
    if len(missing) < BASELINE_MISSING:
        print("缺口比基线小，请把 BASELINE_MISSING 改成 %d（只许降不许升）" % len(missing))
    print("UI_LIST_ERROR_STATE=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())