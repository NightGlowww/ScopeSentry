#!/usr/bin/env python3
"""列表筛选器三方对齐：service 的 ListOptions 每个字段，REST 与 MCP 都必须真的接上。

背景（2026-12-02）：`task.ListOptions` 早就有 Status / Node / Sort 三个字段，
REST /api/task/list 与界面的状态筛选也一直在用，**只有 MCP 的 list_tasks 没接**。
于是「现在有几条在排队」这种队列排障的第一句话，Agent 只能拉全量自己在客户端数——
而同样的信息在网页上是点一下的事。

这类「后端支持、某个入口忘了接」的漂移不会报错，也不会被任何现有门禁发现：
typecheck 只管类型，接口覆盖门禁只管「有没有人调」，没人管「参数有没有接全」。

判据（静态、可重复）：
  1. 读 services/task/task 里 type ListOptions 的字段名；
  2. REST handler 必须出现 req.<字段>（models.ListRequest 与 ListOptions 同名）；
  3. MCP 的 listTasksInput 必须出现 <字段>（input.<字段> 被传给 ListOptions）；
任何一处缺失都失败，并说明缺的是哪一侧。
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SERVICE = ROOT / "internal/services/task/task/task.go"
REST = ROOT / "internal/api/handlers/task/task.go"
MCP = ROOT / "internal/mcp/tools.go"


def list_option_fields(src):
    m = re.search(r"type ListOptions struct \{(.*?)\n\}", src, re.S)
    if not m:
        return None
    fields = []
    for line in m.group(1).splitlines():
        line = line.strip()
        if not line or line.startswith("//"):
            continue
        fm = re.match(r"([A-Z][A-Za-z0-9_]*)\s", line)
        if fm:
            fields.append(fm.group(1))
    return fields


def main():
    for p in (SERVICE, REST, MCP):
        if not p.exists():
            print("TASK_FILTER_PARITY=FAIL 找不到 %s" % p.relative_to(ROOT))
            return 1
    fields = list_option_fields(SERVICE.read_text())
    if not fields:
        print("TASK_FILTER_PARITY=FAIL 解析不出 ListOptions 字段")
        return 1
    rest_src = REST.read_text()
    mcp_src = MCP.read_text()

    missing_rest = [f for f in fields if ("req." + f) not in rest_src]
    missing_mcp = [f for f in fields if ("input." + f) not in mcp_src]

    if missing_rest or missing_mcp:
        if missing_rest:
            print("REST 侧没接上 ListOptions 的字段：%s" % ", ".join(missing_rest))
            print("  修法：handlers/task 的 List 里把它们从 models.ListRequest 传给 task.ListOptions")
        if missing_mcp:
            print("MCP 侧没接上 ListOptions 的字段：%s" % ", ".join(missing_mcp))
            print("  修法：listTasksInput 加同名字段，并在 listTasks 里传给 task.ListOptions")
        print("TASK_FILTER_PARITY=FAIL (%d 个字段，REST 缺 %d / MCP 缺 %d)"
              % (len(fields), len(missing_rest), len(missing_mcp)))
        return 1

    print("ListOptions 的 %d 个筛选字段 REST 与 MCP 都接上了：%s"
          % (len(fields), ", ".join(fields)))
    print("TASK_FILTER_PARITY=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
