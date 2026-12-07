package watchdog

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/failreason"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/taskstats"
	redisdriver "github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// startFakeRedis 启动一个只实现 KEYS/SMEMBERS/GET 的极简内存 RESP2 服务，用于离线单测 busyTaskIDs。
func startFakeRedis(t *testing.T, sets map[string][]string, strs map[string]string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake redis: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakeRedisConn(conn, sets, strs)
		}
	}()
	return ln.Addr().String()
}

func serveFakeRedisConn(conn net.Conn, sets map[string][]string, strs map[string]string) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	for {
		args, err := readRESPArray(r)
		if err != nil || len(args) == 0 {
			return
		}
		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "PING":
			_, _ = conn.Write([]byte("+PONG\r\n"))
		case "CLIENT":
			_, _ = conn.Write([]byte("+OK\r\n"))
		case "KEYS":
			pattern := ""
			if len(args) > 1 {
				pattern = args[1]
			}
			var matched []string
			switch pattern {
			case "node:*:runningTasks":
				for k := range sets {
					if strings.HasPrefix(k, "node:") && strings.HasSuffix(k, ":runningTasks") {
						matched = append(matched, k)
					}
				}
			case "node:*:currentTask":
				for k := range strs {
					if strings.HasPrefix(k, "node:") && strings.HasSuffix(k, ":currentTask") {
						matched = append(matched, k)
					}
				}
			}
			writeRESPArray(conn, matched)
		case "SMEMBERS":
			var vals []string
			if len(args) > 1 {
				vals = sets[args[1]]
			}
			writeRESPArray(conn, vals)
		case "GET":
			if len(args) > 1 {
				if v, ok := strs[args[1]]; ok {
					_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(v), v)
					continue
				}
			}
			_, _ = conn.Write([]byte("$-1\r\n"))
		default:
			_, _ = conn.Write([]byte("-ERR unsupported\r\n"))
		}
	}
}

func readRESPArray(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return nil, fmt.Errorf("unexpected RESP header %q", line)
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		blenLine, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		blenLine = strings.TrimRight(blenLine, "\r\n")
		blen, err := strconv.Atoi(strings.TrimPrefix(blenLine, "$"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, blen+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		out = append(out, string(buf[:blen]))
	}
	return out, nil
}

func writeRESPArray(conn net.Conn, items []string) {
	_, _ = fmt.Fprintf(conn, "*%d\r\n", len(items))
	for _, it := range items {
		_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(it), it)
	}
}

func TestBusyTaskIDsAndPhantomProtection(t *testing.T) {
	// nil redis.Client 安全返回空映射
	origClient := redis.Client
	redis.Client = nil
	t.Cleanup(func() { redis.Client = origClient })
	if got := busyTaskIDs(context.Background()); len(got) != 0 {
		t.Fatalf("nil client must return empty map, got %#v", got)
	}

	addr := startFakeRedis(t,
		map[string][]string{
			"node:node-a:runningTasks": {"task-set-1", "task-set-2"},
		},
		map[string]string{
			"node:node-b:currentTask": "task-csv-1,task-csv-2",
		},
	)
	cli := redisdriver.NewClient(&redisdriver.Options{
		Addr:     addr,
		Protocol: 2,
	})
	t.Cleanup(func() { _ = cli.Close() })
	redis.Client = cli

	busy := busyTaskIDs(context.Background())
	for id, wantNode := range map[string]string{
		"task-set-1": "node-a",
		"task-set-2": "node-a",
		"task-csv-1": "node-b",
		"task-csv-2": "node-b",
	} {
		if busy[id] != wantNode {
			t.Fatalf("busy[%q] = %q, want %q (full=%#v)", id, busy[id], wantNode, busy)
		}
	}

	now := time.Date(2026, 12, 8, 2, 0, 0, 0, time.Local)
	staleWrite := now.Add(-45 * time.Minute) // 超过 phantomAfter=20m

	// 并发运行中的每个任务都必须受保护，即使进度写入已超过 20 分钟
	for _, id := range []string{"task-set-1", "task-set-2", "task-csv-1", "task-csv-2"} {
		if _, ok := phantomCandidate(id, busy, map[string]bool{}, staleWrite, now); ok {
			t.Fatalf("concurrent busy task %q must NOT be marked phantom", id)
		}
	}

	// 队列中的任务同样受保护
	queued := map[string]bool{"task-queued": true}
	if _, ok := phantomCandidate("task-queued", busy, queued, staleWrite, now); ok {
		t.Fatalf("queued task must NOT be marked phantom")
	}

	// 未到 20m 或无进度记录不判定
	if _, ok := phantomCandidate("task-orphan", busy, queued, now.Add(-19*time.Minute), now); ok {
		t.Fatalf("task below phantomAfter must NOT be marked phantom")
	}
	if _, ok := phantomCandidate("task-orphan", busy, queued, time.Time{}, now); ok {
		t.Fatalf("task with zero lastWrite must NOT be marked phantom")
	}

	// 既不在节点运行、也不在队列中且超过 20m 无进度，应判定为幽灵任务
	dur, ok := phantomCandidate("task-orphan", busy, queued, staleWrite, now)
	if !ok || dur != 45*time.Minute {
		t.Fatalf("orphan task got (dur=%v, ok=%v), want (45m, true)", dur, ok)
	}
}

