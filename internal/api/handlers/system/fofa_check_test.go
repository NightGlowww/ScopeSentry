package system

import (
	"context"
	"strings"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	fofasvc "github.com/Autumn-27/ScopeSentry/internal/services/fofa"
)

func f64(v float64) *float64 { return &v }

// 这条判定错了，用户会去改一个本来没问题的配置，或者反过来——看着绿色却一条都查不出来。
func TestFofaItemFromStatus(t *testing.T) {
	cases := []struct {
		name   string
		status fofasvc.ProviderStatusResponse
		ctxErr error
		wantOK bool
		wantIn string
	}{
		{
			name:   "未配置",
			status: fofasvc.ProviderStatusResponse{Configured: false},
			wantOK: false,
			wantIn: "未配置 fofa.key",
		},
		{
			name:   "可用且有余量",
			status: fofasvc.ProviderStatusResponse{Configured: true, Available: true, KeySource: "db", Balance: &models.FofaBalance{FofaPoint: f64(1000)}},
			wantOK: true,
			wantIn: "fofaPoint=1000",
		},
		{
			name:   "余额为 0：key 好的、provider 说可用，但查不出东西",
			status: fofasvc.ProviderStatusResponse{Configured: true, Available: true, KeySource: "db", Balance: &models.FofaBalance{FofaPoint: f64(0)}},
			wantOK: false,
			wantIn: "余额为 0",
		},
		{
			name:   "余额查询超时：不判红",
			status: fofasvc.ProviderStatusResponse{Configured: true, Available: false, KeySource: "env"},
			ctxErr: context.DeadlineExceeded,
			wantOK: true,
			wantIn: "超时",
		},
		{
			name:   "provider 明确不可用",
			status: fofasvc.ProviderStatusResponse{Configured: true, Available: false, KeySource: "db", Reason: "key 无效"},
			wantOK: false,
			wantIn: "key 无效",
		},
	}
	for _, c := range cases {
		got := fofaItemFromStatus(c.status, c.ctxErr)
		if got.Name != "fofa_provider" {
			t.Fatalf("%s: item 名字变了 %q（MCP/文档按这个名字读）", c.name, got.Name)
		}
		if got.OK != c.wantOK {
			t.Fatalf("%s: ok=%v want %v（detail=%q）", c.name, got.OK, c.wantOK, got.Detail)
		}
		if c.wantIn != "" && !strings.Contains(got.Detail, c.wantIn) {
			t.Fatalf("%s: detail 里应含 %q，实际 %q", c.name, c.wantIn, got.Detail)
		}
	}
}
