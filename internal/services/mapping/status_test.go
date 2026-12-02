package mapping

import (
	"context"
	"testing"
	"time"
)

// StatusOf 依赖真实库；这里只钉住「快速失败而不是死等」这条：
// 它挂在仪表盘首屏，,库没连上时必须立刻返回错误，不能把页面卡住。
func TestStatusOfFailsFastWithoutDB(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = StatusOf(ctx, 5)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("StatusOf 没有在 ctx 到期后返回，仪表盘会被拖住")
	}
}
