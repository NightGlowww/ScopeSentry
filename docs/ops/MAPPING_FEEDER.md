# 测绘 feeder（`scripts/ops/mapping_feeder.py`）

跑在服务端主机 **`ubuntu@1.15.46.212`** 的 `/home/ubuntu/ss-ops/`，由 crontab 驱动。
仓库里的 `scripts/ops/mapping_feeder.py` 是权威副本，改动后必须 `scp` 过去，否则下次 cron 还是旧逻辑。

## 调度

```
*/5 * * * * cd /home/ubuntu/ss-ops && /usr/bin/python3 mapping_feeder.py --local --limit 8 --max-queue 12 >> mapping_feeder.log 2>&1
```

2026-12-03 从 `*/15` 改成 `*/5`：8 个槽位每分钟能吃掉一个任务，15 分钟一轮会出现「队列见底、槽位空转」。
`--max-queue 12` 是上限闸门，队列满就整轮跳过（日志里 `queue depth N >= 12, skip feeding`）。

## 选源顺序（按实测产出排序）

1. 服务端候选 `POST /api/system/mapping-candidates`，**20~299 条子域**（实测均产 41 资产）；
2. 服务端候选 **6~19 条**（均产 38）；
3. `roots.txt` 里 6 条以上的根域；
4. `roots.txt` 里库存 0 的根域 —— **仅兜底**，且必须先过 `http_alive`。

跳过规则：

| 规则 | 原因 |
|---|---|
| 库内库存 1~5 条 | 实测零产出 81%，占了两成任务却几乎没有产出 |
| 保留域名（example.com 等） | 库里可能躺着测试残留 |
| 泛解析（tag 或探测判定） | 扫一遍只会灌进海量随机子域 |
| 库存 0 且无 HTTP 服务 | 只过 DNS 的死域名，会占槽位跑 40 分钟产出 0 |

## 重扫窗口

`--rescan-days`（默认 3，`RESCAN_DAYS` 可覆盖）。7 天窗口下 20~299 档只剩 15 个可扫，
feeder 只能退到小域名；3 天窗口下该档有 124 个。代价是重扫更频繁、单次产出衰减，
用「每任务资产」盯：跌破 20 就退回 7 天。

## 验证

```bash
# 一轮选源结果（不建任务）
cd /home/ubuntu/ss-ops && python3 mapping_feeder.py --local --limit 4 --max-queue 40 --dry-run | tail -5
# 队列与运行中的规模
docker exec scopesentry-redis redis-cli -a *** llen NodeTask:node-jp-01
docker exec scopesentry-redis redis-cli -a *** scard node:node-jp-01:runningTasks
```

## 大根域播种：多少条合适

慢车道派发大根域时，把「库里已知的子域」作为 target 一起发出去（`known_subdomains`），
避免公开枚举源 403 时整条任务空跑。

**代价随播种条数线性增长**：节点对每个目标走完整流水线，实测约 **3 分钟/目标**（6 核、8 并发下）。

| 播种条数 | 预计耗时 | 占用槽位 | 判断 |
|---|---|---|---|
| 300 | 约 14 小时 | 一整天 | ✗ 明显不值（同期 8 槽位能跑出上千资产）|
| 30（当前默认）| 约 1.5 小时 | 一个下午 | ✓ 慢车道可接受 |
| 10 | 约 30 分钟 | 一顿饭 | 更快，但单次覆盖少 |

选择依据不是「扫得全」，而是「**单位槽位分钟的资产产出**」：

```
大根域（历史样本）  243 资产 / 46 分钟 ≈ 5.3 资产每槽位分钟
普通目标            约 40 资产 / 40 分钟 ≈ 1.0 资产每槽位分钟
```

只要大根域的单产仍显著高于普通目标，慢车道就值得开；一旦接近，就说明该档位已经「扫干净」，
应该靠扩大候选池（更多根域）而不是加大单任务。

> 参数位置：`scripts/ops/mapping_feeder.py` 的 `known_subdomains(root, limit=30)`。

### 2026-12-04 01:45：播种任务的账本对不上

第一个播种大根域（`giant-1796315705-0`，29 个目标）跑完后：

```
节点日志：Task end: giant-1796315705-0   ← 节点认为结束了
数据库：taskNum=29 · endTime 空 · stats.asset=0 · stats.subdomain=0
target 字段被写成了最后一个目标（fitter.api.getdelta.io）
```

也就是说：**多目标任务（播种）的收尾没有回写**——结束时间、产出统计、目标字段都不对。

这解释了为什么长时间「看不到播种大根域的产出」：不是没产，是没记账。

要修三处（都在节点侧的任务收尾路径）：

1. `Task end` 时要带 endTime 与 stats 上报；
2. 多目标任务不要把 `target` 覆写成最后一条；
3. 进度百分比按「已完成目标/总目标」显示（现在 29 个目标长期显示 1%）。

在修好之前，**播种只适合少量目标（≤30）**，且不要指望任务列表里能看出它的产出。
