// Package redis_log_subscriber -----------------------------
// @file      : log_subscriber.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/01/XX XX:XX
// -------------------------------------------
package redis_log_subscriber

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Autumn-27/ScopeSentry/internal/services/project"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/task"
	"github.com/Autumn-27/ScopeSentry/internal/utils/nodetasks"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/config"
	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	redisdb "github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/common"
	"github.com/Autumn-27/ScopeSentry/internal/utils/redislist"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.uber.org/zap"
)

var (
	// GET_LOG_NAME 存储需要获取日志的节点名称列表
	GET_LOG_NAME []string
	logNameMutex sync.RWMutex

	// LOG_INFO 存储每个节点的日志信息
	LOG_INFO     map[string][]string
	logInfoMutex sync.RWMutex
)
var taskService task.Service
var projectService project.Service

func init() {
	LOG_INFO = make(map[string][]string)
	GET_LOG_NAME = make([]string, 0)
	taskService = task.NewService()
	projectService = project.NewService()
}

// SubscribeLogChannel 订阅 Redis 日志通道并处理消息
func SubscribeLogChannel() {
	channelName := "logs"
	logger.Info("Subscribed to channel", zap.String("channel", channelName))

	for {
		trySubscribe(channelName)
		// 如果连接失败，等待1秒后重试
		time.Sleep(2 * time.Second)
	}
}

// trySubscribe 尝试订阅 Redis 通道
func trySubscribe(channelName string) {
	ctx := context.Background()
	pubsub := redisdb.Client.Subscribe(ctx, channelName)
	defer pubsub.Close()

	// 验证订阅
	_, err := pubsub.Receive(ctx)
	if err != nil {
		logger.Error("Failed to subscribe to channel", zap.String("channel", channelName), zap.Error(err))
		return
	}

	ch := pubsub.Channel()
	logger.Info("Successfully subscribed to channel", zap.String("channel", channelName))

	for msg := range ch {
		if err := handleMessage(ctx, msg.Payload); err != nil {
			logger.Error("Failed to handle message", zap.Error(err))
			continue
		}
	}
}

// handleMessage 处理接收到的消息
func handleMessage(ctx context.Context, payload string) error {
	// 解析 JSON 数据
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(payload), &data); err != nil {
		return fmt.Errorf("failed to parse message: %w", err)
	}

	logName, ok := data["name"].(string)
	if !ok {
		return fmt.Errorf("invalid log name in message")
	}

	logContent, ok := data["log"].(string)
	if !ok {
		return fmt.Errorf("invalid log content in message")
	}

	//// 检查节点是否在 GET_LOG_NAME 中
	//logNameMutex.RLock()
	//inList := contains(GET_LOG_NAME, logName)
	//logNameMutex.RUnlock()
	//
	//if inList {
	//	logInfoMutex.Lock()
	//	if LOG_INFO[logName] == nil {
	//		LOG_INFO[logName] = make([]string, 0)
	//	}
	//	LOG_INFO[logName] = append(LOG_INFO[logName], logContent)
	//	logInfoMutex.Unlock()
	//}
	logger.Info(fmt.Sprintf("%s %s", logName, logContent))
	// 如果包含 "Register Success"，检查节点任务
	if strings.Contains(logContent, "Register Success") {
		if err := checkNodeTask(ctx, logName); err != nil {
			logger.Error("Failed to check node task", zap.String("node", logName), zap.Error(err))
		}
	}
	if strings.Contains(logContent, "Task end") {
		go func() {
			err := taskService.TaskProgress(context.Background())
			if err != nil {
				return
			}
			// 任务产物已落库:自愈项目资产关联并回填 AssetCount(见 issue #338)。
			// 扫描结果入库不携带 project 字段,若不在任务结束处补盖章,
			// MCP/API 按项目过滤将始终拿不到数据。
			if err := projectService.RefreshProjectAssociations(context.Background()); err != nil {
				logger.Error("Failed to refresh project asset associations", zap.Error(err))
			}
		}()
	}

	// 将日志推送到 Redis list。
	//
	// issue #285：以前这里靠进程内计数器兜底，超过 logs.total_logs 就 DEL 整个 key——
	// 计数只在单进程内存里，重启归零、多实例各数一份；一旦触发还把历史日志全清掉。
	// 现在改成每次写入后 LTRIM，只保留最新 N 条：上限恒定、重启/多实例都成立，
	// 也不会再出现「整段日志突然消失」。
	logKey := fmt.Sprintf("log:%s", logName)
	maxLen := redislist.MaxLenFromConfig(config.GetTotalLogs())
	if err := redislist.PushCapped(ctx, redisdb.Client, logKey, maxLen, logContent); err != nil {
		return fmt.Errorf("failed to push log to Redis: %w", err)
	}

	return nil
}

