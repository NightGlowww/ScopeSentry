# JP 扫描节点并发任务派发（agent 侧改动，2026-11-29）

改动位置：JP 主机 `prod-cb-tyo-app-01` 的 `~/ss-scan/internal/task/task.go`（上游 ScopeSentry-Scan 仓库的检出，不本仓库）。
镜像：`scopesentry-scan-jp:conc-20261129-0745`；compose：`/opt/scopesentry/scan/compose.yaml`（备份 `compose.yaml.bak-*`）。
回滚：把 compose 的 image 改回 `scopesentry-scan-jp:sharedeng-f7ee0f3` 后 `docker compose up -d`。

行为：`GetTask()` 起 N 个取任务循环（`MAX_TASKS`，默认 2），共享同一个目标池（`maxGoroutineCount`）；
进程级收尾（关 nuclei 引擎 / 重建 bigcache / 清全局变量与文件锁 / FreeOSMemory / 清 currentTask）只在最后一个任务结束时执行，
否则先结束的任务会把还在跑的任务用的共享状态一起拆掉。

```diff
 internal/task/task.go | 83 +++++++++++++++++++++++++++++++++++++--------------
 1 file changed, 60 insertions(+), 23 deletions(-)
diff --git a/internal/task/task.go b/internal/task/task.go
index 1bbe9f3..51e40f6 100644
--- a/internal/task/task.go
+++ b/internal/task/task.go
@@ -25,19 +25,48 @@ import (
 	"github.com/Autumn-27/ScopeSentry-Scan/pkg/logger"
 	"github.com/Autumn-27/ScopeSentry-Scan/pkg/utils"
 	goRedis "github.com/redis/go-redis/v9"
+	"os"
 	"runtime/debug"
+	"strconv"
 	"sync"
+	"sync/atomic"
 	"time"
 )
 
 // taskFailStart 记录每个任务开始时的外部工具失败计数（用于算任务期增量）。
 var taskFailStart sync.Map
 
+// runningTasks 本进程里正在跑的任务数。
+//
+// 关 nuclei 引擎、重建 bigcache、清全局变量、清文件锁、把内存还给系统 —— 这些都是
+// 进程级状态，只能由「最后一个结束的任务」做。以前只有一个任务在跑，所以无条件执行；
+// 现在允许多个任务并行，条件收尾是必须的：否则 A 任务跑完就会把 B 正在用的引擎和缓存拆掉。
+var runningTasks int32
+
+// GetTask 启动若干取任务循环。
+//
+// 2026-11-29：原来只有一个循环，而 RunRedisTask 是「pop 一个任务 → 整条跑完 → 再 pop」
+// 的串行结构，于是同一时刻只有一个任务在跑。JP 节点 8 核 / 16G，改之前 CPU 长期 1.5%，
+// 队列里 5 条任务一条一条等。目标级并发（maxGoroutineCount）提到 6 之后，单个任务的
+// 目标扫完就只剩收尾，队列里其它任务还是干等。
+//
+// 现在起 N 个循环共享同一个目标池：池子满了自然排队，池子空着由别的任务补上，
+// 任务之间不再互相卡。MAX_TASKS 控制并发任务数（默认 2），置 1 即回到原来的串行行为。
 func GetTask() {
 	// 运行本地缓存的任务
 	//RunPebbledbTask()
 	// 从redis获取任务
-	RunRedisTask()
+	n := 2
+	if v := os.Getenv("MAX_TASKS"); v != "" {
+		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
+			n = parsed
+		}
+	}
+	logger.SlogInfo(fmt.Sprintf("task dispatcher started: %d concurrent task loops", n))
+	for i := 0; i < n; i++ {
+		go RunRedisTask()
+	}
+	select {}
 }
 
 // RunPebbledbTask 运行本地缓存任务
@@ -171,6 +200,8 @@ func RunRedisTask() {
 					logger.SlogError(fmt.Sprintf("PebbleStore.Put Task error: %s", err))
 					continue
 				}
+				// 从这里起这条任务一定会走到收尾，计入并发数：全局收尾只由最后一个任务做。
+				atomic.AddInt32(&runningTasks, 1)
 
 				// 任务增加全局上下文
 				contextmanager.GlobalContextManagers.AddContext(runnerOption.ID)
@@ -266,7 +297,6 @@ func RunRedisTask() {
 				// 删除任务上下文
 				contextmanager.GlobalContextManagers.DeleteContext(runnerOption.ID)
 			}
-			markTaskIdle()
 			logger.SlogInfo(fmt.Sprintf("Task end: %v - %v", runnerOption.ID, runnerOption.TaskName))
 			if v, ok := taskFailStart.Load(runnerOption.ID); ok {
 				if start, ok2 := v.(int64); ok2 {
@@ -281,34 +311,41 @@ func RunRedisTask() {
 					}
 				}
 			}
-			handler.CloseNucleiEngine()
-			// 目标运行完毕 删除任务信息
+			// 本任务自己的清理：无论是否最后一个结束都要做
 			// 删除本地缓存任务信息
 			err = pebbledb.PebbleStore.Delete([]byte(taskKey))
 			if err != nil {
 				logger.SlogErrorLocal(fmt.Sprintf("PebbleStore Delete %v error: %v", taskKey, err))
 			}
-			// 任务结束重新初始化缓存
-			err = bigcache.Initialize()
-			if err != nil {
-				logger.SlogErrorLocal(fmt.Sprintf("bigcache Initialize error: %v", err))
-			}
 			// 弹出任务信息
 			_ = handler.TaskHandle.PopTaskId(runnerOption.ID)
-			// 任务结束运行关闭方法
-			OptionClose()
-			// 清除全局变量
-			CleanGlobal()
-			// 清空文件锁
-			utils.Tools.ClearAllLocks()
-			// 任务跑完把堆还给操作系统：任务期间的模板/结果对象会一直占着 RSS，
-			// 而我们给 Go 设了软内存上限——不主动归还的话，空闲时容器内存也不降
-			// （2026-11-21 实测：任务结束后 running=0 但内存仍 80%）。
-			debug.FreeOSMemory()
-			// 运行任务结束相关的方法
-			logger.SlogInfo(fmt.Sprintf("Task clean end: %v", runnerOption.ID))
-			// 清空 currentTask：服务端据此把「运行中」判定交给事实，而不是历史残留。
-			_ = redis.RedisClient.Set(context.Background(), "node:"+global.AppConfig.NodeName+":currentTask", "")
+
+			// 进程级收尾只由最后一个任务做：引擎、bigcache、全局变量、文件锁都是共享的，
+			// 提前拆掉会把还在跑的任务一起打死（多任务并行后必须这样收）。
+			if atomic.AddInt32(&runningTasks, -1) == 0 {
+				markTaskIdle()
+				handler.CloseNucleiEngine()
+				// 任务结束重新初始化缓存
+				if cerr := bigcache.Initialize(); cerr != nil {
+					logger.SlogErrorLocal(fmt.Sprintf("bigcache Initialize error: %v", cerr))
+				}
+				// 任务结束运行关闭方法
+				OptionClose()
+				// 清除全局变量
+				CleanGlobal()
+				// 清空文件锁
+				utils.Tools.ClearAllLocks()
+				// 任务跑完把堆还给操作系统：任务期间的模板/结果对象会一直占着 RSS，
+				// 而我们给 Go 设了软内存上限——不主动归还的话，空闲时容器内存也不降
+				// （2026-11-21 实测：任务结束后 running=0 但内存仍 80%）。
+				debug.FreeOSMemory()
+				// 运行任务结束相关的方法
+				logger.SlogInfo(fmt.Sprintf("Task clean end: %v", runnerOption.ID))
+				// 清空 currentTask：服务端据此把「运行中」判定交给事实，而不是历史残留。
+				_ = redis.RedisClient.Set(context.Background(), "node:"+global.AppConfig.NodeName+":currentTask", "")
+			} else {
+				logger.SlogInfoLocal(fmt.Sprintf("Task %v 结束，仍有其它任务在跑：跳过全局收尾（引擎/缓存/锁）", runnerOption.ID))
+			}
 		}
 	}
 }
```

