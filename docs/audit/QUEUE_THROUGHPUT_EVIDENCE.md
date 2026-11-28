# 队列吞吐决策的量化依据

> 用途：给「DirScan 做成可选档位 / `maxTaskNum` 1→2」这个决定提供数据。
> 采集方式：只读调用生产 `/api/node`、`/api/task/`、`/api/task/progress/info`，
> 以及一次性读取 Redis 里 `NodeTask:<node>` 的原始载荷（确认队列条目到底带哪些模块）。
> 采集时间：2026-11-29。**本文件不含任何建议性改动，决定权在 YG。**

## 0. 先纠正一条旧结论

本文件早期版本写过「DirScan 出现率 0/30 → 把它做成可选档位省不到时间」。
**这条已经不成立。** 那份统计来自更早的一批已完成任务，那批任务的载荷里没有目录扫描；
现在的队列条目逐条带 DirScan，而且真的会跑：

```
node-jp-01 / campaign.superdrug.com（2026-11-29 实测，同一目标的模块链）
  AssetMapping       05:23:59 → 05:24:14   0.3 min
  URLScan            05:24:04 → 05:24:22   0.3 min
  DirScan            05:24:04 → 05:31:38   7.5 min   ← 在跑
  VulnerabilityScan  05:24:05 → 05:31:41   7.6 min   ← 在跑
```

两个重模块并行跑，单目标合计约 8.4 分钟。所以「nuclei 占 97%」和「DirScan 不跑」
这两个此前的口径都不能再用了：它们是历史快照，不是当前 workload。

## 1. 队列里现在排的是什么

2026-11-29 直接读 `LRANGE NodeTask:node-jp-01`（5 条）：

| 载荷里的模块 | 条数 |
| --- | ---: |
| DirScan | 5/5 |
| VulnerabilityScan（nuclei） | 0/5 |

也就是说：**当前积压全是目录扫描任务，没有一条跑 nuclei**。
界面上的「（含 nuclei 0）」曾让人以为是轻任务，现在标签改成按重模块计数（重任务 5 条）。

## 2. 单目标成本与任务墙钟时间

同一个任务（`huntdeck-intigriti-superdrug-20261126-214221`，status=1）的两个目标：

| 目标 | 目标链起止 | 跨度 |
| --- | --- | ---: |
| community.superdrug.com | 11-27 18:13 → 18:28 | 15.3 min |
| campaign.superdrug.com | 11-29 05:23 → 05:31 | 8.4 min |

任务墙钟：`startedAt 11-27 05:42` → 至今 47 小时。**扫描时间 24 分钟，其余 46 小时是空档**：
第一个目标链比任务开始晚 12.5 小时，第二个目标链比第一个结束晚 35 小时。

空档的来源不是扫描慢，而是**发布/重启打断后的重投**：容器重启 → 巡检把任务重投，
而重投走的是新任务那条路（队尾 + 队列配额 5 条），于是它排在整条积压后面，
再被下一次发布打断，如此往复。这一条已修（`CreateTaskScanResume`：队首 + 跳过新任务配额），
所以上表的历史空档不能当作「串行吞吐」的证据。

## 3. 排队 ETA 的口径与已知偏差

- 估算函数 `eta.QueueMinutes`：按队列里每条任务自己的轻重取中位再累加，节点页与任务列表共用；
- 语义是「等到它开始」，不是「等到它跑完」：位次 1 的等待为 0；
- 样本按 `heavyModules`（入队时写入：载荷里有 nuclei 或目录扫描）分 重/轻/未知 三堆；
- **已知偏差**：没有 `heavyModules` 标记的老任务落进 unknown，它们的耗时是
  `creatTime → endTime`，**含排队等待**，会把中位估大；`startedAt` 是 2026-11-29 才补上的写入，
  历史任务大多没有。所以在标记样本攒够之前，ETA 偏大，提示里写明了这一点。

## 4. 两个候选旋钮各自影响什么

| 旋钮 | 影响 | 现在能不能算清 |
| --- | --- | --- |
| DirScan 进可选档位（`scanProfile=recon` 已有） | 每个目标省掉目录扫描那段（实测 7.5 分钟/目标，与 nuclei 并行时未必线性） | 能：`recon` 档位今天就能把 DirScan 与 nuclei 一起去掉 |
| `maxTaskNum` 1→2 | 队列等待近似减半，但同一节点两个任务共享 CPU 与出口带宽，单任务会被拉长 | 不能：从来只有 1 并发，没有历史样本可算拉长多少 |

## 5. 复采方法

- 队列构成：`redis-cli -a <pass> LRANGE NodeTask:<node> 0 -1`，逐条看 `VulnerabilityScan` / `DirScan`；
- 逐目标模块时间：`POST /api/task/progress/info {id, pageIndex, pageSize}`，
  行里 `<Module> = [开始, 结束]`；已完成任务读的是落库快照（`TaskProgressSnapshot`），不依赖节点在线；
- 节点容量与队列：`GET /api/node` → `maxTaskNum / queueLen / queueNuclei / queueHeavy / queueEtaMin / queueHeavyAvgMin / queueLightAvgMin`；
- 派发拒绝原因：`POST /api/task/dispatch-recent`（`gate=prefix_quota/queue/memory`）。
