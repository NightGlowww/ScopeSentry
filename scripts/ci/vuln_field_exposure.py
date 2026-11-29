#!/usr/bin/env python3
"""漏洞「来路字段」必须暴露：写库的溯源字段，模型里必须声明，接口才拿得到。

背景（2026-11-30）：隔离区 confirm 之后，status=5 在界面上能看到，但
confirmedBy / confirmedAt / statusSource / released* 全部丢失 —— 这些键一直只写库，
models.Vulnerability 从来没有声明过。Go 只序列化声明过的字段，接口于是静默少一块。

为什么不做「全量键对比」：代码里 `jevDoc := bson.M{...}` 这类子文档、动作白名单
（"confirm"/"reject"）都会混进来，第一版实测 21 处假阳性，靠启发式收敛到 7 处也仍是噪声。
真正要守住的是一条**语义契约**：谁确认的、什么时候、自动还是人工、从哪儿放回来的 ——
这几个字段必须在模型里，才可能出现在接口与界面上。

双向检查：
  1) 这些字段确实还在被写（否则门禁会保护一个已死的字段）；
  2) 模型里确实声明了它们（否则写了也没人看得见）。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
MODEL = ROOT / "internal/models/vulnerability.go"
WRITERS = [
    ROOT / "internal/services/vulnverify/promote.go",
    ROOT / "internal/services/vulnverify/quarantine.go",
    ROOT / "internal/services/jev/judge.go",
    # 自动清理也会改核验状态（verifyState/verifyReason/verifiedAt）——
    # 少写一处写入方，门禁就会把活字段误报成「没人写」（本轮实测过一次）
    ROOT / "internal/services/vulnverify/autoclean/sweeper.go",
]

# 溯源字段：确认/核验/放回 的来路。新增写入口径时，把字段加到这里。
PROVENANCE = [
    "statusSource",
    "confirmedBy",
    "confirmedAt",
    "releasedFrom",
    "releasedBy",
    "releasedAt",
    "verifyState",
    "verifiedAt",
    "jev",
]


def model_text():
    return MODEL.read_text(encoding="utf-8")


def model_declares(text, key):
    # bson tag 或 json tag 任一包含该键即可（两边通常同名）
    return re.search(r'(bson|json):"%s[",]' % re.escape(key), text) is not None


def written_anywhere(key):
    for p in WRITERS:
        if not p.exists():
            continue
        if re.search(r'"%s"' % re.escape(key), p.read_text(encoding="utf-8")):
            return True
    return False


# 字段清单（对外可选/可导出）也必须带上溯源字段。
# 背景（2026-11-30 第二次踩）：模型声明了、接口也返回了，但 models.Field 的
# vulnerability 清单没跟上 —— get_export_fields 返回的还是旧 13 个字段，
# 用户在导出界面根本选不到 confirmedBy。声明 -> 返回 -> 可选，三段都要成立。
EXPOSURE = ["statusSource", "confirmedBy", "confirmedAt", "verifyState"]


def block_tokens(path, opener):
    """取 opener 开始到紧随其后的第一个右花括号之间的所有双引号字面量。"""
    if not path.exists():
        return None
    text = path.read_text(encoding="utf-8")
    i = text.find(opener)
    if i < 0:
        return None
    j = text.find("}", i)
    if j < 0:
        return None
    return re.findall(r'"([^"]+)"', text[i:j])


def exposure_gaps():
    """返回 (清单名, 缺哪些字段) 列表。"""
    gaps = []
    lists = [
        ("models.Field[vulnerability]",
         block_tokens(ROOT / "internal/models/field.go", '"vulnerability": {')),
        ("export vulnerabilityFields",
         block_tokens(ROOT / "internal/services/export/schema.go", "vulnerabilityFields = []string{")),
    ]
    for name, tokens in lists:
        if tokens is None:
            gaps.append((name, ["<清单不存在>"]))
            continue
        lack = [k for k in EXPOSURE if k not in tokens]
        if lack:
            gaps.append((name, lack))
    return gaps


def main():
    text = model_text()
    missing, dead = [], []
    for key in PROVENANCE:
        if not model_declares(text, key):
            missing.append(key)
        if not written_anywhere(key):
            dead.append(key)
    gaps = exposure_gaps()
    if missing:
        print("写库但模型里没声明的溯源字段（接口会静默丢掉）：")
        for k in missing:
            print("  ! " + k)
        print("  修法：加进 models.Vulnerability（bson/json tag 同名）")
    if dead:
        print("模型里声明了但没有任何写入方（门禁在保护死字段，应删掉或补写入）：")
        for k in dead:
            print("  ? " + k)
    for name, lack in gaps:
        print("字段清单缺溯源字段（导出/可选清单里看不到）：%s -> %s" % (name, ", ".join(lack)))
        print("  修法：把字段名补进该清单；export/schema.go 与 models/field.go 要一起改")
    if missing or dead or gaps:
        print("VULN_FIELDS=FAIL (missing=%d dead=%d 清单缺口=%d)"
              % (len(missing), len(dead), len(gaps)))
        return 1
    print("溯源字段 %d 个：写入方、模型声明、两条字段清单一致" % len(PROVENANCE))
    print("VULN_FIELDS=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