## 后续（2026-11-29 补）：并发任务必须用集合登记「运行中」

并发开启后暴露了一个更致命的问题：**节点在跑 2 个任务，服务端只看见 1 个**。

### 现象

- 节点日志 17:08:24 / 17:08:26 连续 `Task begin`，容器内两个目标同时在跑（telenor.se、nubank.com.br）
- 库里 `task` 只有 1 条 status=1；另一条挂着 `progress=8` 却是 status=0
- 队列长度不变、任务「永远待开始」，用户侧观感就是「队列卡死」
- 另有一条历史 failReason：`reconciled: 未在任何节点执行，状态回退为待开始`（累计 7 条）

### 根因

`node:<节点名>:currentTask` 是**单值字符串键**。两个任务并行时后写的覆盖先写的，于是：

1. `internal/services/task/reconcile` 只把 currentTask 里的那一个 id 当作「运行中」，
   另一个正在跑的任务不满足「在队列 ∪ 在跑」，被回退成 status=0；
2. 回退的同时它还删掉 `TaskInfo:tmp:<id>` / `TaskInfo:time:<id>`，
   于是 TaskProgress 也无法把该任务翻回运行中；
3. 状态在 0/1 之间来回抖，节点侧 `Task begin` 会重复出现（同一个 id 跑了两遍）。

### 修法

节点侧（`~/ss-scan/internal/task/task.go`）：

- `Task begin` 时 `SADD node:<节点>:runningTasks <taskID>`；任务结束时 `SREM`；
- 同步把 `currentTask` 改写成逗号分隔的 CSV，老服务端仍能读到其中一个 id；
- 顺手修 `task dispatcher started: 0 concurrent task loops`（格式串漏 `%d`，运维看不到实际并发数）。

服务端（本仓库）：

- 新增 `internal/utils/nodetasks`：`SetKey` / `LegacyKey` / `ParseIDs` / `IDsOf`（集合优先、CSV 兜底）/ `Hosts`（任务 id → 节点名）；
- `reconcile`：`current` 集合用 `IDsOf` 填充；
- `watchdog.busyTaskIDs`：改走 `Hosts`，停滞检测才能看见第二个任务；
- `watchdog.reconcileZombieNodes`：按 id 逐个 `SREM` 后释放，不再只处理一个；
- `repositories/node.NodeRuntime`：展示取集合第一个 id。

### 验收（生产实测）

```
SMEMBERS node:node-jp-01:runningTasks  -> 2 个 id
GET      node:node-jp-01:currentTask    -> "<idA>,<idB>"
mongo task                              -> running=2  pending=10（此前 running=1）
节点日志                                 -> task dispatcher started: 2 concurrent task loops
reconciled 回退条数                       -> 7（修复后 170 秒内不再增长）
```

## 第三段（2026-11-29 傍晚）：并发被「恢复 + 新领」悄悄放大到 4~6 个

并发修好之后又踩了一个更隐蔽的：节点重启会**同时**恢复本地缓存任务和领取新任务，
于是 2 个 worker 实际在跑 4~6 个任务，目标池被摊薄，进度条全卡在同一个数上。

### 现场

```
SMEMBERS node:node-jp-01:runningTasks   -> 6 个 id
GET      node:node-jp-01:currentTask     -> 同样 6 个 id（CSV）
mongo task status=1                      -> 6 条
节点日志 "task dispatcher started: 2 concurrent task loops"
RustScan 目标速率                        -> 9/min（受 4~6 个任务分摊）
```

### 根因（两处叠加）

1. `RunRedisTask` 里先 `LPOP` 领任务，随后发现 Pebble 里有未完成的缓存任务，就把缓存任务放进 goroutine 一起跑，
   却没有把刚领到的那条放回去 —— 一个 worker 同时推进两份任务。
2. 运行中集合是「本进程此刻在跑什么」，但上一个进程被 kill 时来不及 `SREM`，残留 id 一直留在 Redis 里，
   服务端据此把这些早已结束的任务当成运行中（reconcile 还会把它们提升成 status=1）。

### 修法

