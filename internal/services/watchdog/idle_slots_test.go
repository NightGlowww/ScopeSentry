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

// 分母必须来自节点自己的峰值：上报的 maxTaskNum 是模块池并发（实测 10），
// 而取任务循环只有 6 —— 用错分母会在满负荷时也亮告警，恒亮的告警等于没有告警。
func TestSlotIdleAlertUsesSelfPeak(t *testing.T) {
	streak := map[string]int{}
	// 节点近一小时峰值为 6：跑 6 个是满的，跑 5 个允许（切换瞬间），跑 4 个才判异常
	if slotIdleAlert("n", 9, 6, 6, streak) {
		t.Fatalf("6/6 满负荷不该告警")
	}
	if slotIdleAlert("n", 9, 5, 6, streak) {
		t.Fatalf("差 1 个槽位不该告警")
	}
	for i := 0; i < 3; i++ {
		slotIdleAlert("n", 9, 4, 6, streak)
	}
	if !slotIdleAlert("n", 9, 4, 6, streak) {
		t.Fatalf("连续 3 次 4/6 必须告警")
	}
	// 同一个函数配上被高报的分母（10）时，6 个也会被判成空闲 —— 这正是要避免的误报形态，
	// 说明调用方必须传「自身峰值」而不是 maxTaskNum。
	streak2 := map[string]int{}
	for i := 0; i < 3; i++ {
		slotIdleAlert("n", 9, 6, 10, streak2)
	}
	if !slotIdleAlert("n", 9, 6, 10, streak2) {
		t.Fatalf("分母 10 时 6 个应被判空闲（反证：不能拿 maxTaskNum 当分母）")
	}
}
