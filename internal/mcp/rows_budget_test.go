package mcp

import (
	"encoding/json"
	"testing"
)

// 造 n 行某 IP 的端口行，第一行带跨度（与线上返回的形状一致：组内续行跨度为 0）。
func ipRows(ip string, port string, n int, pad int) []any {
	rows := make([]any, 0, n)
	for i := 0; i < n; i++ {
		row := map[string]any{
			"ip":          ip,
			"port":        port,
			"ipRowSpan":   0,
			"portRowSpan": 0,
			"banner":      string(make([]byte, pad)),
		}
		if i == 0 {
			row["ipRowSpan"] = n
			row["portRowSpan"] = n
		}
		rows = append(rows, row)
	}
	return rows
}

func spanOf(rows []any, i int, key string) int {
	m := rows[i].(map[string]any)
	v, _ := m[key].(int)
	return v
}

func keyOf(rows []any, i int, key string) string {
	m := rows[i].(map[string]any)
	v, _ := m[key]
	return toString(v)
}

func toString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// assertSpansMatch 断言真正的不变量：每个组（IP / IP+端口）首行的跨度等于该组在本段里的行数。
// 这是前端 el-table 合并单元格的唯一前提，比「等于某个固定数字」更接近契约。
func assertSpansMatch(t *testing.T, rows []any) {
	t.Helper()
	for i := 0; i < len(rows); {
		ip := keyOf(rows, i, "ip")
		j := i
		for j < len(rows) && keyOf(rows, j, "ip") == ip {
			j++
		}
		if got := spanOf(rows, i, "ipRowSpan"); got != j-i {
			t.Fatalf("ipRowSpan=%d 但该 IP 在本段有 %d 行（首行下标 %d）", got, j-i, i)
		}
		for k := i; k < j; {
			port := keyOf(rows, k, "port")
			m := k
			for m < j && keyOf(rows, m, "port") == port {
				m++
			}
			if got := spanOf(rows, k, "portRowSpan"); got != m-k {
				t.Fatalf("portRowSpan=%d 但该端口在本段有 %d 行（首行下标 %d）", got, m-k, k)
			}
			k = m
		}
		i = j
	}
}

func TestTrimRowsByGroupBudget_NoTrim(t *testing.T) {
	rows := append(ipRows("1.1.1.1", "80", 3, 10), ipRows("2.2.2.2", "443", 2, 10)...)
	kept, dropped, changed := trimRowsByGroupBudget(rows, "ip", []string{"ipRowSpan", "portRowSpan"}, 1<<20)
	if changed || dropped != 0 || len(kept) != 5 {
		t.Fatalf("changed=%v dropped=%d len=%d, want false/0/5", changed, dropped, len(kept))
	}
	if spanOf(kept, 0, "ipRowSpan") != 3 || spanOf(kept, 3, "ipRowSpan") != 2 {
		t.Fatalf("未裁剪时跨度不该被改动")
	}
}

// 线上那一例：整组放不下 → 按行截断，ipRowSpan 必须跟着实际行数走。
func TestTrimRowsByGroupBudget_ClampsIpSpan(t *testing.T) {
	rows := append(ipRows("194.156.202.140", "1023", 200, 200), ipRows("9.9.9.9", "80", 5, 200)...)
	one, _ := json.MarshalIndent(rows[0], "", "  ")
	kept, _, changed := trimRowsByGroupBudget(rows, "ip", []string{"ipRowSpan", "portRowSpan"}, (len(one)+2)*40)
	if !changed {
		t.Fatalf("应当发生裁剪")
	}
	if len(kept) == 0 || len(kept) >= 200 {
		t.Fatalf("len=%d，应当是部分保留", len(kept))
	}
	if got := spanOf(kept, 0, "ipRowSpan"); got != len(kept) {
		t.Fatalf("ipRowSpan=%d，want %d（必须等于本页实际行数）", got, len(kept))
	}
	assertSpansMatch(t, kept)
}

// 端口子组被切开 + 后一个 IP 整组丢失：跨度仍须自洽。
func TestTrimRowsByGroupBudget_PortSpanOnCut(t *testing.T) {
	rows := append(ipRows("3.3.3.3", "443", 2, 90), ipRows("3.3.3.3", "8443", 4, 90)...)
	rows = append(rows, ipRows("5.5.5.5", "22", 3, 90)...)
	one, _ := json.MarshalIndent(rows[0], "", "  ")
	kept, dropped, changed := trimRowsByGroupBudget(rows, "ip", []string{"ipRowSpan", "portRowSpan"}, (len(one)+2)*3)
	if !changed {
		t.Fatalf("应当发生裁剪")
	}
	if len(kept) < 2 || len(kept) > 3 {
		t.Fatalf("len=%d，want 2..3", len(kept))
	}
	assertSpansMatch(t, kept)
	if dropped > 0 && keyOf(kept, len(kept)-1, "ip") == "5.5.5.5" {
		t.Fatalf("被丢的组不该还留在结果里")
	}
}

func TestTrimRowsByGroupBudget_Edge(t *testing.T) {
	if kept, d, ch := trimRowsByGroupBudget(nil, "ip", []string{"ipRowSpan"}, 100); ch || d != 0 || len(kept) != 0 {
		t.Fatalf("空列表应当原样返回")
	}
	rows := ipRows("1.1.1.1", "80", 2, 10)
	if kept, _, ch := trimRowsByGroupBudget(rows, "ip", []string{"ipRowSpan"}, 0); ch || len(kept) != 2 {
		t.Fatalf("零预算应当是 no-op")
	}
}

func TestTrimRowsByGroupBudget_JsonRoundTrip(t *testing.T) {
	rows := ipRows("4.4.4.4", "80", 10, 120)
	kept, _, _ := trimRowsByGroupBudget(rows, "ip", []string{"ipRowSpan", "portRowSpan"}, 800)
	if _, err := json.Marshal(kept); err != nil {
		t.Fatalf("marshal: %v", err)
	}
	assertSpansMatch(t, kept)
}