- 启动即清空：`DEL node:<节点>:runningTasks` + 把 `currentTask` 置空（新进程起来那一刻本来就什么都没跑）。
- 恢复优先、领新延后：发现缓存任务就把刚 `LPOP` 的载荷 `LPUSH` 回队首、`unmarkRunning` 掉自己，
  `wg.Wait()` 等缓存任务跑完再 `continue` 去领。一个 worker 同一时刻只推一份任务。

### 验收（生产实测）

```
重启后 set=空  queue=13
150 秒后 set -> 恰好 2 个 id，Mongo run=2，两个任务 prog 80/90 在推进
资产 5 分钟内 sub +106 / url +363 / asset +69
```

### 同批的另一个决定：默认关掉 WebCrawler

全库 `crawler` 集合只有 **24 条**记录（5 个根域），而同期 `UrlScan` 有 **292,555** 条；
爬虫对每个目标都要开无头浏览器截图，目标不可达时每个目标卡满超时
（日志里成片的 `Could not take screenshot ... context deadline exceeded`），两个任务就是这样同时停在 66%。

处理：`SS_SKIP_MODULES` 增加 `WebCrawler`，并在 `modules/manage.go` 用新增的 `passRunner` 保链
（`passRunner` 把上游数据原样转给 `UrlSecurity`，与只吞不吐的 `sinkRunner` 不同），
跳过爬虫不会让 UrlScan 的结果断在中间。部署后截图告警 0 条。
## 第四段（2026-11-29 夜）：任务永远到不了 100% 的两处根因

症状：任务跑到 `prog≈90` 就不动了，队列载荷还在，于是被反复 `begin → end → begin`；
`fin` 长时间停在 190，一小时零完成。查到最后是两处独立缺陷叠在一起。

### 根因一（服务端）：reconcile 把排队任务的进度键删了

- 进度来自 `SCard(TaskInfo:tmp:<id>) / taskNum`（`taskstate.Derive`）。
- 2026-11-25 为了治「33 个运行中、实际 1 个在跑」，reconcile 引入了「凡在队列里但当前不在跑，就删进度键」。
- 副作用：任务在两个 worker 之间**排队等待**时（队列里、暂时不在跑），每轮 reconcile 都抹一次进度键，
  于是进度永远停在最后一次算出的数字上，再也到不了 100%。
- 实测证据：`taskNum=1`、`TaskInfo:tmp:<id>` 的 `exist=0`、进度卡 90。

改法：进度键只在「本轮判定为孤儿」时清 —— 它是「干过多少活」的事实记录，不是状态标记。

### 根因二（节点）：`wg.Wait()` 被泄漏的模块 goroutine 永久阻塞

`runner.Run` 一个目标的收尾顺序是：`close(ch)` → `Sleep(10s)` → `wg.Wait()` → `ProgressEnd("scan")` → `TaskEnd()`。

实测一个卡住目标的进度 hash：

```
started: [TargetHandler SubdomainScan SubdomainSecurity PortScanPreparation PortScan
          PortFingerprint AssetMapping AssetHandle URLScan scan]
ended:   [TargetHandler SubdomainScan SubdomainSecurity PortScanPreparation PortScan
          PortFingerprint AssetMapping AssetHandle URLScan]
pending: [scan]        <- 只有任务级的 scan 没有 end
```

九个模块的 `..._end` 全都写了，说明它们的 ModuleRun 已经返回；但 `wg.Wait()` 仍不返回
（还有模块 goroutine 卡在 channel 发送或下游收尾上），于是 `scan_end` 永不写、`TaskEnd` 不触发、
`TaskInfo:tmp` 为空、进度不动。

改法：把固定等待换成「三重判据」——`wg.Wait()` 返回 / 静默满 `SS_TARGET_QUIET_MIN`（默认 3 分钟）/
硬上限 `SS_TARGET_WAIT_MIN`（默认 20 分钟）。命中后两个判据时打 WARN 并按「本目标已完成」继续收尾。
为什么用静默而不是固定超时：卡住时模块早就写完 `_end`，之后不再有任何进度打点；
固定 20 分钟会让每个泄漏任务白等十几分钟。

### 验收

```
修复前：fin=190 连续一个多小时不变，两个任务卡 90 / 80
修复后：fin=192，1win.io / 1win.com 在 19:02:35~36 进入终态（prog=100）
        队列继续被消费：betfair.com、infomaniak.site 已开始跑（prog 10~11）
```

### 附带核查：启动慢不会触发看门狗

`StartStallWatchdog` 每分钟检查一次，但 `activeTaskID == ""` 时直接 `continue`；
`activeTaskID` 只在 `markTaskActive`（任务开始时）写入。所以启动阶段加载 14,438 条 POC + 多份字典
的 6~7 分钟不会被判停滞。这个守卫不要当冗余删掉。
### 更正：截图超时的真正来源是 AssetMapping 的 httpx，不只是 WebCrawler

上一段把 `Could not take screenshot ... context deadline exceeded` 全记在 WebCrawler 头上，不准确。
查到的调用点在 `libs/httpx/runner/runner.go:2276`（httpx 库），而打开它的是 **default 模板里 AssetMapping 的参数**：

```
ScanTemplates{name:"default"}.Parameters.AssetMapping["3a0d994a12305cb15a5cb7104d819623"]
  before: "-cdncheck true -screenshot true "
  after : "-cdncheck true -screenshot false"
```

截图对测绘没有价值：每个不可达目标要等满截图超时（10 秒级），一个含几百个子域的根域就是几十次空等，
这正是单目标 5~8 分钟的主要成分。

改完之后**任务载荷里立刻带上新参数**（任务在创建时就把模板参数烧进载荷）：

```
queue 里 payload 的 Parameters.AssetMapping 抽样：
  map-auto-*（改动前创建）：-screenshot true
  tplcheck-*（改动后创建）：-screenshot false
```

### 验收（19:34–19:40 实测）

