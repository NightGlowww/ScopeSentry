#!/usr/bin/env python3
"""任务列表投影 vs 前端实际读的字段：防止「后端写了、投影漏了、界面永远看不到」。

背景（2026-11-30，同一天第三次踩）：列表接口用显式 projection 控制体积，
而新增字段（failCode/failParams、bindProject、reconcileNote）只写进库与 model，
忘了加进 projection —— 接口不报错、界面不报错，只是那个值永远是空。

判据（尽量少误报）：
  1) 从 services/task/task/task.go 里取投影的键集合；
  2) 从 models/task.go 里取模型真正有的字段名（json tag）；
  3) 从前端 views/... 里取 row.<field> 读法；
  4) 只报「模型有、前端读、投影没带上」的交集 —— 计算字段（queued/cmdFail 等）自然不进来。

登记例外：DETAIL_ONLY 里写明为什么该字段只在详情用、列表不需要。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SERVICE = ROOT / "internal/services/task/task/task.go"
MODEL = ROOT / "internal/models/task.go"
VIEWS = [
    ROOT / "frontend/src/views/Task/Task.vue",
    ROOT / "frontend/src/views/Dashboard/Analysis.vue",
    ROOT / "frontend/src/views/Project/detail/components/Tasks.vue",
]

# 只在详情/抽屉里读的字段：列表不需要带上它们（带上反而放大返回值）
DETAIL_ONLY = {
    "target", "ignore", "search", "targetIds", "targetNumber", "filter",
    "cycleType", "hour", "minute", "day", "week", "isStart", "lastTime", "nextTime",
    "duplicates", "type", "scheduledTasks",
}


def projection_keys():
    text = SERVICE.read_text(encoding="utf-8")
    m = re.search(r"projection\s*:?=\s*bson\.M\{(.*?)\n\t\}", text, re.S)
    if not m:
        return set()
    return set(re.findall(r'"([A-Za-z_][A-Za-z0-9_]*)":\s*1', m.group(1)))


def model_fields():
    text = MODEL.read_text(encoding="utf-8")
    fields = set()
    for line in text.splitlines():
        # 取 json tag；没有 json tag 的字段在 JSON 里就是 Go 字段名
        m = re.match(r"\s*([A-Z][A-Za-z0-9_]*)\s+[^`]+`bson:\"([^\"]+)\"", line)
        if not m:
            continue
        go_name, bson_name = m.group(1), m.group(2)
        # bson:"-" 是运行期填充的字段（queued / cmdFail / currentSince 等由 TaskProgress 写），
        # 库里没有这一列，投影带不带它都一样 —— 不参与比对，否则全是误报
        if bson_name == "-":
            continue
        jm = re.search(r'json:\"([^\"]+)\"', line)
        fields.add(jm.group(1).split(",")[0] if jm else go_name)
    return fields


def view_reads():
    used = set()
    for p in VIEWS:
        if not p.exists():
            continue
        text = p.read_text(encoding="utf-8", errors="ignore")
        used |= set(re.findall(r"\brow\.([A-Za-z][A-Za-z0-9_]*)", text))
        used |= set(re.findall(r"\brow\?\.([A-Za-z][A-Za-z0-9_]*)", text))
        used |= set(re.findall(r'\brow\[\"([A-Za-z][A-Za-z0-9_]*)\"\]', text))
    return used


def main():
    proj = projection_keys()
    model = model_fields()
    used = view_reads()
    if not proj or not model:
        print("TASK_PROJECTION=FAIL 解析失败（projection=%d model=%d）" % (len(proj), len(model)))
        return 1
    # 主键在投影里写的是 _id，JSON 里叫 id：两者等价，不能当成遗漏
    proj_effective = set(proj)
    if "_id" in proj_effective:
        proj_effective.add("id")
    missing = sorted((used & model) - proj_effective - DETAIL_ONLY)
    if missing:
        print("前端在列表里读、模型有、但投影没带上的字段：" )
        for f in missing:
            print("  ! " + f)
        print("  修法：把字段加进 services/task/task/task.go 的 projection；")
        print("  若确实只在详情用，登记到本脚本的 DETAIL_ONLY 并写明原因。")
        print("TASK_PROJECTION=FAIL (%d 处)" % len(missing))
        return 1
    print("投影 %d 个键 / 模型 %d 个字段 / 前端读 %d 个字段：无遗漏" % (len(proj), len(model), len(used)))
    print("TASK_PROJECTION=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())