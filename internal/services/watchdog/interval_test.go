package watchdog

import (
	"testing"
	"time"
)

// 周期配置错了会让告警要么噪音、要么等于没有 —— 边界直接钉住。
func TestParseIntervalMin(t *testing.T) {
	def := 5 * time.Minute
	cases := []struct {
		raw  string
		want time.Duration
	}{
		{"", def},
		{"  ", def},
		{"abc", def},
		{"0", def},
		{"-3", def},
		{"1", time.Minute},
		{"5", 5 * time.Minute},
		{"7", 7 * time.Minute},
		{"60", 60 * time.Minute},
		{"600", 60 * time.Minute}, // 上限：误配成十几小时等于关掉告警
	}
	for _, c := range cases {
		if got := parseIntervalMin(c.raw, def); got != c.want {
			t.Fatalf("parseIntervalMin(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}