```
新任务 tplcheck-1795951347（abem.io）19:34:26 开始，AssetMapping 阶段跑 httpx 抓 abem.io 各子域
→ 含 abem.io 的截图告警：0 条
→ 全节点近 5 分钟截图告警：0 条（此前 49 条/4 分钟）
quiet-cut 正常兜底：hackerone-ext-content.com / remitly.com 各在静默 3 分钟后收尾
```
## 第五段（2026-11-29 夜）：用 goroutine dump 抓到 wg 泄漏的真凶

上一段用「静默 3 分钟就收尾」把任务救活了，但没回答「到底谁没返回」。这轮加了强制收尾时的全栈落盘，
拿到 dump 后一眼看清。

### 取证手法

`dumpGoroutines()`（`internal/runner/runner.go`）：强制收尾时 `runtime.Stack(buf, true)` 写到
`/apps/data/goroutine-dump-<ts>.txt`，日志同时留一行路径。一次 81 KB，够看全貌又不撑爆日志。

### dump 读出来的三件事

```
155 个 goroutine，其中：
  sync.WaitGroup.Wait × 1  <- 我加的 waiter（runner.go:104），等不到 Done
  chan send        × 6  <- 全部停在 httpx 的 jarm.(*oneTimePool).Run（4~6 分钟）
  passivescan      × 2  <- 任务级长驻，正常
  其余             = 日志/通知/连接池/pebble/leveldb 的空转
```

关键判断：**dump 里没有任何扫描模块还在跑**（只有 passivescan 和阻塞的 jarm 池），
也就是说 target 级 `wg.Wait()` 等的那个 `Done()` 永远不会来 —— 有 Add 没有匹配的 Done。

### 真凶：跳过 WebCrawler 时留下的未配对 Add

`modules/manage.go` 里每个模块都先 `op.ModuleRunWg.Add(1)`，再由模块自己的 `ModuleRun` 收尾 `Done()`。
而 WebCrawler 被跳过时我用了 `passRunner` 顶替 —— 它没有 `op` 引用，自然不会 `Done()`，
于是每个目标都留下一个永久挂起的计数：**模块全跑完，任务也不收尾**，只能靠静默超时兜底。

改法：跳过时根本不 `Add`（`Add` 移到 else 分支里）。

### 验收

```
改前（20:00–20:15）：force finish 8 次 / 23 个完成任务，约 1/3 的目标准靠超时收尾
改后（20:30–20:55）：force finish 1 次 / 25 分钟；fin 197 -> 202（5 个任务正常进终态）
```

### 顺带发现的第二个泄漏（未修，已记录）

`libs/httpx/common/hashes/jarm.(*oneTimePool).Run` 有 6 个 goroutine 卡在 `chan send` 4~6 分钟：
httpx 的 JARM 指纹并发池在没人接收时不会退出。它们不占 `ModuleRunWg`，所以不影响任务收尾，
但会在长跑节点上越积越多（每个指纹调用可能留几个）。下一步要么给 httpx 关掉 JARM，要么在
assetmapping 的 httpx 参数里显式禁用。
## 第六段（2026-11-29 深夜）：jarm 泄漏的真根因与「恢复阻塞 worker」

### jarm：模板参数是假动作，wrapper 里写死了 true

上一段把 `-jarm false` 加进 default 模板的 AssetMapping 参数，以为关掉了。**没关掉**：

```
pkg/utils/httpxrun.go:61      Jarm:                      true,
pkg/utils/requests.go:484     Jarm:                      true,
```

两处 httpx 包装器把 Jarm 硬编码成 true，模板参数只喂给插件参数，根本走不到这里。
于是每次 httpx 指纹都会调 `jarm.Jarm()`，而 `httpx/common/hashes/jarm.(*oneTimePool).Run`
在没有接收方时**永不退出** —— 一次 dump 里 `grep -c jarm` = **528 行**（约 130 个 goroutine）。

改法：两个包装器都改成 `Jarm: false`，并在注释里写清代价（对测绘无价值 + 泄漏无上界）。

验收：

```
改前 dump: /apps/data/goroutine-dump-1795961695.txt   jarm=528
改后 dump: /apps/data/goroutine-dump-1795962891.txt   jarm=0
```

### 启动恢复：从「阻塞 worker」改成「后台恢复 + 任务级互斥」

上一段把「发现本地缓存就恢复」挪到启动阶段串行执行，结果是**恢复一个大任务期间两个 worker 全闲着**，
队列里十几条任务一条也跑不动（实测：恢复开始后 3 分钟仍无 `Task begin`）。

改法：

1. 恢复放进后台 goroutine，worker 立刻开始取任务；
2. 进程内 `resumingTasks` 记录正在恢复的任务 id；worker 领到这类任务时把载荷 `RPush` 回队尾、
   `unmarkRunning`、`sleep 5s` 再 continue —— 既不并发跑两遍，也不阻塞其它任务。

验收（22:41:55 那次启动）：

```
22:41:55  task dispatcher started: 2 concurrent task loops
22:41:55  resume cached task on startup: task:6b0be381c3ba5db054705e10   <- 后台
22:41:59  Task begin: ...map-auto-1795958108-1                            <- 4 秒后 worker 已取任务
22:42:00  Task begin: ...map-auto-1795959011-0
重复 begin 统计：每个 id 各 1 次（上一版同一 task 一分钟内 begin 两次）
```
## 第七段（2026-11-30 凌晨）：并发上限重新标定 + endTime 格式统一

### 并发任务数：2 → 4 会打满 CPU，落在 3

jarm 泄漏和「恢复阻塞 worker」都修完之后，节点在 2 并发时 CPU 只有 17%、load 2.1，明显没吃满，
于是往上压了一档做对照：

```
MAX_TASKS=4 → 容器 CPU 660%（cgroup 上限 600%，已经在被限流）、load 6.88、mem 1.74 GB
             4 个任务同时在跑（wnba/acorns/vinci/activitylog），running set SCARD=4
MAX_TASKS=3 → 容器 CPU 322%、load 5.64、mem 761 MB，dispatcher 日志 "3 concurrent task loops"
```

结论：4 并发会撞到 600% 的 cgroup 上限，单任务延迟被拉长而总产出不划算；3 并发留出余量。
最终配置 `MAX_TASKS=3`，`/opt/scopesentry/scan/compose.yaml`（改动前备份 `compose.yaml.bak-maxtasks`）。

