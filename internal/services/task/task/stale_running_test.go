package task

import (
	"strings"
	"testing"
)

// 2026-12-02 的事故：节点 LPOP 取出任务后，任务就不在 NodeTask 列表里了，
// 于是「队列里有它」这条对正在跑的任务永远不成立；长模块期间进度键也不刷新，
// 每轮巡检都把在跑的任务判成僵尸（日志 stale->failed=5/6 反复出现）。
// 运行中声明是节点自己写的，必须参与判定。
func TestStaleSweeperConsultsRunningSet(t *testing.T) {
	src, err := readSource(t, "task.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	if !strings.Contains(src, "nodetasks.Hosts(") {
		t.Fatalf("SweepStaleTasks 必须查节点运行中声明，否则会把在跑的长任务判成僵尸")
	}
	if !strings.Contains(src, "if _, running := hosts[id]; running {") {
		t.Fatalf("查到运行中声明后要 continue，不能继续往下判 stale")
	}
}