// checkNodeTaskMu 串行化 checkNodeTask：
// 节点启动时可能连续产生多条 Register Success，并发执行会让每个调用都在
// 「队列还是空的」时刻读到同样的状态，于是同一个任务被推 3 次（2026-11-20 实测）。
// 加锁后再做队列去重才真正有效。
var checkNodeTaskMu sync.Mutex

// checkNodeTask 检查节点任务并推送任务数据
func checkNodeTask(ctx context.Context, nodeName string) error {
	checkNodeTaskMu.Lock()
	defer checkNodeTaskMu.Unlock()
	// 查询未完成且处于待开始/运行中的任务。
	// 待开始（0）的任务同样需要推送给节点，否则节点上线后永远领不到任务。见 issue #288。
	filter := bson.M{
		"progress": bson.M{"$ne": 100},
		"status":   bson.M{"$in": []int{constants.TaskStatusPending, constants.TaskStatusRunning}},
		"$or": []bson.M{
			{"node": nodeName},
			{"allNode": true},
		},
	}

	opts := options.Find()
	cursor, err := mongodb.DB.Collection("task").Find(ctx, filter, opts)
	if err != nil {
		return fmt.Errorf("failed to find tasks: %w", err)
	}
	defer cursor.Close(ctx)

	var tasks []models.Task
	if err := cursor.All(ctx, &tasks); err != nil {
		return fmt.Errorf("failed to decode tasks: %w", err)
	}

	if len(tasks) == 0 {
		return nil
	}

	// 获取任务服务
	taskService := common.NewService()

	// 去重：节点每次上报 Register Success 都会走到这里，
	// 不去重就会把同一任务重复塞进队列（2026-11-20 实测一个任务被推了 12 次，
	// 队列 28 条里只有 9 个不同任务，既浪费 Redis 也让「排队数」失真）。
	alreadyQueued := map[string]bool{}
	nodeTaskKey := fmt.Sprintf("NodeTask:%s", nodeName)
	if items, lerr := redisdb.Client.LRange(ctx, nodeTaskKey, 0, -1).Result(); lerr == nil {
		for _, raw := range items {
			var payload struct {
				ID string `json:"id"`
			}
			if json.Unmarshal([]byte(raw), &payload) == nil && payload.ID != "" {
				alreadyQueued[payload.ID] = true
			}
		}
	}

	// 已在跑的也别再推一次。
	//
	// 2026-12-03 定位：查询条件里 status ∈ {待开始, 运行中}，而节点取到任务后是 LPOP，
	// 队列里就没有它了 —— 于是「正在跑」的任务每次节点上报都会被**重新推进队列**。
	// 同一条任务于是同时存在于「队列」和「运行中集合」两处：服务端一会儿按队列把它当排队、
	// 一会儿按声明把它当运行中，状态每两分钟翻一次（日志里 promoted=5/6 连续刷屏），
	// 节点还可能把同一个根域重复跑一遍 —— 重扫出来的资产是 upsert，不会新增文档，
	// 表现就是「任务一直在跑、资产产出却是 0」。
	//
	// 运行中集合是节点自己写的，比 status 字段更可信，用它再挡一次。
	runningNow := map[string]bool{}
	for _, id := range nodetasks.IDsOf(ctx, redisdb.Client, nodeName) {
		runningNow[id] = true
	}

	// 处理每个任务
	skippedRunning := 0
	for _, taskDoc := range tasks {
		if alreadyQueued[taskDoc.ID.Hex()] {
			continue
		}
		if runningNow[taskDoc.ID.Hex()] {
			skippedRunning++
			continue
		}
		// 获取任务模板数据
		scanTemplate, err := taskService.GetScanTemplate(context.Background(), &taskDoc)
		if err != nil {
			logger.Error("Failed to get scan template", zap.String("task_id", taskDoc.ID.Hex()), zap.Error(err))
			continue
		}

		// 将任务数据序列化为 JSON
		taskDataJSON, err := json.Marshal(scanTemplate)
		if err != nil {
			logger.Error("Failed to marshal task data", zap.String("task_id", taskDoc.ID.Hex()), zap.Error(err))
			continue
		}

		// 推送到 Redis（nodeTaskKey 已在循环外算好）。
		//
		// 大根域（名字以 giant- 开头，由 feeder 的慢车道创建）插到队首。
		// 依据是单位槽位产出：300+ 档实测 243 资产/46 分钟 ≈ 5.3 资产每槽位分钟，
		// 当前主力档位约 1.1 —— 让大根域排到队尾等 100 分钟，等于用 1.1 的产能占着槽位。
		// 注意只影响**顺序**，不影响谁被派出去（派发频率仍由 feeder 按小时节流）。
		if strings.HasPrefix(taskDoc.Name, "giant-") {
			if err := redisdb.Client.LPush(ctx, nodeTaskKey, taskDataJSON).Err(); err != nil {
				logger.Error("Failed to push node task (priority)", zap.String("node", nodeName), zap.Error(err))
				continue
			}
			logger.Info(fmt.Sprintf("checkNodeTask: node=%s pushed giant task to front: %s", nodeName, taskDoc.Name))
			continue
		}
		if err := redisdb.Client.RPush(ctx, nodeTaskKey, taskDataJSON).Err(); err != nil {
			logger.Error("Failed to push node task", zap.String("node", nodeName), zap.Error(err))
			continue
		}
	}
	// 有跳过就记一条：这条日志是「重复投递」是否还在发生的唯一观测点。
	if skippedRunning > 0 {
		logger.Info(fmt.Sprintf("checkNodeTask: node=%s skipped %d already-running task(s)", nodeName, skippedRunning))
	}

	return nil
}

