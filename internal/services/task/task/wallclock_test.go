package task

import (
	"testing"
	"time"
)

// 47 小时的任务只有 24 分钟在扫描：这条用例就是把这个现场钉住。
func TestWallClockSeparatesScanFromWaiting(t *testing.T) {
	now := time.Date(2026, 11, 29, 6, 0, 0, 0, time.Local)
	got := wallClock("2026-11-27 05:42:21", "2026-11-29 05:42:21", now, 24.2, 2, 2, false)
	if got.WallMinutes != 2880 {
		t.Fatalf("墙钟应为 2880 分钟，实际 %v", got.WallMinutes)
	}
	if got.ScanMinutes != 24.2 {
		t.Fatalf("扫描分钟应为 24.2，实际 %v", got.ScanMinutes)
	}
	if got.IdleMinutes != 2855.8 {
		t.Fatalf("空档应为 2855.8，实际 %v", got.IdleMinutes)
	}
}

// 只统计了当前页目标时不给空档，只给墙钟：否则会看着像「时间全在空转」。
func TestWallClockOmitsIdleWhenPageIsSampled(t *testing.T) {
	now := time.Date(2026, 11, 29, 6, 0, 0, 0, time.Local)
	got := wallClock("2026-11-29 05:00:00", "", now, 10, 50, 10, false)
	if !got.Sampled {
		t.Fatalf("覆盖不足应标 sampled")
	}
	if got.IdleMinutes != 0 {
		t.Fatalf("采样态不该给空档，实际 %v", got.IdleMinutes)
	}
	if got.WallMinutes != 60 {
		t.Fatalf("墙钟应为 60 分钟（endTime 为空取当前时刻），实际 %v", got.WallMinutes)
	}
}

func TestWallClockHandlesBadOrInvertedTimes(t *testing.T) {
	now := time.Date(2026, 11, 29, 6, 0, 0, 0, time.Local)
	if got := wallClock("", "", now, 5, 1, 1, false); got.WallMinutes != 0 {
		t.Fatalf("空开始时间应为 0，实际 %v", got.WallMinutes)
	}
	if got := wallClock("2026-11-29 06:00:00", "2026-11-29 05:00:00", now, 5, 1, 1, false); got.WallMinutes != 0 {
		t.Fatalf("时间倒挂应为 0，实际 %v", got.WallMinutes)
	}
}
