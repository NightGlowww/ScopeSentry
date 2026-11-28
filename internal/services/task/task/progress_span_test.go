package task

import (
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
)

// 「全部」列缺失时不能把跨度算成 0：2026-11-29 现场，节点不写 All，
// 于是「墙钟 vs 扫描」把整段时间都报成空档（48 小时全在排队，实际扫了 24 分钟）。
func TestAggregateSpanFallsBackToModuleRange(t *testing.T) {
	rows := []models.TaskProgressDetail{{
		Target:            "campaign.superdrug.com",
		URLScan:           []string{"2026-11-29 05:24:04", "2026-11-29 05:24:22"},
		DirScan:           []string{"2026-11-29 05:24:04", "2026-11-29 05:31:38"},
		VulnerabilityScan: []string{"2026-11-29 05:24:05", "2026-11-29 05:31:41"},
	}}
	got := AggregateModuleMinutes(rows)
	// 最早 05:24:04 → 最晚 05:31:41 = 7.6 分钟（并行模块取最长的链，不是相加）
	if got.SpanMinutes != 7.6 {
		t.Fatalf("跨度应由模块区间推出 7.6 分钟，实际 %v", got.SpanMinutes)
	}
}

// 有 All 时仍以 All 为准（那是节点给的目标级权威标记）。
func TestAggregateSpanPrefersAllColumn(t *testing.T) {
	rows := []models.TaskProgressDetail{{
		All:     []string{"2026-11-29 05:00:00", "2026-11-29 05:10:00"},
		DirScan: []string{"2026-11-29 05:00:00", "2026-11-29 05:20:00"},
	}}
	if got := AggregateModuleMinutes(rows); got.SpanMinutes != 10 {
		t.Fatalf("应以 All 为准 10 分钟，实际 %v", got.SpanMinutes)
	}
}
