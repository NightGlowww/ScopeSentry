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
