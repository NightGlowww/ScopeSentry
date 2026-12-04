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
## 节点指纹加载：从「启动时拉远端」改为「本地快照优先」

`2026-12-03-webfinger-local-snapshot.patch`（打在扫描节点仓库 `/root/ss-scan`）。

**问题**：`UpdateWebFinger` 启动时要一次读 `FingerprintRules` 全集（6863 条 / 约 3.4 MB），
节点经 Tailscale 连服务端 Mongo，连续多次在 60~70 秒后报 `incomplete read of full message`，
函数直接返回，`global.WebFingers` 保持 `nil` —— 之后每次指纹识别都打
`WebFinger ACMatcher is nil`，**资产照进库，但没有一个技术指纹**。

只有重启后的窗口受影响（重启时链路抖一下就中），所以表现为「有时有指纹、有时没有」，
而且日志里只是每个资产一行 ERROR，不会让任何任务失败，很难被发现。

**改法**：

1. 本地快照优先：`/apps/data/fingerprints.json`（3.4 MB，随数据目录带过去）→ 启动加载实测 **5 秒**；
2. 本地没有才去远端，分页读 + **45 秒超时**（之前是无超时 `context.Background()`，会卡死进程）；
3. 远端成功时回写本地快照，下次直接命中；
4. 两条都失败装**空匹配器**兜底并打醒目错误，绝不留 `nil`；
5. 区分「进程启动」与「服务端推配置更新」两种调用：启动走本地，**更新走远端** ——
   否则节点会永远用旧快照，那是另一种慢性失真。

**验证**：

```
WebFinger load end (6863 fingerprints, local snapshot)   ← 启动 5 秒内完成
ACMatcher is nil 计数: 0
资产样本: www.teste.ffh.gov.mz → ["Apache HTTP Server","Apache-Web-Server"] statuscode 200
```

更新本地快照的办法（Mongo 侧改了指纹规则之后）：

```
# 在服务端导出，再拷到各节点 /opt/scopesentry/scan/data/fingerprints.json
mongosh --quiet --eval 'var o=[];db.FingerprintRules.find({},{fingerprint_id:1,rule:1}).forEach(d=>o.push({fingerprint_id:d.fingerprint_id||"",rule:d.rule||""}));print(JSON.stringify(o))' > fingerprints.json
```

## 已知问题：多目标任务「停止」不生效（2026-12-03 实测）

```
23:47:37  recv RefreshConfig: {"type":"stop_task","content":"6b118b0137ba27259fe9b6d0"}
23:47:38  stop task: 6b118b0137ba27259fe9b6d0
23:47:57  stop task success: 6b118b0137ba27259fe9b6d0
```

节点回了「stop task success」，但 20 分钟后该任务仍在扫（5 分钟内 291 行 ripe.net 日志），
库里 `status=1 stoppedByUser=true`。

说明：停止只取消了外层上下文，**已经派发到每目标流水线的 worker 不检查取消信号**，
于是多目标任务（播种 300 条那次）停不下来，一直占着槽位。

缓解：播种上限已从 300 降到 30（约 1.5 小时），最坏情况有界。
待修：节点侧每个目标开始前检查 `ctx.Done()`，停止时中断当前目标并退出循环。

### 进一步排查（2026-12-04 00:20）

- `internal/task/stop.go` 里有一个现成的兜底 `StartStopEscalation`：停止后给 90 秒宽限，
  还在跑就 `os.Exit(1)` 让容器重启。**但它没有任何调用方**（grep 只命中定义和注释），是死代码。
- 即使接上也不能直接用：它判断的是 `activeTaskID`（单个 atomic），而节点现在并发 8 个任务，
  这个值经常是**别的任务**。误判会连累另外 7 个任务一起重启。
- 根因还是「模块 goroutine 不响应 ctx.Done」：nuclei/katana/目录扫描这类外部命令要等自己超时。

结论：**不在服务端加“重启节点”这种激进兜底**，改为：

