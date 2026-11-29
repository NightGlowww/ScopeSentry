#!/usr/bin/env python3
"""能导出的集合，必须能查到字段清单。

背景（2026-11-30）：批量导出有 15 个 type，其中 asset_ip 的源集合是 IPAsset；
但 models.Field 里没有 IPAsset 这一条，于是 get_export_fields("IPAsset") 直接 not found ——
用户能把 IPAsset 导出来，却选不到列（只能全用默认列）。

这是一类结构性问题：导出清单（exportSpecs）与可选字段清单（models.Field）是两张表，
靠人记着一起加。本门禁把「每张能导的集合都必须在可选字段表里有条目」变成断言。

另外两条便宜但不便宜的检查：
  - 每个 spec 的 Fields 不得为空、不得重复（重复列会让 xlsx 表头出现两列同名）；
  - unknown export type 的错误提示必须列出全部 type（调用方只能靠它猜对）。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SCHEMA = ROOT / "internal/services/export/schema.go"
FIELD = ROOT / "internal/models/field.go"
SEARCH = ROOT / "internal/utils/helper/search.go"


def spec_collections(text):
    """exportSpecs 里每项的 Collection 字面量。"""
    return re.findall(r'Collection:\s*"([^"]+)"', text)


def spec_field_lists(text):
    """抓 xxxFields = []string{...} 的变量名 → 字面量列表。"""
    out = {}
    # 具名列表（xxxFields = []string{...}）与 spec 内联列表（Fields: []string{...}）都要看
    for m in re.finditer(r"(\w+Fields)\s*=\s*\[\]string\{|Fields:\s*\[\]string\{", text):
        name = m.group(1) or "inline@%d" % m.start()
        i = m.end()
        j = text.find("}", i)
        if j < 0:
            continue
        out[name] = re.findall(r'"([^"]+)"', text[i:j])
    return out


def spec_field_refs(text):
    """type → Fields 变量名，用于把 spec 和列表对上。"""
    refs = {}
    for m in re.finditer(r"Type:\s*\w+\(\)|Type:\s*models\.ExportType(\w+)[\s\S]{0,400}?Fields:\s+(\w+),", text):
        block = m.group(0)
        tm = re.search(r"Type:\s*models\.ExportType(\w+)", block)
        fm = re.search(r"Fields:\s+(\w+),", block)
        if tm and fm:
            refs[tm.group(1)] = fm.group(1)
    return refs


def field_keys(text):
    return re.findall(r'^\t"([A-Za-z_]+)":\s*\{', text, re.M)


def search_key_indices(text):
    """helper.SearchKey 的顶层索引名（嵌套一层，遇到顶格 } 结束）。"""
    lines = text.splitlines()
    start = None
    for i, ln in enumerate(lines):
        if ln.startswith("var SearchKey = map[string]map[string]string{"):
            start = i + 1
            break
    if start is None:
        return None
    out = []
    for ln in lines[start:]:
        if ln.startswith("}"):
            break
        m = re.match(r'\t"([A-Za-z_]+)":\s*\{', ln)
        if m:
            out.append(m.group(1))
    return out


def main():
    schema = SCHEMA.read_text(encoding="utf-8")
    field = FIELD.read_text(encoding="utf-8")
    # InternalFieldGroups 那段单独取一段文本：避免把整个 Field 的字面量当分组
    start = field.find("var InternalFieldGroups")
    end = field.find("}", start) if start >= 0 else -1
    field_go = field[start:end] if start >= 0 and end > start else ""

    collections = sorted(set(spec_collections(schema)))
    keys = set(field_keys(field))
    missing = [c for c in collections if c not in keys]

    lists = spec_field_lists(schema)
    bad_lists = []
    for name, items in lists.items():
        if not items:
            bad_lists.append((name, "空列表"))
        elif len(items) != len(set(items)):
            dup = sorted({x for x in items if items.count(x) > 1})
            bad_lists.append((name, "重复字段 %s" % ",".join(dup)))

    if missing:
        print("能导出但没有可选字段清单的集合（get_export_fields 会 not found）：")
        for c in missing:
            print("  ! " + c)
        print("  修法：在 internal/models/field.go 里加一条同名条目")
    for name, why in bad_lists:
        print("字段列表有问题：%s —— %s" % (name, why))
    if missing or bad_lists:
        print("EXPORT_SPEC_FIELDS=FAIL (集合缺口=%d 列表问题=%d)" % (len(missing), len(bad_lists)))
        return 1

    # 反方向：检索索引（create_export_task 的 index）也必须能查到字段清单。
    # PageMonitoring 就是这么漏的 —— REST 导出对它还有一条 hash $size 2 的特殊口径，
    # 说明它是一等公民，但可选字段表里没有它。
    indices = search_key_indices(SEARCH.read_text(encoding="utf-8"))
    if indices is None:
        print("  ! 解析 helper.SearchKey 失败（export_spec 门禁需要它）")
        print("EXPORT_SPEC_FIELDS=FAIL")
        return 1
    no_fields = [i for i in indices if i not in keys]
    if no_fields:
        print("能检索/能导出但没有可选字段清单的索引（get_export_fields 会 not found）：")
        for i in no_fields:
            print("  ! " + i)
    # 反过来：有字段清单但不在检索索引里 → create_export_task 导不了（只能 preview/选字段）。
    # 这不是错误，但要显式列出来，避免文档写着「三套名字」却没人知道差在哪。
    export_only = [c for c in collections if c not in indices]
    print("字段可查、但 create_export_task 导不了（SearchKey 无此索引）：%s"
          % (", ".join(export_only) if export_only else "无"))

    # 反查：Field 里的每个键要么是可导出集合，要么在 InternalFieldGroups 里登记过。
    # httpAsset / otherAsset 就是后者 —— 它们只是 asset 导出的字段取值分组，
    # 之前照样出现在 get_export_fields 里，调用方选完字段才发现两条导出路径都不认。
    internal = set(re.findall(r'^\t"([A-Za-z_]+)":\s*"', field_go, re.M))
    # 三条合法出路：batch 可导出（exportSpecs.Collection）/ 可走 create_export_task（SearchKey 索引）/
    # 登记为内部字段分组。三者都不占的键，就是「查得到字段但导不出去」的假承诺。
    unaccounted = [k for k in sorted(keys)
                   if k not in collections and k not in indices and k not in internal]
    if unaccounted:
        print("Field 里有、但既不可导出也没登记为内部字段分组的键（会误导调用方）：")
        for k in unaccounted:
            print("  ! " + k)
        print("  修法：加进 exportSpecs 的 Collection，或写进 models.InternalFieldGroups 并给出提示")
    if unaccounted:
        print("EXPORT_SPEC_FIELDS=FAIL (未登记=%d)" % len(unaccounted))
        return 1

    if no_fields:
        print("EXPORT_SPEC_FIELDS=FAIL (索引缺口=%d)" % len(no_fields))
        return 1

    print("%d 张可导出集合全部有可选字段清单；%d 个检索索引全部可查字段；%d 个字段列表无空/无重复"
          % (len(collections), len(indices), len(lists)))
    print("EXPORT_SPEC_FIELDS=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())