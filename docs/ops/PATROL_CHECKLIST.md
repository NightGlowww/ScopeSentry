# 巡检清单（5 分钟版）

> **一键版**：`SS_REDIS_PASS=xxx bash scripts/ops/patrol.sh`
> —— 只读，跑完判断「有没有 !」，没有就什么都不要改。

每次巡检按顺序看这五项。**任何一项异常，先确认「是背压还是泄漏」「是收敛还是发散」再动手。**

## 1. 队列与运行中（服务端）

```bash
ssh -o ProxyJump=dev-tx-sh-app-01 ubuntu@1.15.46.212 'sudo -n docker exec scopesentry-redis redis-cli -a <REDIS_PASS> --no-auth-warning llen NodeTask:node-jp-01; sudo -n docker exec scopesentry-redis redis-cli -a <REDIS_PASS> --no-auth-warning scard node:node-jp-01:runningTasks'
```

- 正常：队列 30-40（满）、running ≈ 8-10
- **异常**：running 明显小于 8 且队列满 → 看第 2 项
- **异常**：队列长期 0-5 → 供给或 feeder 出问题

## 2. running 是否与节点一致

```bash
ssh prod-cb-tyo-app-01 'sudo docker logs --since 10m scopesentry-scan 2>&1 | grep "Running start value" | tail -1'
```

两个数应一致（±1 属快照间隔）。runningTasks 每 15 秒原子重写，**如果差得多，说明快照 goroutine 没跑**（看节点启动日志有没有 `task dispatcher started`）。

## 3. 产出与质量（最该看的一项）

```bash
python3 scripts/ops/yield_report.py --hours 3
```

- **零产出率**是最重要的健康指标（正常 0-8%）；
- 每任务资产会随候选质量下滑，**不要拿它当判据**；
- 入库曲线看趋势，不看单桶（一批任务同时收尾会造出尖峰）。

## 4. pending 与队列比值

```bash
# pending: /api/system/mapping-status 的 queue.pending
```

- 正常：pending ≈ 队列长度 + 少量滞后（背压）；
- **异常**：pending 里出现「超过 2 小时」的任务（真卡住）；
- **异常**：pending 只涨不落（泄漏，不是背压）。

## 5. 节点资源

```bash
ssh prod-cb-tyo-app-01 'timeout 15 sudo docker stats --no-stream --format "{{.CPUPerc}} {{.MemUsage}}" scopesentry-scan'
```

- 正常：**采样 3-4 次**，看到 5%-700% 的波动都算正常 —— 任务成批开始时会瞬间打满；
- **判据看平均与载荷**：多采几次取中位，配合 `uptime` 的 1 分钟 load average；
- **异常**：中位长期 > 550% **且**任务时长变长（超卖，加并发只会更慢）；
- **异常**：内存 > 4 GiB（并发池或任务数设得太大）；
- **异常**：内存 > 8 GiB（并发池或任务数设得太大）。

## 三条纪律

1. **看到数字异常先看曲线**，一个点说明不了问题；
2. **改参数前先问「这个参数在几处出现、哪一处是运行时读的」**（今晚踩过三次）；
3. **改完必须验证「行为真的变了」**，不是「配置看起来对了」。