### endTime 两种格式并存，时间筛选会静默算错

排查「fin15m 统计比真实增量还大」时发现的：

```
total=307  iso(带 T)=11  space=260  empty=33  missing=3
那 11 条全部 status=4、endTime 都是同一个 2026-11-29T10:17:21.292Z
```

来源是我自己前一晚清理僵尸任务的运维脚本里写了 `endTime: new Date().toISOString()`。
影响：所有按 `endTime` 做字符串比较的地方（任务列表时间筛选、导出、以及我用它算的小时完成量）
都会把这 11 条**永远算进窗口内**，因为它们以 `T`(0x54) 开头、字典序永远大于 `空格`(0x20) 开头的阈值。

处理：

- 数据修复：11 条按本地时区重写成 `YYYY-MM-DD HH:MM:SS`，`iso_left=0`；
- 口径纠正：以后运维脚本写 endTime 一律用空间格式（服务端 `helper.GetNowTimeString()` 同款），
  不要用 `toISOString()`。

### 顺带确认

- MCP 输出契约在 3 并发新镜像上重跑：`MCP_OUTPUT=PASS`（50 项，含 currentTasks 四条并发契约）。
- 临时 MCP key 用完即删（DELETE 200），生产只剩 artex / huntdeck-handoff / magpie-dsh 三把。
## 第八段（2026-11-30）：吞吐口径先修对，再谈调参；26 条 paused 任务清理

### 吞吐真实值是 5 个/小时，之前两次都算错了

两次错法都要记住：

1. **ISO endTime**：11 条 status=4 的 endTime 是 `2026-11-29T10:17:21.292Z`，字典序永远大于空格开头的阈值，
   任何字符串窗口都把它们算进来 —— 「最近 15 分钟完成 44 个」而总数只涨 4 个；
2. **mongosh 里字段混用**：`{endTime:{$regex:/.../,$gte:t}}` 把正则和范围比较塞进同一字段，
   实测把 5 个算成 45 个。**结论：过滤一律在 Python 里做，mongo 只负责取原始行。**

修好口径后的生产数字（`scripts/ops/task_throughput.py --minutes 60`）：

```
完成 5 · 失败 1 · 新建 9（5.0 个/小时；平均 12.00 分钟出一个，单任务墙钟约 36.0 分钟）
待开始 12 · 运行中 6 · 已暂停 15 · 累计完成 227 · 累计失败 47
节点队列 16 · 运行中集合 3
资产：sub 187576 · url 301170 · asset 51727
```

两个派生指标别混用：`平均多久出一个 = 窗口/完成数`（12 分钟），
`单任务墙钟 = 窗口 × 并发 / 完成数`（36 分钟，并发取**节点运行中集合**而不是 status=1 条数）。

### 26 条 paused 任务：8 条其实早跑完了

```
清理前 paused=26（最早 11-23，多是 reconcile 因「已排队但未被任何节点领取」自动暂停的）
其中 progress=100 的 8 条 → 直接落终态（status=3 + endTime 空间格式），fin 219 → 227
progress 1..99 的挑 3 条按 /api/task/start {"ids":[...]} 恢复：status 2→1，队列 13→16（resume 进队首）
清理后 paused=15 · 队列 16 · 运行中 6
```

`progress=100` 却停在 paused 是终态收敛没覆盖到的角落：自然完成会写 status=3，
被 reconcile 暂停过的任务即使跑到 100 也不会再走那条路，只能靠这次一次性修数据。

### 已知语义缺口（下一步）

`/api/task/start` 恢复任务时**立刻**把 status 置 1，而节点要等队列轮到自己才真正开跑：

```
status=1 的任务 6 条，节点 runningTasks 集合只有 3 条 —— 列表会显示 6 个「运行中」
```

`task_throughput.py` 已经把这两个数一起打出来，但任务列表页还没有用 running set 校正。
正确做法：列表里 status=1 且不在任何节点 running set 里的行，按「排队中」渲染（UI 已有 `queued` 分支）。
### 「运行中」不再虚高：用节点 runningTasks 集合校正列表

上一段发现的语义缺口：`/api/task/start` 恢复任务时立刻把 status 置 1，而节点要等队列轮到才真正开跑，
列表于是把还在排队的任务显示成「运行中」。

改法（后端一处，前端零改动）：

```
repositories/task: NodeRunningIDs(ctx) 扫 node:*:runningTasks 集合，拿到「真在跑」的 id
services/task:     列表里 status=1 且不在集合里、却仍在 NodeTask:<node> 列表里的行 → Queued=true + QueuePos
                   集合为空（节点没上报）时不动，避免把真在跑的任务误标成排队
前端 Task.vue:     已有 (status===1||status===0) && queued 分支 → 显示「排队中（前 N 个）」+ ETA
```

验收（部署 2.0.410，SMOKE_RESULT=PASS 之后）：

```
恢复 huntdeck-intigriti-atolls-...-175625（progress 81）后立刻查 /api/task：
  status=1 queued=True pos=17   ← 不在 running set 里，如实报排队中
同时刻 running set 里仍是 3 条真在跑的 id，其它 status=1 行没有 queued 字段
```

这条修正和吞吐脚本是配套的：脚本里「运行中 6 / 运行中集合 3」的矛盾，现在列表页也会如实分开展示。
## 任务终态与巡检告警：三个问题（2026-11-30）

### 1) 跑到 100% 的任务被收成「失败」

prod 实测（2026-11-30 00:50）：近 24h 有 25 条任务以 `status=4` 收尾，其中 7 条 `failReason` 是
「`reconciled: 节点已不在执行该任务，最后一次进度写入于 …（进度 100%），按失败收尾`」。

100% 的含义很具体：每个目标都写了各自的 `*_end` 时间，资产已经逐目标落库；
没发生的只有「节点把完成回执发回来」这一步（节点重启 / 更新 / `SREM` 与回报之间掉线）。
把它记成失败，列表里就出现**「进度 100% / 失败」这种自相矛盾的记录**——失败率虚高，用户会去重跑已经跑完的任务。

