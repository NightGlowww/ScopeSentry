package watchdog

import "testing"

// 阈值错了代价是双向的：太松等于没告警（节点 6→4 无人发现），太紧会让运维重启一台正常节点。
func TestSlotIdleAlertTwoTiers(t *testing.T) {
	st := map[string]*slotIdleState{}
	// 满负荷：立刻清零
	for i := 0; i < 8; i++ {
		if got := slotIdleAlert("n", 9, 6, 6, st); got != "" {
			t.Fatalf("6/6 不该报，得到 %q", got)
		}
	}
	// 少 1 个：连续 5 次不报（任务切换的正常空档）
	for i := 0; i < 5; i++ {
		if got := slotIdleAlert("n", 9, 5, 6, st); got != "" {
			t.Fatalf("少 1 个第 %d 次不该报，得到 %q", i+1, got)
		}
	}
	// 第 6 次才 info
	if got := slotIdleAlert("n", 9, 5, 6, st); got != "info" {
		t.Fatalf("少 1 个持续 6 次应报 info，得到 %q", got)
	}
	// 突然少 2 个：连续 3 次即 warn
	st = map[string]*slotIdleState{}
	for i := 0; i < 2; i++ {
		if got := slotIdleAlert("n", 9, 4, 6, st); got != "" {
			t.Fatalf("少 2 个第 %d 次不该报，得到 %q", i+1, got)
		}
	}
	if got := slotIdleAlert("n", 9, 4, 6, st); got != "warn" {
		t.Fatalf("少 2 个持续 3 次应报 warn，得到 %q", got)
	}
	// 恢复后立刻清零：回落后不该马上再报一次
	if got := slotIdleAlert("n", 9, 6, 6, st); got != "" {
		t.Fatalf("恢复满负荷应清零，得到 %q", got)
	}
	if got := slotIdleAlert("n", 9, 5, 6, st); got != "" {
		t.Fatalf("清零后第一次不该报，得到 %q", got)
	}
}

// 队列空 / 分母未知时不判：没活可干时空着是正常的。
func TestSlotIdleAlertIgnoresEmptyQueue(t *testing.T) {
	st := map[string]*slotIdleState{}
	for i := 0; i < 10; i++ {
		if got := slotIdleAlert("n", 0, 0, 6, st); got != "" {
			t.Fatalf("队列空不该报，得到 %q", got)
		}
		if got := slotIdleAlert("n", 9, 0, 0, st); got != "" {
			t.Fatalf("分母未知不该报，得到 %q", got)
		}
	}
}