1. 播种上限压到 30（已做），把「停不下来」的代价从 14 小时压到约 1.5 小时；
2. 真正要修的是节点侧：每个目标开始前检查 `ctx.Done()`，并让外部命令用 `exec.CommandContext` 绑定任务上下文，
   这样停止才能在目标之间、以及命令级别生效。

## 2026-12-04：让 URLScan 可以被 SS_SKIP_MODULES 关掉

`2026-12-04-urlscan-skippable.patch`。

**问题**：`modules/manage.go` 的 `skipModuleSet` 只认四个模块名
（`VulnerabilityScan` / `WafScan` / `DirScan` / `WebCrawler`），
把 `URLScan` 写进 `SS_SKIP_MODULES` **不会生效**，模块照跑。

2026-12-04 00:20 我第一次只改了 compose 的 `SS_SKIP_MODULES`，验证时发现
`URLScan module start` 日志仍在刷（包括重启之后新建的任务），才定位到这里。

**为什么值得关**：katana 按 **URL** 逐个爬，`-et` 只限单次调用。
一个 20 条 URL 的目标最多 20 × 5 = 100 分钟，期间 CPU 接近 0。
实测运行中任务全部卡在 URLScan、节点 CPU 7.5%、队列 25 条不动。
而这一档是纯测绘 —— 资产在 AssetHandle 之前就已产出。

**改法**：照 WebCrawler 的先例，跳过时用 `newPass("urlscan-skip", WebCrawlerInputChan)` 保链。

**验证**：换镜像后 12 分钟内 `URLScan module start` 计数 **0**（此前每几分钟一条），
8 个任务正常开始，CPU 77%。

### 2026-12-04 01:40：URLScan 跳过被回退（它破坏了任务收尾）

`urlskip-1204` 镜像跑起来后：模块层面正常（6 分钟 56 次 `module end`），
但 **6 分钟内 0 次 `Task end`**，任务收不了尾。
40 分钟日志统计：`scan` 模块启动 611 次、其中 **253 次没有对应的结束**。

判断：**同时**让 WebCrawler 与 URLScan 走 `newPass` 占位时，两个 pass 都会 `close(下游输入通道)`，
关闭语义重叠，目标级链条不闭合（WebCrawler 单独跳过是原有行为、长期无问题，说明单个 pass 是安全的）。

**回退**：镜像换回 `webfinger-1203d`、`SS_SKIP_MODULES` 恢复四项，URLScan 不再跳过。
**替代方案**：把 URLScan 参数压到 `-t 5 -timeout 5 -depth 1 -et 1`（单次最多 1 分钟、只爬一层）。
纯参数改动，不碰链条。

教训：跳过模块这件事，**一个 pass 安全、两个 pass 就要验证收尾**；
验证方式不是看模块跑不跑，而是看 **Task end 有没有出现**。

## 2026-12-04 02:12：URLScan 直接旁路 —— 任务时长减半、产出反而更高

`2026-12-04-urlscan-direct-bypass.patch`，镜像 `scopesentry-scan-jp:urlbypass-1204`。

**做法**：跳过 URLScan 时**不改道 pass，而是把上游直接接上下游**（与 DirScan/WafScan 一致）：

```go
if skipModuleSet["URLScan"] {
    urlScanModule = webCrawlerModule          // AssetHandle 的下游直接是 WebCrawler
    op.InputChan["UrlScan"] = WebCrawlerInputChan
}
```

上一版用 `newPass` 透传，两个 pass（WebCrawler + URLScan）同时存在时下游输入被关闭两次，
目标级链条不闭合、任务永远收不了尾（实测 6 分钟 0 次 Task end）。直接旁路不引入新 goroutine、
不参与 close 语义，问题消失。

**验证（按完成时间切窗）**：

| 窗口 | 任务 | 每任务资产 | 零产出 | 中位 | P90 |
|---|---|---|---|---|---|
| 00:30–01:55（URLScan 开启）| 8 | 82 | 2 | **91 分钟** | **144 分钟** |
| 01:55 之后（旁路）| 6 | **93** | **0** | **44 分钟** | **45 分钟** |

- 节点侧 `Task begin` 与 `Task end` 已 1:1（10 分钟内各 5 次）；
- **每任务资产没有下降（82→93）**，反证 URLScan 确实不产资产；
- 中位减半、P90 从 144 分钟降到 45 分钟，长尾被砍掉。

