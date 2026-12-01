package worker

import (
	"os"
	"strings"
	"testing"
)

// Run 只能是「启动并返回」：一旦它在返回前取消自己的 ctx，两个常驻 worker
// 会在进程起来几秒内永久退出，而任务、资产、队列全都正常，没人看得见。
// 2026-12-01 的线上事故就是这么来的：IPAssetTmp 积压 6.8 万条、IPAsset 37 小时没有新写入、
// 资产截图全空。这条断言直接读源码，防止 defer cancel() 被写回来。
func TestRunDoesNotCancelWorkerContext(t *testing.T) {
	src, err := os.ReadFile("start.go")
	if err != nil {
		t.Fatalf("读取 start.go 失败: %v", err)
	}
	body := string(src)
	for _, bad := range []string{"defer cancel()", "WithCancel", "cancel()"} {
		if strings.Contains(body, bad) {
			t.Fatalf("start.go 里出现了 %q：Run 不能取消自己的 ctx，否则 ScreenshotHandle / IPAssetHandle 会被立刻停掉", bad)
		}
	}
	if !strings.Contains(body, "go IPAssetHandle(ctx)") || !strings.Contains(body, "go ScreenshotHandle(ctx)") {
		t.Fatal("start.go 必须同时启动 ScreenshotHandle 与 IPAssetHandle")
	}
}
