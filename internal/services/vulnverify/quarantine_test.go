package vulnverify

import "testing"

// 处置动作只认三个受控值：动作决定数据往哪个集合走，拼错的字符串必须报错，
// 而不是静默无操作（那会让人以为「点了没反应」其实什么都没发生）。
func TestNormalizeTriageAction(t *testing.T) {
	cases := map[string]string{
		"confirm":   "confirm",
		"CONFIRM":   "confirm",
		" approve ": "confirm",
		"reject":    "reject",
		"deny":      "reject",
		"reopen":    "reopen",
		"pending":   "reopen",
	}
	for in, want := range cases {
		got, err := NormalizeTriageAction(in)
		if err != nil {
			t.Fatalf("%q 应被接受: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"", "delete", "confirm_all", "1"} {
		if _, err := NormalizeTriageAction(bad); err == nil {
			t.Fatalf("%q 必须被拒绝", bad)
		}
	}
}
