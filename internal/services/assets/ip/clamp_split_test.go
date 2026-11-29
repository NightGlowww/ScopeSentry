package ip

import (
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
)

// 一个 IP 的行被分页切开时：span 必须收敛到本页实际行数，并打上 splitAcrossPages。
func TestClampSplitGroupsClampsCutGroup(t *testing.T) {
	rows := []models.IPAssetFlat{
		{IP: "1.1.1.1", Port: "443", IPRowSpan: 4, PortRowSpan: 2, DataKey: "a"},
		{IP: "1.1.1.1", Port: "443", DataKey: "b"},
		{IP: "1.1.1.1", Port: "80", PortRowSpan: 2, DataKey: "c"},
	}
	out := clampSplitGroups(rows)
	if out[0].IPRowSpan != 3 {
		t.Fatalf("IPRowSpan 应收敛到 3，实际 %d", out[0].IPRowSpan)
	}
	if !out[0].SplitAcrossPages {
		t.Fatalf("应标注 splitAcrossPages")
	}
	if out[0].PortRowSpan != 2 {
		t.Fatalf("443 端口组未被切，span 应保持 2，实际 %d", out[0].PortRowSpan)
	}
	if out[2].PortRowSpan != 1 || !out[2].SplitAcrossPages {
		t.Fatalf("80 端口组被切开，span 应收敛到 1 并标注，实际 %d", out[2].PortRowSpan)
	}
}

// 没有切开时不得改动任何 span（否则正常页会被误标）。
func TestClampSplitGroupsLeavesWholePageAlone(t *testing.T) {
	rows := []models.IPAssetFlat{
		{IP: "2.2.2.2", Port: "80", IPRowSpan: 2, PortRowSpan: 2, DataKey: "x"},
		{IP: "2.2.2.2", Port: "80", DataKey: "y"},
	}
	out := clampSplitGroups(rows)
	if out[0].IPRowSpan != 2 || out[0].SplitAcrossPages {
		t.Fatalf("整组完整时不应改动：span=%d flag=%v", out[0].IPRowSpan, out[0].SplitAcrossPages)
	}
}