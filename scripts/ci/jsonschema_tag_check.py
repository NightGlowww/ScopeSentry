#!/usr/bin/env python3
"""`jsonschema:"..."` 的第一个 token 里不能有 `=`。

规则来自 go-sdk 用的 jsonschema-go（v0.4.x, infer.go）：

    var disallowedPrefixRegexp = regexp.MustCompile("^[^ \\t\\n]*=")

也就是「第一个空白之前的字符串里出现 = 就 panic」——它是留给未来 `WORD=value` 默认值语法的护栏。

背景（2026-11-30）：给 create_export_task 写描述时用了「（>= 只支持数值比较；…）」，
第一个空白前面那段是 `搜索表达式，语法同列表页搜索框（>=`，含 = → go-sdk 直接 panic →
addTool 的 recover 把整条工具**静默跳过**：tools/list 里没有它，客户端只看到 unknown tool，
而本地 31 道门禁全绿。

注意别过度收紧：`空 = 用默认模板` 这种第一个 token 不含 = 的写法是合法的（线上 8 处都在正常工作），
把它们判错只会制造噪音。所以这里严格照抄上面那个正则。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SRC_FILES = [ROOT / "internal/mcp/tools.go"] + sorted((ROOT / "internal/mcp").glob("tools_*.go"))
FIRST_TOKEN_EQ = re.compile(r"^[^ \t\n]*=")


def main():
    bad = []
    total = 0
    for path in SRC_FILES:
        if not path.exists():
            continue
        src = path.read_text(encoding="utf-8")
        for m in re.finditer(r'jsonschema:"([^"]*)"', src):
            total += 1
            tag = m.group(1)
            if FIRST_TOKEN_EQ.match(tag):
                line = src.count("\n", 0, m.start()) + 1
                bad.append((path.name, line, tag.split()[0] if tag.split() else tag, tag[:70]))
    if bad:
        print("这些 jsonschema tag 的第一个 token 含 '='，go-sdk 会 panic、工具被静默跳过：")
        for name, line, first, ctx in bad[:15]:
            print("  ! %s:%d  first=%r  %s" % (name, line, first, ctx))
        print('  修法：把第一个空白之前的 = 去掉（「大于等于」写成文字，或加个空格/换说法）')
        print("JSONSCHEMA_TAG=FAIL (%d 处 / %d 个 tag)" % (len(bad), total))
        return 1
    print("%d 个 jsonschema tag 的第一个 token 都不含 =" % total)
    print("JSONSCHEMA_TAG=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())