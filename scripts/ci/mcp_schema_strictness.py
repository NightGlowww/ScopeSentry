#!/usr/bin/env python3
"""MCP 入参 schema 严格度检查：防止「Go 类型合法、生成的 jsonschema 却把真实输入挡在门外」。

2026-11-30 的两次翻车都在这条线上：
  1. `map[string]map[string]string` → additionalProperties:{type:object}，
     真实模板里某模块参数是 null，传进来直接在校验层被打回；
  2. 想宽松点改成 `json.RawMessage` → mcp-go 当成 []byte，
     schema 变 `{type:[null,array], items:integer}`，传对象立刻类型错。

这条门禁只做一件确定的事：把「会让 schema 比现实更严」的入参类型找出来，要求显式豁免（写清理由），
否则就改成 map[string]any + 手写转换。它不看返回值、不跑服务，纯静态。
"""

import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
TOOLS = ROOT / "internal" / "mcp" / "tools.go"

# 允许出现、但必须写明理由的例外：{"结构体.字段": "为什么安全"}
ALLOW = {
    # 过滤条件是「键 → 值列表」，值必须是数组是业务语义的一部分（传 null 表示不过滤这条键，
    # 调用方直接省略该键即可），不会挡掉合法输入。2026-11-30 复核。
    "createExportTaskInput.Filter": "键→值列表，null 用「省略该键」表达",
    "createScanTaskInput.Filter": "键→值列表，同上",
    "createScanTemplateInput.Modules": "模块→插件 hash 列表，空模块用省略表达",
    "listAssetsInput.Filter": "键→值列表，同上",
    "countAssetsInput.Filter": "键→值列表，同上",
    "assetDistributionInput.Filter": "键→值列表，同上",
    "deleteAssetsBySearchInput.Filter": "键→值列表，语义与 list_assets 一致（null 用「省略该键」表达）",
    # 例子：
    # "fooInput.Raw": "只在内部解码，从未作为 tools/call 入参暴露",
}

# 这些 Go 类型生成出来的 schema 一定比「任意 JSON」更严
RISKY = [
    (r"json\.RawMessage", "RawMessage 被当成 []byte：schema 变 bytes 数组，对象/字符串都会被拒"),
    (r"map\[string\]map\[", "嵌套 map：additionalProperties 只接受对象，null/字符串会被拒"),
    # map[string]any / map[string]string 这类标量值 map 是安全的：前者生成 additionalProperties:true，
    # 后者只是把值限定成字符串，不会挡掉合法对象。真正危险的是「值本身是结构体/嵌套 map」。
    (r"map\[string\](?!any|string\b|int\b|int64\b|int32\b|float64\b|bool\b|json\.Number\b)[A-Za-z_\[\*]",
     "map 到结构体/指针/切片：schema 只接受该形状，null 会被拒"),
    (r"\[\]byte", "[]byte：schema 变整数数组，base64 字符串会被拒"),
]


def struct_blocks(src):
    """粗略切出 `type XxxInput struct { ... }` 块（tools.go 里格式固定，够用）。"""
    out = {}
    for m in re.finditer(r"^type (\w+) struct \{$", src, re.M):
        name = m.group(1)
        start = m.end()
        depth = 1
        i = start
        while i < len(src) and depth:
            if src[i] == "{":
                depth += 1
            elif src[i] == "}":
                depth -= 1
            i += 1
        out[name] = src[start:i]
    return out


def field_type(line):
    """从 `\tName  type  `json:...`` 里取 type 部分。"""
    body = line.split("`")[0]
    parts = body.split()
    if len(parts) < 2:
        return ""
    return " ".join(parts[1:])


def main():
    src = TOOLS.read_text(encoding="utf-8")
    blocks = struct_blocks(src)
    inputs = {k: v for k, v in blocks.items() if k.endswith("Input")}
    hits = []
    for name, body in sorted(inputs.items()):
        for line in body.splitlines():
            line = line.strip()
            if not line or line.startswith("//"):
                continue
            typ = field_type(line)
            if not typ:
                continue
            fname = line.split()[0]
            for pattern, why in RISKY:
                if re.search(pattern, typ):
                    key = "%s.%s" % (name, fname)
                    if key in ALLOW:
                        break
                    hits.append((key, typ, why))
                    break
    if hits:
        print("以下 MCP 入参类型会让生成的 schema 比现实更严：")
        for key, typ, why in hits:
            print("  ! %-40s %-34s %s" % (key, typ[:34], why))
        print("做法：改成 map[string]any + 手写转换（null 跳过），或在脚本 ALLOW 里写明为什么安全")
        print("MCP_SCHEMA_STRICT=FAIL (%d 处)" % len(hits))
        return 1
    print("MCP_SCHEMA_STRICT=PASS（%d 个 Input 结构，0 处过严类型）" % len(inputs))
    return 0


if __name__ == "__main__":
    sys.exit(main())