## 2026-12-04 06:10：恢复的任务也要登记 runningTasks（`resumemark-1204`）

**现象**：节点自报 `Running start value: 8`，而 Redis `node:<名>:runningTasks` 只有 0-2 个，
界面显示 running=0/1；同时队列一直满（38-40）却只有 8 个在跑。

**原因**：`markRunning()` 只在「从 Redis 取任务」那条路上调用。节点重启后从 pebbledb
恢复的 8 个任务**从来没写进集合**。两个后果：

1. 服务端以为没任务在跑，`checkNodeTask` 把它们重新投递 → 队列里塞满这些任务的副本；
2. 节点拿到副本后发现「正在恢复」(resumingTasks 守卫)，又塞回队尾 → 队列空转。

**改法**：`RunPebbledbTask` 里 `markRunning(id)` + `defer unmarkRunning(id)`。

**验证**：换镜像后重启节点，恢复的任务会出现在集合里（几分钟内从 0 涨到实际并发数）。

## 2026-12-04 06:20：runningTasks 改成定期全量重写（`runningsnap-1204`）

今晚在 `node:<名>:runningTasks` 这一个键上踩了五种坑：

1. 节点结束任务不 SREM → 陈旧 id 虚高（API 12 vs 实际 8）；
2. 服务端取并集 → 库里陈旧 status=1 混进来（16 vs 7）；
3. 服务端清理规则收紧 → 误删正在跑的任务（R 掉到 0）；
4. 重启后从 pebbledb 恢复的任务从不登记 → 漏报（节点 8 / Redis 0）；
5. 节点启动时清空集合 → 需要外部重建。

**根因不是某一处漏写，而是这个键被五处写、七处读，靠增量 SADD/SREM 维持一致性。**

**改法**：节点维护进程内镜像 `liveRunning`，每 15 秒把全量快照写进临时键再 `RENAME` 到
`runningTasks`（RENAME 原子，读方要么看到旧快照要么看到新快照）。漏一次 SADD 不再有影响，
下一轮快照会补上；进程重启后镜像清空，第一轮快照就会把「哪些真的在跑」重新写对。

**验证**：换镜像后 `SCARD` = 9、节点自报 `Running start value: 9` —— **完全一致**（此前 0/1 vs 8）。

## 2026-12-05 01:55：StartTask/EndTask 用 defer 配对（`runcount-1205`）

**现象**：节点心跳上报 `running=34`，而 `node:<名>:runningTasks` 集合里只有 9 个；
界面把 34 显示成该节点的「运行中」。

**原因**：`runner.Run()` 里 `StartTask()` 在函数开头调用，`EndTask()` 只在两个收尾分支里显式调用。
**任何提前 return（模块报错、上下文取消、forced finish 之前的分支）都会漏掉一次 EndTask**，
计数只涨不跌。跑得越久偏得越多。

**改法**：`StartTask()` 之后立刻 `defer EndTask()`，删掉两处显式调用。

**验证**：换镜像 `runcount-1205` 后，日志 `Running start value: 8/9`，
心跳 `hget node:node-jp-01 running` = 9，与集合 SCARD=9 一致（修复前 34）。

**巡检已加对应项**：第 2 项现在直接比「心跳里的 running」与「集合 SCARD」，不再解析日志。

## 2026-12-05 05:55：死子域负缓存（`deadskip-1205`）

**依据**：随机抽 120 条 `subdomain` 解析，`dns_ok` 只有 58% —— 库里 **42% 的子域早已失效**。
每次重扫都要重新解析、重新探测这些死条目。

**改法**：`modules/assetmapping/httpx` 在调用 httpx 前先做一次本地解析（解析器有缓存，成本极低）；
失败就跳过探测，并在进程内记 7 天（map + 上限 20 万条，过期清理）。

用进程内 map 而不是 Redis：不引入依赖、不跨进程；重启后缓存失效只是少省一点，不会出错。

**待验证**：跳过率与墙钟下降，且资产数不变。
