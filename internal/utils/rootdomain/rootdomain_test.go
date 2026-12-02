package rootdomain

import "testing"

// 归并错了，「还要扫多久」会差一个数量级 —— 这是那个回答的全部地基。
func TestNormalize(t *testing.T) {
	raw := []interface{}{
		"qaa.priceline.com", // 三段主机名，应归到 priceline.com
		"qab.priceline.com",
		"priceline.com",
		"a.b.example.co.uk",    // 多段后缀：取两段会得到 co.uk 这个假根域
		".dirty.example.com",   // 前导点脏值，归一后仍是 example.com
		"00.azurewebsites.net", // 私有后缀：7630 个托管子域不能各算一个房源
		"007.azurewebsites.net",
		"",         // 脏值
		"no-dot",   // 脏值
		nil,        // 脏值
		"10.0.0.1", // IP 不该冒充房源
	}
	set, dirty := Normalize(raw)
	for _, want := range []string{"priceline.com", "example.co.uk", "example.com", "azurewebsites.net"} {
		if _, ok := set[want]; !ok {
			t.Fatalf("缺少 %q，实际 %v", want, keys(set))
		}
	}
	for _, bad := range []string{"qaa.priceline.com", "co.uk", "00.azurewebsites.net", "10.0.0.1"} {
		if _, ok := set[bad]; ok {
			t.Fatalf("%q 不该作为独立根域（房源会虚高）", bad)
		}
	}
	if dirty < 3 {
		t.Fatalf("脏值计数应 >= 3（空/无点/nil/IP），实际 %d", dirty)
	}
	if len(set) != 4 {
		t.Fatalf("期望 4 个根域，实际 %d: %v", len(set), keys(set))
	}
}

func TestRootRejectsJunk(t *testing.T) {
	for _, in := range []string{"", "  ", "localhost", "10.0.0.1", "2606:4700::1111"} {
		if r, ok := Root(in); ok {
			t.Fatalf("%q 不该被当成根域，得到 %q", in, r)
		}
	}
	if r, ok := Root("Example.COM."); !ok || r != "example.com" {
		t.Fatalf("大小写与尾点应归一，得到 %q ok=%v", r, ok)
	}
}

func keys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