// contains 检查字符串切片是否包含指定字符串
func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// AddLogName 添加需要获取日志的节点名称
func AddLogName(name string) {
	logNameMutex.Lock()
	defer logNameMutex.Unlock()

	if !contains(GET_LOG_NAME, name) {
		GET_LOG_NAME = append(GET_LOG_NAME, name)
	}
}

// RemoveLogName 移除需要获取日志的节点名称
func RemoveLogName(name string) {
	logNameMutex.Lock()
	defer logNameMutex.Unlock()

	for i, n := range GET_LOG_NAME {
		if n == name {
			GET_LOG_NAME = append(GET_LOG_NAME[:i], GET_LOG_NAME[i+1:]...)
			break
		}
	}
}

// GetLogInfo 获取节点的日志信息
func GetLogInfo(name string) []string {
	logInfoMutex.RLock()
	defer logInfoMutex.RUnlock()

	logs := LOG_INFO[name]
	if logs == nil {
		return []string{}
	}
	return logs
}

// PopLogInfo 弹出节点的日志信息
func PopLogInfo(name string) string {
	logInfoMutex.Lock()
	defer logInfoMutex.Unlock()

	logs := LOG_INFO[name]
	if logs == nil || len(logs) == 0 {
		return ""
	}

	log := logs[0]
	LOG_INFO[name] = logs[1:]
	return log
}
