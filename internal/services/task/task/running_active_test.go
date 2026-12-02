package task

import (
	"testing"
	"time"
)

// 只在「节点声明在跑」时放行会把卡死任务永久保护起来：实测有任务停在 90% 四小时，
// autoResumeCount 已到上限 3，仍然每轮都被放行。这里钉住上界语义。
func TestRunningStillActiveBound(t *testing.T) {
	progressWatchMu.Lock()
	progressWatch = map[string]progressMark{}
	progressWatchMu.Unlock()

	now := time.Now()
	id := "task-a"
	protect := 10 * time.Minute

	// 第一次见到：记录并放行
	if !runningStillActive(id, 33, now, protect) {
		t.Fatalf("第一次观察应放行")
	}
	// 进度前进：续命
	if !runningStillActive(id, 80, now.Add(5*time.Minute), protect) {
		t.Fatalf("进度有变化应继续放行")
	}
	// 进度停在 80 超过窗口：不再保护
	if runningStillActive(id, 80, now.Add(16*time.Minute), protect) {
		t.Fatalf("进度 11 分钟没变必须停止保护，否则卡死任务永远杀不掉")
	}
	// 再动一次又能续命
	if !runningStillActive(id, 90, now.Add(17*time.Minute), protect) {
		t.Fatalf("进度再次变化应重新放行")
	}
}
