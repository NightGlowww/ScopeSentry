package wildcard

import (
	"context"
	"errors"
	"testing"
)

func fixedLookup(ips []string, err error) LookupFunc {
	return func(ctx context.Context, host string) ([]string, error) { return ips, err }
}

// 任意随机标签都能解析 → 泛解析，落点要全部收进来。
func TestDetectWildcard(t *testing.T) {
	got := Detect(context.Background(), "swapcard.com", fixedLookup([]string{"146.75.114.11", "146.75.114.11"}, nil))
	if !got.Wildcard || len(got.IPs) != 1 || got.IPs[0] != "146.75.114.11" {
		t.Fatalf("want wildcard with one deduped ip, got %+v", got)
	}
	if got.Probes != Probes {
		t.Fatalf("probes = %d, want %d", got.Probes, Probes)
	}
}

// 解析失败 = 没有泛解析（NXDOMAIN 走这条路）。
func TestDetectNoWildcard(t *testing.T) {
	got := Detect(context.Background(), "example.com", fixedLookup(nil, errors.New("no such host")))
	if got.Wildcard || len(got.IPs) != 0 {
		t.Fatalf("want clean result, got %+v", got)
	}
}

// 空结果也算没有泛解析，不能反过来说「解析到 0 个地址所以是泛解析」。
func TestDetectEmptyAnswerIsNotWildcard(t *testing.T) {
	if got := Detect(context.Background(), "example.com", fixedLookup(nil, nil)); got.Wildcard {
		t.Fatalf("empty answer must not be wildcard: %+v", got)
	}
}

// 子域地址完全落在泛解析落点里才算被覆盖（真实子域指向自己的源站不能被误伤）。
func TestCovers(t *testing.T) {
	wild := []string{"1.1.1.1", "2.2.2.2"}
	if !Covers(wild, []string{"1.1.1.1"}) {
		t.Fatal("subset must be covered")
	}
	if Covers(wild, []string{"1.1.1.1", "9.9.9.9"}) {
		t.Fatal("extra address means real subdomain")
	}
	if Covers(nil, []string{"1.1.1.1"}) || Covers(wild, nil) {
		t.Fatal("empty inputs must not be covered")
	}
}
