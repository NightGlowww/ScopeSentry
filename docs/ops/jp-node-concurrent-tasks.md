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
