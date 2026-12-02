#!/usr/bin/env python3
"""Vue 模板层的两类「编译得过、跑起来是错的」问题。

背景（2026-12-02）：

1) 属性前缀吃重：`<ElCol ::span="22">`。Vue 把 `::span` 解析成一个名叫 `:span` 的**普通属性**，
   而 `span` 这个 prop 从未被赋值 —— ElCol 退回默认 24 栅格。typecheck 只查类型、
   build:pro 只编译模板，两边都发现不了：页面上少掉的那 2 格谁也说不清什么时候没的。
   实测全站 13 个文件 14 处，全是资产页的分页栏。

2) 空列表也画分页：`<ElPagination :total="0">` 在 0 条数据时照样渲染，显示「共 0 条」，
   底下却是一片「暂无数据」的空表格 —— 用户看到的是两个互相矛盾的结论。

判据收得很窄，只抓这两类真实踩过的形态：
  - 属性名以 `::` 开头（双冒号）；
  - `frontend/src/views/**` 下的 `<ElPagination>`，开标签上既没有 `v-if` 也没有
    `hide-on-single-page`。`components/` 里的通用组件不在此列：Table.vue 已经用
    `paginationTotal > 0` 自己做了门；IconPicker 的分页数等于图标总数，不可能是 0。
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SRC = ROOT / "frontend/src"
VIEWS = SRC / "views"

# 属性名以双冒号开头：`::span=`、`::class=` 之类。前面必须是空白，避免把 `x::y` 之类的
# 正常表达式算进来。
BAD_ATTR = re.compile(r"\s::([A-Za-z][\w-]*)\s*=")
PAGINATION_OPEN = "<ElPagination"


def _tag_text(text, start):
    """从 `<ElPagination` 的 `<` 开始，扫到属性层级的 `>`。"""
    i = start
    quote = ""
    while i < len(text):
        ch = text[i]
        if quote:
            if ch == quote:
                quote = ""
        elif ch in "\"'":
            quote = ch
        elif ch == ">":
            return text[start : i + 1]
        i += 1
    return text[start:]


def check_attrs(path):
    text = path.read_text(encoding="utf-8", errors="ignore")
    bad = []
    for m in BAD_ATTR.finditer(text):
        line = text.count("\n", 0, m.start()) + 1
        bad.append((line, "::" + m.group(1)))
    return bad


def check_pagination(path):
    text = path.read_text(encoding="utf-8", errors="ignore")
    bad = []
    idx = 0
    while True:
        idx = text.find(PAGINATION_OPEN, idx)
        if idx < 0:
            break
        tag = _tag_text(text, idx)
        idx += len(PAGINATION_OPEN)
        if "v-if" in tag or "hide-on-single-page" in tag:
            continue
        line = text.count("\n", 0, idx) + 1
        bad.append((line, tag.splitlines()[0].strip()[:70]))
    return bad


def main():
    if not SRC.exists():
        print("VUE_TEMPLATE=FAIL 找不到 frontend/src")
        return 1
    attr_problems = []
    pag_problems = []
    scanned = 0
    for p in sorted(SRC.rglob("*.vue")):
        scanned += 1
        for line, name in check_attrs(p):
            attr_problems.append((p, line, name))
        if VIEWS in p.parents:
            for line, txt in check_pagination(p):
                pag_problems.append((p, line, txt))

    rc = 0
    if attr_problems:
        rc = 1
        print("属性名双冒号：Vue 会当成普通属性，绑定的 prop 永远不生效：")
        for p, line, name in attr_problems[:20]:
            print("  ! %s:%d  %s" % (p.relative_to(ROOT), line, name))
        print("  修法：去掉一个冒号（`::span` -> `:span`）")
    if pag_problems:
        rc = 1
        print("views 下的分页没有空态门：0 条数据时仍会渲染「共 0 条」：")
        for p, line, txt in pag_problems[:20]:
            print("  ! %s:%d  %s" % (p.relative_to(ROOT), line, txt))
        print("  修法：加 v-if=\"total > 0\"，或用 hide-on-single-page")
    if rc:
        print("VUE_TEMPLATE=FAIL (attr=%d pagination=%d)" % (len(attr_problems), len(pag_problems)))
        return 1
    print("%d 个 .vue 模板干净（无 ::属性，views 分页均有空态门）" % scanned)
    print("VUE_TEMPLATE=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
