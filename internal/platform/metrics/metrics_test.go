package metrics

import (
	"bytes"
	"strings"
	"testing"
)

func TestRegistryExposesCountersGaugesAndHistograms(t *testing.T) {
	reg := NewRegistry()
	reg.Inc("metaweave_http_requests_total", "HTTP 请求总数", map[string]string{"method": "GET", "status": "200"})
	reg.Inc("metaweave_http_requests_total", "HTTP 请求总数", map[string]string{"method": "GET", "status": "200"})
	reg.Set("metaweave_queue_depth", "队列深度", 3, nil)
	reg.Observe("metaweave_request_duration_seconds", "耗时", 0.03, nil)
	reg.Observe("metaweave_request_duration_seconds", "耗时", 2, nil)
	calls := 0
	reg.GaugeFunc("metaweave_pool_conns", "连接数", map[string]string{"state": "idle"}, func() float64 {
		calls++
		return 4
	})

	var first bytes.Buffer
	if err := reg.Write(&first); err != nil {
		t.Fatalf("write metrics: %v", err)
	}
	out := first.String()
	for _, want := range []string{
		"# TYPE metaweave_http_requests_total counter",
		`metaweave_http_requests_total{method="GET",status="200"} 2`,
		"# TYPE metaweave_queue_depth gauge",
		"metaweave_queue_depth 3",
		"# TYPE metaweave_request_duration_seconds histogram",
		`metaweave_request_duration_seconds_bucket{le="0.05"} 1`,
		`metaweave_request_duration_seconds_bucket{le="5"} 2`,
		`metaweave_request_duration_seconds_bucket{le="+Inf"} 2`,
		"metaweave_request_duration_seconds_count 2",
		"metaweave_request_duration_seconds_sum 2.03",
		`metaweave_pool_conns{state="idle"} 4`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, out)
		}
	}

	// 抓取时求值的 gauge 每次抓取都会重新调用。
	var second bytes.Buffer
	if err := reg.Write(&second); err != nil {
		t.Fatalf("write metrics again: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected gauge func called once per scrape, got %d", calls)
	}
}

func TestRegistryEscapesLabelValues(t *testing.T) {
	reg := NewRegistry()
	reg.Set("test_metric", "help", 1, map[string]string{"path": `a"b\c` + "\n"})
	var buf bytes.Buffer
	if err := reg.Write(&buf); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !strings.Contains(buf.String(), `path="a\"b\\c\n"`) {
		t.Fatalf("label not escaped: %s", buf.String())
	}
}