改法：`TerminalStatusForProgress`（纯函数，单测钉住 99→失败 / 100→完成）统一分派终态，
`reconcile.finalizeStaleTasks` 与 watchdog 的 phantom / 节点心跳僵尸三条路径全部走 `terminalSet`；
两条分支都补 `endTime`（此前整条 reconcile 路径不写它，列表按时间筛选会漏掉这些记录）；
完成分支 `$unset` 掉历史 `failReason/failCode/failParams`，避免「已完成 + 失败码」并存。

历史数据回填：prod 上 7 条错误记录已按同一规则改成 `status=3`（`reconcileNote` 保留原文），
回填后 `status=4 progress>=100` 为 0。

### 2) `no_findings` 告警永久亮着

告警文案是「6 小时内完成了 45 个任务，但没有任何新漏洞」。查下去发现口径错了：
feeder 用的 `default` 模板里 `VulnerabilityScan` 与 `DirScan` 都是**空映射**（`{}, {}`），
这些任务只做资产测绘、根本不跑漏洞扫描——拿测绘完成数去要求漏洞产出，必然恒假。

**永久告警比没有告警更糟**：它训练人去忽略那一栏。

改法：

- `templatesWithVulnStage` 只认 `VulnerabilityScan` 非空的模板（光看字段存在会把空阶段算进来）；
- 完成数只统计 `template ∈ 该集合` 的任务；
- 产出同时数 `vulnerability` 与 `vulnerabilityQuarantine`——候选先进隔离区等核验，
  只数前者会把「有候选在核验」误判成链路断了；
- 没有任何模板启用该阶段时，告警转为说明性文案，而不是失败告警。

线上复核（`POST /api/system/watchdog-run`）：

```
{ "vulnTemplates": [], "finished6hWithVuln": 0, "newVuln6h": 0, "newQuarantine6h": 0,
  "queued": 11, "busy": true, "zombies": [], "phantoms": [], "stalled": [], "expired": [] }
```

`quality-report` 的 `alerts` 已为空（此前 `no_findings` 常亮）。


### 3) 跑到 10%~90% 的任务被一次发布打断后直接判死

prod 实测（2026-11-30 05:45）：`status=4` 共 47 条，其中 **18 条创建于 11-29**，
`failCode` 全是 `reconciledStale`，进度分别是 10/50/60/80/90%。
把这些任务的 `progress/info` 拉出来看，模块是**跑完了**的（`outcome` 有产出、各 `*_end` 都有时间），
`wallClock` 显示 `scanMinutes 14 / idleMinutes 433` —— 也就是说它扫了 14 分钟，然后空转 7 小时才被判死。

时间点对得上：那批任务是 22:45–23:08 被判的，正是那次发版的窗口。
**一次发版（节点 `os.Exit(0)` 重启）就会制造一批这种任务**，代价是整条任务重扫一遍。
僵尸巡检（`SweepStaleTasks`）早就有「先重投、投满 3 次才判死」，
但对账收尾（`reconcile.finalizeStaleTasks`）没有，直接 `StaleFinalizeReason → status=4`。

改法（两条路径共用一把尺子）：

```
DecideStaleAction(progress, autoResumeCount, liveNodes, hookReady)   // 纯函数，单测钉住
  progress >= 100                    -> StaleFinalize（收尾成完成，绝不重投）
  autoResumeCount >= maxResumeAttempts(3) -> StaleFinalize（收尾成失败）
  !liveNodes || !hookReady           -> StaleSkip（不动，下一轮再看）
  其余                                -> StaleResume（投回队首 + autoResumeCount+1）
```

- 重投不自己实现队列：`reconcile.ResumeHook` 由 `task/common` 的 `init` 注册，
  走的是同一个 `CreateTaskScanResume`（队首、跳过新任务配额、磁盘/内存闸都在里面）；
  对账包因此不需要 import common，单测也不用连库。
- 投递被挡（没有可用节点 / 磁盘闸 / 内存闸 / 同前缀上限）→ **保持现状**，下一轮再试。
  把一次临时拥塞记成永久失败，是这个 bug 最贵的地方。
- 重投成功要落痕：`autoResumeCount+1`、清掉 `failReason/failCode/failParams`、
  `reconcileNote = 对账：节点已不在执行该任务，已重新投回队首继续跑`。
- 没有存活节点时**不投**：投出去没人领，只会把三次机会烧光。

验证：

```
go test ./internal/services/task/reconcile/...                    -> TestDecideStaleAction 6 个分支
go test -tags integration -run TestFinalizeStaleResumeThenFinalize -> 一条轮次里三种去向各自走对
  日志：taskreconcile: stale task resumed: it-reconcile-resume-… progress=50 attempts=1
        taskreconcile: queued->pending=0 orphan->pending=0 stale->resumed=1 stale->failed=2 (queued=0 current=0 live=true)
TestResumeHookRegistered                                          -> init 真的把 hook 接上了（空 hook 会让任务既不投也不收）
```

线上：部署 `757a65787` / `7fa2d23a4` 后容器启动日志里没有 `ResumeHook 未注册` 告警，
说明重投入口在生产进程里是接上的。这次发布本身没有制造出「孤儿任务」——
被打断的 4 条 `map-auto-1795984216-*` 被节点重新领走并跑到了 100%（`status=3`），
所以「真被打断 → 重投」这一步由上面那条集成用例证明，不拿线上碰运气。

### 遗留判断（需要人拍板，未擅自执行）

`vulnTemplates: []` 说明**线上没有任何模板启用漏洞扫描**，整个系统当前只做资产测绘。
要开漏洞面，给模板的 `VulnerabilityScan` 填模块与参数后重投任务即可——
但这会让真实目标开始跑漏洞模板，属于「投真实扫描」，不擅自改。

另：隔离区还有 85 条候选（`evidence-unverified-20261124` 76 条为主），
它们是历史证据不足被挡下的，不是新链路问题。
## 漏洞面为什么是空的：机制说清楚（2026-11-30 更正）

上一轮我给的结论是「线上没有任何模板启用 VulnerabilityScan，所以不跑漏洞扫描」。方向对，机制说得不准，这里更正并固化。

