#!/usr/bin/env python3
"""`<style>` 里不许出现 `//` 注释，除非这个 style 块声明了预处理器。

背景（2026-11-30）：给导出弹窗加一条 CSS 注释时写了 `// 字段区的问题要用错误色...`，
`pnpm run ts:check` 绿、vitest 绿、`verify_all` 绿，**到了 `pnpm build:pro` 才炸**：

  Error: Unexpected '/'. Escaping special characters with \\ may help.

原因：`<style scoped>` 没有 lang，按纯 CSS 解析，`//` 不是注释而是非法 token；
typecheck 只做类型检查、不编译模板与样式，所以整类错误都能穿过所有本地门禁。

判据：扫 frontend/src 下所有 .vue 的 <style> 块；块上没有 lang="less|scss|sass|styl" 时，
任何以 // 开头的行都算错。收得很窄 —— 只抓这一种真实踩过的写法，不试图当 CSS 解析器。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SRC = ROOT / "frontend/src"
PREPROC = re.compile(r'lang\s*=\s*"(less|scss|sass|styl|stylus)"')
# 必须顶格：SFC 的 <style> 是顶层块。第一版没加锚点，结果匹配到 FileLeak.vue 里
# 一句注释里的字面量 "<style scoped>"，把整段脚本当成样式块，误报 20 处。
STYLE_OPEN = re.compile(r"^<style([^>]*)>", re.M)


def check_file(path):
    text = path.read_text(encoding="utf-8", errors="ignore")
    bad = []
    for m in STYLE_OPEN.finditer(text):
        attrs = m.group(1) or ""
        if PREPROC.search(attrs):
            continue
        start = m.end()
        end = text.find("</style>", start)
        if end < 0:
            continue
        block = text[start:end]
        base_line = text.count("\n", 0, start) + 1
        for i, line in enumerate(block.splitlines()):
            if line.lstrip().startswith("//"):
                bad.append((base_line + i, line.strip()))
    return bad


def main():
    if not SRC.exists():
        print("STYLE_SYNTAX=FAIL 找不到 frontend/src")
        return 1
    problems = []
    scanned = 0
    for p in sorted(SRC.rglob("*.vue")):
        scanned += 1
        for line, txt in check_file(p):
            problems.append((p, line, txt))
    if problems:
        print("纯 CSS 的 <style> 块里出现 // 注释（build:pro 会直接失败）：")
        for p, line, txt in problems[:20]:
            print("  ! %s:%d  %s" % (p.relative_to(ROOT), line, txt[:80]))
        print("  修法：改成 /* ... */，或给 style 块加 lang=\"less\"")
        print("STYLE_SYNTAX=FAIL (%d 处)" % len(problems))
        return 1
    print("%d 个 .vue 的 style 块语法干净（无纯 CSS 的 // 注释）" % scanned)
    print("STYLE_SYNTAX=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())