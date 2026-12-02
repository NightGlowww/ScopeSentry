package mcp

import (
	"strings"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
)

// 状态过滤是「队列现在什么情况」这个问题的唯一入口：名字映射错了，Agent 会拿着「运行中」
// 去查暂停的任务，然后得出「队列空了」的结论。
func TestParseTaskStatusFilter(t *testing.T) {
	cases := []struct {
		in   string
		want *int
	}{
		{"", nil},
		{"  ", nil},
		{"all", nil},
		{"-1", nil},
		{"pending", intPtr(constants.TaskStatusPending)},
		{"Queued", intPtr(constants.TaskStatusPending)},
		{"running", intPtr(constants.TaskStatusRunning)},
		{" RUNNING ", intPtr(constants.TaskStatusRunning)},
		{"paused", intPtr(constants.TaskStatusPaused)},
		{"stopped", intPtr(constants.TaskStatusPaused)},
		{"finished", intPtr(constants.TaskStatusFinished)},
		{"done", intPtr(constants.TaskStatusFinished)},
		{"failed", intPtr(constants.TaskStatusFailed)},
		{"3", intPtr(constants.TaskStatusFinished)},
		{"0", intPtr(constants.TaskStatusPending)},
	}
	for _, c := range cases {
		got, err := parseTaskStatusFilter(c.in)
		if err != nil {
			t.Fatalf("%q 不该报错：%v", c.in, err)
		}
		if c.want == nil {
			if got != nil {
				t.Fatalf("%q 应当不过滤，got=%d", c.in, *got)
			}
			continue
		}
		if got == nil || *got != *c.want {
			t.Fatalf("%q 应映射成 %d，got=%v", c.in, *c.want, got)
		}
	}

	// 越界与拼错必须报错并说清可用取值：静默当成「全部」会让「查失败任务」返回全量，
	// 调用方以为「失败的一个都没有」。
	for _, bad := range []string{"5", "-2", "finished_", "runing"} {
		_, err := parseTaskStatusFilter(bad)
		if err == nil {
			t.Fatalf("%q 必须报错", bad)
		}
		if !strings.Contains(err.Error(), "0-4") && !strings.Contains(err.Error(), "pending") {
			t.Fatalf("%q 的报错要列出可用取值：%v", bad, err)
		}
	}
}

func intPtr(v int) *int { return &v }

// 排序字段校验：不合法必须报错，不能悄悄退回默认顺序。
func TestParseTaskSortFilter(t *testing.T) {
	for _, ok := range []string{"", "  ", "creatTime:desc", "status:asc", "name", "taskNum:asc"} {
		got, err := parseTaskSortFilter(ok)
		if err != nil {
			t.Fatalf("%q 不该报错：%v", ok, err)
		}
		if ok == "" && got != "" {
			t.Fatalf("空排序应原样返回空串，got=%q", got)
		}
	}
	_, err := parseTaskSortFilter("password:desc")
	if err == nil {
		t.Fatalf("非法排序字段必须报错（静默退回默认顺序会误导调用方）")
	}
	if !strings.Contains(err.Error(), "creatTime") {
		t.Fatalf("报错要列出可用字段：%v", err)
	}
}