func TestBuildExpiredSetFailCodeAndParams(t *testing.T) {
	maxAge := 72 * time.Hour
	created := "2026-12-01 10:00:00"
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	reason := "排队超过 " + maxAge.String() + " 仍未开始（创建于 " + created + "），已过期并移出队列；需要的话 retest 即可重新排队"

	set := buildExpiredSet(maxAge, created, reason, now)
	if set["status"] != 4 {
		t.Fatalf("status = %v, want 4", set["status"])
	}
	if set["endTime"] != "2026-12-08 10:00:00" {
		t.Fatalf("endTime = %v", set["endTime"])
	}
	if set["failCode"] != "queueExpired" {
		t.Fatalf("failCode = %v, want queueExpired", set["failCode"])
	}
	params, ok := set["failParams"].(bson.M)
	if !ok {
		t.Fatalf("failParams type = %T, want bson.M", set["failParams"])
	}
	if params["after"] != "72h0m0s" || params["created"] != created {
		t.Fatalf("failParams = %#v, want after=72h0m0s created=%q", params, created)
	}

	// 与 failreason.Parse 对齐：结构化参数和回填解析器必须一致
	parsedCode, parsedParams := failreason.Parse(reason)
	if parsedCode != "queueExpired" {
		t.Fatalf("failreason.Parse code = %q, want queueExpired", parsedCode)
	}
	if parsedParams["after"] != params["after"] || parsedParams["created"] != params["created"] {
		t.Fatalf("failreason.Parse params = %#v, want %#v", parsedParams, params)
	}
}

func TestResolveZombieTaskInfoNotificationName(t *testing.T) {
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.Local)
	nodeName := "node-jp-01"
	taskID := "675400000000000000000001"
	zombieSet := terminalSet(42, "节点 node-jp-01 心跳停在 ...", "nodeHeartbeatStale", bson.M{
		"node":  nodeName,
		"at":    "2026-12-08 02:30:00",
		"after": StaleAfter.String(),
	}, now)

	// 有任务名时，通知用任务名而非节点名
	notifyName, freezeName := resolveZombieTaskInfo("  prod-api-scan  ", taskID)
	if notifyName != "prod-api-scan" || freezeName != "prod-api-scan" {
		t.Fatalf("got (%q, %q), want (%q, %q)", notifyName, freezeName, "prod-api-scan", "prod-api-scan")
	}
	msg := taskstats.FormatTerminalMessage(notifyName, zombieSet)
	if !strings.Contains(msg, "任务「prod-api-scan」失败") {
		t.Fatalf("notification message must contain task name, got %q", msg)
	}
	if strings.Contains(msg, "任务「"+nodeName+"」") {
		t.Fatalf("notification message must NOT use node name as task name: %q", msg)
	}

	// 任务名为空时，通知回退到 taskID（仍不是节点名），freezeName 保持空串以防全库统计
	notifyFallback, freezeEmpty := resolveZombieTaskInfo("   ", taskID)
	if notifyFallback != taskID || freezeEmpty != "" {
		t.Fatalf("fallback got (%q, %q), want (%q, %q)", notifyFallback, freezeEmpty, taskID, "")
	}
	fallbackMsg := taskstats.FormatTerminalMessage(notifyFallback, zombieSet)
	if !strings.Contains(fallbackMsg, "任务「"+taskID+"」失败") {
		t.Fatalf("fallback message must contain taskID, got %q", fallbackMsg)
	}

	// nil collection 安全返回 (0, "")
	if p, n := taskMeta(context.Background(), nil, primitive.NewObjectID()); p != 0 || n != "" {
		t.Fatalf("taskMeta(nil) = (%d, %q), want (0, \"\")", p, n)
	}
}