真实链路（`services/task/common.GetScanTemplate`）：

```
if len(template.VulList) != 0 {
    if contains(template.VulnerabilityScan, PluginNuclei) {   // ← 关键闸门
        把 VulList 拼成 "-t a.yaml,b.yaml" 注入 Parameters.VulnerabilityScan
    }
}
```

也就是说：**`vullist` 只决定「跑哪些模板」，真正的执行闸门是 `VulnerabilityScan` 数组里有没有 nuclei 插件 hash**。
线上实测：9 个模板里 6 个 `vullist=["All Poc"]`（或具体清单），但 `VulnerabilityScan` **全部为空** →
注入分支整段跳过 → 任务照跑、日志不报错、看板上只表现为「没有新漏洞」。

这种「配了清单但没勾插件」的错配，光看模板文档和界面都看不出来，所以补了一条自检：

```
vuln_scan | False | templates_with_vullist=6 nuclei_selected=0
         设置了清单但没勾 nuclei 插件: default,artex-recon-light-20261116,...（这些模板不会产出漏洞）
```

同时把 `config-check` 搬到界面上（系统状态页「配置自检」卡片）——这个接口此前只有 API，没有页面消费，
问题只能靠 curl 才看得见。卡片按项列出 通过/待处理 + 详情，可手动刷新；自检项名有中英韩三语标签。

**要开漏洞面，正确做法**：在模板的 `VulnerabilityScan` 阶段勾上 nuclei 插件（同时 `vullist` 填具体模板或 `All Poc`），
然后重投任务。这会让真实目标开始跑 nuclei 模板，属于投真实扫描，仍然等人拍板，不自作主张。
## 低产记忆：一个被实测否掉的假设（2026-11-30）

出发点：近 43 个 `map-auto` 任务里 6 个 `stats.asset=0`，看着像「槽位被空靶吃掉」。于是想给 feeder 加一条低产记忆
（跑完零产出就 7 天内不再排）。实现过程中被自己的实测否掉了两次，记下来：

**否掉 1：没跑完的任务看起来也像零产出。** 第一版只按 `stats.asset<=0 && stats.subdomain<=2` 判断，
结果刚投递几分钟的任务（stats 还没冻结）被 `n()` 折成 0，`amazonaws.com` / `visa.com` / `temu.com` 这些大站
全被标成低产。修法：只认 `status=3` 且 `stats` 存在的任务。

**否掉 2（关键）：任务没产出 ≠ 根域没价值。** 修完还剩 4 个：`atlassian.com`（asset=0/sub=1）、`t-mobile.com`、`posti.fi`、`amazonaws.com`。
去库里对一下库存就露馅了：

```
atlassian.com  subdomain=64  asset=107
posti.fi       subdomain=300 asset=171
t-mobile.com   subdomain=96  asset=46
```

数据是别的任务发现的，这次只是「没有新增」。而映射的价值正在于**过一段时间再扫能发现新东西**——
把这类根域拉黑等于自断房源。最终判据加了一条：该根域在库里的整体库存也必须很小（`inventory<=5`）才算低产。

**结论**：按修正后的判据，当前线上候选是 **0 个**——这个假设不成立，6 个零产出任务的根域都有存量资产。
功能保留（判据有单测钉住，包含 atlassian.com 这组真实数据的回归用例），命中时会打日志；
`--include-low-yield` 可临时绕过。

顺带修好一处长期隐患：`scripts/ci/unit_tests.sh` 只看前端 vitest，运维脚本的纯函数从来没进过门禁。
现在它也跑 `scripts/ops/test_mapping_feeder.py`（10 个用例），输出 `FEEDER_TESTS=PASS`。
这些判据写错属于「静默少扫」，比跑挂更难发现。
## 「现在快不快」有了数字，以及一个 14 倍的假 P90（2026-11-30）

`quality-report` 之前只有任务/漏洞计数，没有耗时——「扫得快不快」全靠感觉。这次补 `throughput`，并接到界面上：

```
finished24h=81 failed24h=11 median=69.2min p90=117.1min tasksPerHour=3.4
assets24h=10950 subdomains24h=17308 stragglers24h=18 sampled=63
```

口径有两处必须写清楚，否则数字会骗人：

1. **墙钟 = `creatTime` → `endTime`（含排队）**：这是用户真实等待时间；只算扫描时长会显得比体感乐观。
2. **耗时只统计「24h 内创建」的任务**。第一版没加这个限制，线上首测 `p90=8602 分钟`（≈143 小时）——
   那一批是「24h 内收尾、但几天前创建」的老任务（排队 + 巡检延迟收尾），把 P90 拉到几天量级，
   看起来像「每个任务都要几小时」。修正后 `p90=117.1 分钟`，**差 73 倍**。
   这类任务单独统计成 `stragglers24h=18`：它说明积压正在被消化，但不该混进本期耗时。

`finished24h`(81) 与 `sampled`(63) 的差额就是 stragglers —— 两个数字互相解释，不用猜。

同一个报告也开放给 Agent（MCP `get_quality_report`，`system:read`），与 Web 端共用 `BuildQualityReport`。
实测两边返回值逐字相同（`same: True`）；工具总数 109→110，读路径 52→53。
## 备份：有两条，但没有计划任务（2026-11-30）

自检新增 `backups` 项，把「有没有备份、多久没备份」变成可查事实：

```
backups | OK | count=2 newest=backup-20261128-044042.tar.gz age=45h total=6.5GB
```

现状要说清楚：线上只有两份 **11-28 手工创建**的备份（各 3.4GB），之后没有任何新备份，
也没有备份计划任务。之前这件事在界面上完全看不出来——只能靠人翻 `/api/backup/list`。

判定规则：一条都没有、或最新一条超过 7 天、或有残留 `lastError` → 红灯；备份进行中只在 detail 标注，不算失败。
时间解析失败（模型里 `createdAt` 是 RFC3339 字符串）时明确写「无法判断新鲜度」，不悄悄当成刚备份过。

