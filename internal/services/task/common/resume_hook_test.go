package common

import (
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/services/task/reconcile"
)

// 对账「先重投、再收尾」靠 init 把 ResumeHook 接上。
// 这一条不是形式主义：hook 为空时对账会走 StaleSkip —— 僵死任务既不会被重投、
// 也不会被收尾，任务列表里就永远挂着一批「待开始 80%」的记录（比判死更难看出来）。
// 2026-11-30 加。
func TestResumeHookRegistered(t *testing.T) {
	if reconcile.ResumeHook == nil {
		t.Fatal("reconcile.ResumeHook 未注册：对账将只跳过不重投，僵死任务永远不会收尾")
	}
}
