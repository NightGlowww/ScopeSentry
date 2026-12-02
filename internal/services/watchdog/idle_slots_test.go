package watchdog

import "testing"

// 这条告警误报的代价是运维去重启一台正在正常干活的节点，所以阈值必须逐条钉住。
func TestSlotIdleAlert(t *testing.T) {
	streak := map[string]int{}
	n := "node-x"

	// 跑满：清零
	for i := 0; i < 5; i++ {
		if slotIdleAlert(n, 9, 6, 6, streak) {
			t.Fatalf("跑满 6/6 不该告警")
		}
	}
	// 差 1 个槽位：也算正常（任务刚结束、队列刚补货的瞬间）
	if slotIdleAlert(n, 9, 5, 6, streak) {
		t.Fatalf("只差 1 个槽位不该告警")
	}
	// 差 2 个：连续 3 次才告警
	if slotIdleAlert(n, 9, 4, 6, streak) {
		t.Fatalf("第 1 次不该告警（可能是任务切换瞬间）")
	}
	if slotIdleAlert(n, 9, 4, 6, streak) {
		t.Fatalf("第 2 次不该告警")
	}
	if !slotIdleAlert(n, 9, 4, 6, streak) {
		t.Fatalf("连续 3 次没跑满必须告警（2026-12-02 实测卡了 6 小时才被发现）")
	}
	// 恢复后立刻清零，避免「回落后又立刻报一次」
	if slotIdleAlert(n, 9, 6, 6, streak) {
		t.Fatalf("恢复跑满后应清零")
	}
	if slotIdleAlert(n, 9, 4, 6, streak) {
		t.Fatalf("清零后第一次不该立刻告警")
	}
}

func TestSlotIdleAlertIgnoresEmptyQueueAndUnknownCap(t *testing.T) {
	streak := map[string]int{}
	for i := 0; i < 5; i++ {
		if slotIdleAlert("n", 0, 0, 6, streak) {
			t.Fatalf("队列空时没跑满是正常的（没活可干）")
		}
		if slotIdleAlert("n", 9, 0, 0, streak) {
			t.Fatalf("上限未知时不能告警（老节点不上报 maxTaskNum）")
		}
	}
}