**按当前状态，这条会在 5 天后自然变红**——因为它等的是一份不会再来的备份。那不是误报，是真话。
要不要加计划备份（每份 ~3.4GB，当前磁盘剩余 48.8%）是运维决策，留给 operator 定。
## 定时任务：`next_run_time` 一直是零值（2026-11-30）

翻库时看到 `scheduled` 集合里三件事：`github_intel_tick`（每分钟）、`Page Monitoring`（每日 16:00Z）、`deduplication`（`0 */3 * * *`）。
前两条有正常的 `last_run_time` / `next_run_time`，而 `deduplication` 是：

```
created_at=2026-11-29T18:25Z   last_run_time=0001-01-01   next_run_time=0001-01-01
```

根因：`executeJob` 只在**跑过一次之后**才写这两个时间；`AddJob` 插库时根本不写 `next_run_time`。
于是任何读这个字段的地方（配置页、运维巡检、外部告警）都会得出「这个任务永远不会跑」——而它其实排上了。

修法：`AddJob` / `UpdateJob` 在 `scheduler.Cron(...)` 成功后，立刻用 `schedJob.NextRun()` 回写一次；
`executeJob` 保持原样（它写的是「本次之后的下一跳」，语义正确）。

线上验证：重新保存去重配置后，库里 `next_run_time` 变成未来的具体时刻（本地 03:00，即 `0 */3` 的下一跳）。

### 新哨兵 `scheduled_jobs`

```
scheduled_jobs | OK | jobs=3 overdue=0 unscheduled=0 next=11-30 02:33
```

- `unscheduled`：`next_run_time` 是零值 —— 说明没排进调度器；
- `overdue`：`next_run_time` 早于现在 5 分钟以上 —— 说明调度器停了或 job 丢了；
- detail 带最近的 `next` 时间与前几个异常 job 名。

这条与 `backups` 一样，属于「看起来在跑、其实没跑」那类问题：修完一次不等于以后不会坏，得有哨兵盯着。
## 数据唯一性：子域 15.4% 是重复行（2026-11-30）

量产出时顺手算了一下唯一性，结果不太好看：

```
subdomain 194,269 条  →  重复组 22,810，重复多出 29,941 条（15.4%）
```

样本看得很清楚：同一个 host（如 `s2.rca.reastatic.net`）每次扫描都新插一条，
**因为 IP 变了就被当成新记录**；而「去重」子系统（配置页的去重开关 + 周期）存在，却从未跑过一轮。

另外两次「重复率 100%」是假信号，一并记下来免得下次重查：

- `asset` 按 `url` 分组：38,636 条 url 为空（非 HTTP 资产），全被并成一组；
- `UrlScan` 按 `url` 分组：该集合根本没有 `url` 字段（URL 存在 `output`/`input` 里），全是空值。

所以只把「subdomain 按 host」这条当作真信号。

动作上只做了**测量与暴露**，没有删数据：

- `quality-report` 新增 `uniqueness`（total / duplicateGroups / duplicateExtra / duplicatePct）；
- 系统状态页「测绘效率」卡片下补一行「数据唯一性」（三语）；
- 线上读数：`Uniqueness 194269 subdomains, 29941 duplicated rows (15.4%)`。

要不要跑一轮去重（会删除记录）是运维决定；顺带说明：即使跑了，下次扫描还会继续新增重复，
根治要改写入端（同 host 更新而不是插入），那是另一件事，需要单独验证不影响「每个任务产出了多少」的统计口径。
## 更正：漏洞面为空的第一道闸门在节点 env，不在模板（2026-11-30）

之前我把「没有漏洞产出」归因为「模板没勾 nuclei 插件」。翻节点配置后发现更直接的原因：

```
# /opt/scopesentry/scan/compose.yaml（prod-cb-tyo-app-01）
# 资产测绘档：尾部三个重模块用 sink 占位关掉（流水线是无条件建链的，只能这样关）
SS_SKIP_MODULES: "DirScan,WafScan,VulnerabilityScan,WebCrawler"
```

也就是说：**扫描容器本身就是测绘档**——VulnerabilityScan / DirScan / WafScan / WebCrawler 四个模块被显式跳过。
即使模板的 `VulnerabilityScan` 里勾了 nuclei 插件、`vullist` 填了清单，节点也不会执行这一段。

完整的两道闸门（缺一不可）：

1. **节点侧**：`SS_SKIP_MODULES` 不能包含 `VulnerabilityScan`（改 compose 后重启容器）；
2. **模板侧**：`VulnerabilityScan` 数组里要有 nuclei 插件 hash（`ed93b8af…`），`vullist` 决定跑哪些模板。

服务端读不到节点 env，所以自检只能从模板侧判断；这一条已写进 `vuln_scan` 的提示文案：
「另需确认节点未在 SS_SKIP_MODULES 里跳过 VulnerabilityScan」。

顺带：`WebCrawler` 也被跳过，这解释了部分任务 `url` 产出为 0 —— 不是爬虫没结果，是根本没跑。
要开漏洞面/爬虫，改 compose 的 `SS_SKIP_MODULES` 并重启 scan 容器，属于投真实扫描，等人拍板。

## 2026-11-30 05:00 实测：队列是满的，瓶颈在「已完成速率」而不是「投不进去」

```
任务总数 360：排队 12 / 运行 3 / 完成 151 / 失败 22 / 暂停 12
24h：完成 110（4.6/小时）、失败 11、中位 73 分钟、P90 113.8 分钟
24h 新增资产 14,813、子域名 35,703；stragglers 18
```

`mapping_feeder.py` 的 `--max-queue 12` 一直在生效：排队深度到 12 就不再投，所以队列**卡在**上限，
不是投不进去。真正的账是这样：喂料端每 15 分钟最多投 3 个任务（12/小时），排空速率是 4.6/小时 ——
**供给约为排空的 2.6 倍**，队列因此长期贴顶，新根域要排 2~3 小时才开扫。

结论：要提速只有两条路（都属操作决策，不擅自改）：
① 提高节点并发（`MAX_TASKS` 3 → 更高，需先确认节点 CPU/内存与目标站点承受度）；
② 加节点。单纯调大 `--max-queue` 只会让队列更长、等待更久，不增加吞吐。
