package mcp

import "testing"

// 归并错了，房源数就会差几倍 —— 这是「还要扫多久」这个回答的全部地基。
func TestNormalizeRootSet(t *testing.T) {
	raw := []interface{}{
		"qaa.priceline.com", // 三段主机名，应归到 priceline.com
		"qab.priceline.com",
		"priceline.com",
		"a.b.example.co.uk",  // 多段后缀：取两段会得到 co.uk 这个假根域
		".dirty.example.com", // 前导点脏值，归一后仍是 example.com
		"",                   // 脏值
		"no-dot",             // 脏值
		nil,                  // 脏值
		"10.0.0.1",           // IP 不该冒充房源
	}
	set, dirty := normalizeRootSet(raw)
	for _, want := range []string{"priceline.com", "example.co.uk", "example.com"} {
		if _, ok := set[want]; !ok {
			t.Fatalf("缺少 %q，实际 %v", want, keys(set))
		}
	}
	// 关键：三段主机名不能各自成房源，否则房源数会虚高
	if _, ok := set["qaa.priceline.com"]; ok {
		t.Fatalf("qaa.priceline.com 不该作为一个独立根域")
	}
	if _, ok := set["co.uk"]; ok {
		t.Fatalf("co.uk 是后缀，不能当根域")
	}
	if dirty < 3 {
		t.Fatalf("脏值计数应 >= 3（空/无点/nil），实际 %d", dirty)
	}
	if len(set) != 3 {
		t.Fatalf("期望 3 个根域，实际 %d: %v", len(set), keys(set))
	}
}

func keys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
