#!/usr/bin/env python3
"""检查「前端源码是否比 cmd/main/static 里的产物新」。

为什么需要（2026-12-04）：部署脚本只重建 Go 二进制，前端产物以 embed.FS 嵌在 cmd/main/static。
我改了 locales/*.ts 却没跑 pnpm build:pro，提交+部署全绿，**产物里从来没有那句文案**。
验证方式是 grep 部署后的二进制才发现（源码里有、产物里没有）。

这条检查把那次教训变成门禁：只要 frontend/src 下有比静态产物更新的文件，就 FAIL，
提示先 `pnpm run build:pro` 并拷贝。
"""
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
SRC = os.path.join(ROOT, "frontend", "src")
MARK = os.path.join(ROOT, "cmd", "main", "static", "index.html")


def newest(path):
    newest_t = 0.0
    for base, _dirs, files in os.walk(path):
        for f in files:
            p = os.path.join(base, f)
            try:
                t = os.path.getmtime(p)
            except OSError:
                continue
            if t > newest_t:
                newest_t = t
    return newest_t


def main():
    if not os.path.isdir(SRC):
        print("FRONTEND_SYNC=SKIP（没有 frontend/src）")
        return 0
    if not os.path.isfile(MARK):
        print("FRONTEND_SYNC=FAIL 找不到 cmd/main/static/index.html；前端产物没生成")
        return 1
    src_t = newest(SRC)
    build_t = os.path.getmtime(MARK)
    if src_t > build_t + 1:
        print("FRONTEND_SYNC=FAIL frontend/src 比 cmd/main/static 新，产物是旧的")
        print("  修：cd frontend && pnpm run build:pro && rm -rf cmd/main/static/* && cp -R frontend/dist-pro/. cmd/main/static/")
        return 1
    print("FRONTEND_SYNC=PASS（产物不旧于源码）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
