# 节点侧补丁：循环级停滞看门狗（2026-12-02）

`2026-12-02-loop-watchdog.patch` 打在扫描节点仓库（`/root/ss-scan`，不是本仓库）：

```
cd /root/ss-scan && git apply --3way /path/to/2026-12-02-loop-watchdog.patch
export PATH=$PATH:/usr/local/go/bin
go build -ldflags "-s -w" -o /tmp/ScopeSentry-Scan ./cmd/ScopeSentry/main.go
cp /tmp/ScopeSentry-Scan /opt/scopesentry/scan/build/
cd /opt/scopesentry/scan && docker build -q -t scopesentry-scan-jp:watchdog-242 build
# compose.yaml: image 指向新 tag，并设 STALL_TIMEOUT_MIN=30 / LOOP_STALL_TIMEOUT_MIN=180
docker compose up -d
```

## 为什么

节点的停滞看门狗原本只跟踪**一个** `activeTaskID`（单值 atomic，后写覆盖前写），
并用**全局** `progress.Last()` 判断有没有进展。`MAX_TASKS=6` 之后：两条循环卡死在任务里，
另外四条持续刷新全局时间戳 —— 「停滞」永远不成立，节点从 6 个槽位慢慢退化到 4 个、3 个，
只能靠人重启（2026-12-02 实测：重启后 2 小时掉回 4）。

补丁改成按**循环下标**打点：某条循环不再 `BeatLoop` 就由它自己负责，与别的循环无关。

## 阈值是怎么定的（这一步踩过坑）

第一版直接复用了 `STALL_TIMEOUT_MIN`（这台机当时是 10 分钟），结果两小时重启 8 次：
**单个任务跑 20~90 分钟是常态**（实测中位 46 分钟、P90 61 分钟，一次 subdomain 模块单独跑过 89 分钟），
循环在任务里不回到外层 ticker 完全正常。冷启动还要重载 POC 约 15 分钟，比原来的慢退化更糟。

现在的口径：

| 信号 | 阈值 | 判什么 |
|---|---|---|
| `STALL_TIMEOUT_MIN` | 30 分钟 | 进程级：全局没有任何进展 |
| `LOOP_STALL_TIMEOUT_MIN` | 180 分钟 | 单条循环：既不取任务、也没取到过目标 |
| 服务端 `node_slots_idle` | 15 分钟（3 次检查） | 槽位没跑满但队列有货 —— 慢退化交给告警，不杀进程 |

「取到一个目标」也算打点：多目标任务在推进时不该被判停滞。
