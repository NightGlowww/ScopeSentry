# JP 扫描节点吞吐与启动治理（2026-12-01）

## 现象

- 21:26 起节点不再接新任务，队列 13 条待开始、排队 ETA 7 小时；`node-jp-01` 的内存停在 84%（13.27 GiB / 16 GiB），`/apps/data` 里出现多份 `goroutine-dump-*.txt`（节点自带的停滞转储），说明旧实例已经在打转。
- 重启后节点卡在启动：`UpdateDictionary load begin` 与 `WebFinger load begin` 各停 6 分钟以上，内存 120 MB、CPU 0.1%，SIGQUIT 抓栈显示主 goroutine 停在 `mongo-driver topology.connection.readWireMessage`。
- 同期从 JP 侧量链路：`ping 100.115.186.92` 20 包丢 5（25%）、后测 33% 丢包，RTT 240–1300 ms；同一台机上 mongosh 跑一次 `countDocuments` 要 5.4 s。

## 根因

1. **内存只涨不回**：节点容器 46 小时从启动涨到 13.5 GB（GOMEMLIMIT 11 GiB 没压住，RSS 超过软限），GC 抖动 + 子进程被挤，表现为扫描变慢、停滞转储。
2. **启动路径没有 deadline**：`configupdater.UpdateDictionary` → `mongodb.FindFilesByPattern` 用的是 `context.TODO()`，Mongo 读一旦在丢包链路上丢包就永久阻塞，启动流程整体停住 → 节点不注册 → 队列没人跑。同一个坑还有 `WebFinger` 等所有启动期查询。
3. **并发只有 3**：`MAX_TASKS=3`（多个取任务循环共享 `maxGoroutineCount` 目标池），而 6 核 8 核的机器在 3 个任务下 CPU 只用 24%。

## 改动

主机 `prod-cb-tyo-app-01`，compose `/opt/scopesentry/scan/compose.yaml`（备份 `compose.yaml.bak-*`）：

| 项 | 旧 | 新 |
|---|---|---|
| `GOMEMLIMIT` | 11GiB | 8GiB |
| `MAX_TASKS` | 3 | 6 |
| image | `scopesentry-scan-jp:nojarm-11291534` | `scopesentry-scan-jp:netfix-12011505` |

节点源码 `~/ss-scan`（上游 ScopeSentry-Scan 检出，非本仓库）：

- `internal/configupdater/configupdater.go`：`UpdateDictionary("all")` 在本地已有字典文件时直接跳过远端全量拉取（8.2 MB 走 Tailscale，每次重启重拉没有意义）；远端拉取加 90 s 硬超时。
- `internal/mongodb/mongodb.go`：客户端加 `ConnectTimeout 10s` / `SocketTimeout 60s` / `ServerSelectionTimeout 15s`，让丢包时的读失败退出（各 `Update*` 出错即 return，启动继续），而不是无限等。

## 效果（22:36–22:46 实测）

- 节点容器内存 13.27 GiB(84%) → **1.42 GiB(8.9%)**；CPU 24% → 328%（6 核限额内）。
- 并发任务 3 → **6**；20 分钟内模块级完成 8 个目标，收尾 5 个任务（22:34–22:38 一波），失败 0。
- 队列：待开始 17 → 13（其中 6 条实际在执行），净排空约 8 条/小时，供应 12/h。
- 4 次重启里被掐断的在跑任务全部由 resume hook 重投（`autoResumeCount` +1，进度保留 10–33%），**失败总数仍是 49，一条没新增**。

## 回滚

`cd /opt/scopesentry/scan && cp compose.yaml.bak-<ts> compose.yaml && docker compose up -d`（镜像回 `nojarm-11291534`）。源码改动在 `~/ss-scan` 未提交，`git checkout internal/configupdater/configupdater.go internal/mongodb/mongodb.go` 即回到上游版本（需重新 `scripts/build-image.sh`）。

## 仍未处理

- **链路本身**：JP↔TX 25–33% 丢包没修（节点侧只是加了超时兜底）。持续丢包会拖慢结果回传，建议换出口或为 Mongo/Redis 走专线/直连。
- **运行中状态失真**：节点声明 `runningTasks=6`，库里只有 1–2 条 `status=1`，其余顶着「待开始」。reconcile 的 promote 会写 1，但随后被别的写入覆盖回 0，需要单独定位（进度 80% 却「待开始」对使用者是误导）。
- 14 条 11-23 的 `huntdeck-*` 暂停任务（当时堵队列时停的）仍挂着，确认不要了可以删。
- 模板 `default` 的 `VulnerabilityScan`/`DirScan` 仍是空数组 + `SS_SKIP_MODULES` 关了爬虫/漏洞，漏洞面等于没开。
