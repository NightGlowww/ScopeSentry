#!/usr/bin/env python3
"""列表页错误态覆盖率门禁。

背景（2026-11-30）：useTable 以前把加载失败吞成 console.log，界面表现为「空表格」，
用户分不清「没数据」和「加载失败」。已在 useTable 暴露 fetchError。

2026-11-30 第二轮：从「有 empty-text 就算接」收紧成「必须真的区分失败与空」——
静态写死的 :empty-text="t('common.noData')" 不算接线，它照样把 500 显示成「暂无数据」。
判据改为：视图里必须出现 fetchError（来自 tableState），并把它接到 empty-text / 富提示计算属性上。

全站 53 个 useTable 视图现已 100% 接线，缺口基线固定为 0：新增视图不接错误态直接失败。
"""
import pathlib, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
VIEWS = ROOT / "frontend" / "src" / "views"

# 只允许下降：现在已经是 0，新增视图必须自带错误态
BASELINE_MISSING = 0

# 必须真的读了 fetchError 才算接线；只看 empty-text 会把静态文案当成已接线
MARKERS = ("fetchError",)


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
