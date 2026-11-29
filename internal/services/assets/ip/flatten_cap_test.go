package ip

import (
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
)

// 不变量：IPRowSpan 必须等于这一页实际吐出的行数，否则前端 rowspan 合并会错位。
func TestFlattenIPAssetsRowSpanMatchesEmittedRows(t *testing.T) {
	asset := models.IPAsset{
		IP: "203.0.113.9",
		Ports: []models.IPPorts{
			{Port: "80", Server: []models.PortServer{{Domain: "a.example"}, {Domain: "b.example"}}},
			{Port: "443", Server: []models.PortServer{{Domain: "c.example"}}},
		},
	}
	rows := flattenIPAssets([]models.IPAsset{asset})
	if len(rows) != 3 {
		t.Fatalf("期望 3 行，实际 %d", len(rows))
	}
	if rows[0].IPRowSpan != 3 {
		t.Fatalf("首行 IPRowSpan 应为 3，实际 %d", rows[0].IPRowSpan)
	}
	for i, r := range rows[1:] {
		if r.IPRowSpan != 0 {
			t.Fatalf("第 %d 行 IPRowSpan 应为 0，实际 %d", i+1, r.IPRowSpan)
		}
	}
	if rows[0].PortsTruncated {
		t.Fatalf("3 行不应触发截断")
	}
}

// 端口特别多的 IP 必须被截到 maxRowsPerIP 以内，并且如实标注原始行数。
func TestFlattenIPAssetsCapsHugeIP(t *testing.T) {
	ports := make([]models.IPPorts, 0, 400)
	for i := 0; i < 400; i++ {
		ports = append(ports, models.IPPorts{
			Port:   "1000",
			Server: []models.PortServer{{Domain: "x.example"}, {Domain: "y.example"}},
		})
	}
	asset := models.IPAsset{IP: "198.51.100.7", Ports: ports}
	rows := flattenIPAssets([]models.IPAsset{asset})
	if len(rows) > maxRowsPerIP {
		t.Fatalf("行数 %d 超过上限 %d", len(rows), maxRowsPerIP)
	}
	if rows[0].IPRowSpan != len(rows) {
		t.Fatalf("IPRowSpan=%d 与实际行数 %d 不一致", rows[0].IPRowSpan, len(rows))
	}
	if !rows[0].PortsTruncated {
		t.Fatalf("大量端口应标注 portsTruncated")
	}
	if rows[0].PortsTotal != 800 {
		t.Fatalf("PortsTotal 应为 800（400 端口 × 2 服务），实际 %d", rows[0].PortsTotal)
	}
	// 端口组不能被切开：每个 portRowSpan 要么 2 要么 0
	for i, r := range rows {
		if r.PortRowSpan != 0 && r.PortRowSpan != 2 {
			t.Fatalf("第 %d 行 portRowSpan=%d，端口组被切开了", i, r.PortRowSpan)
		}
	}
}