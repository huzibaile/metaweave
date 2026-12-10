// Package metrics 提供无第三方依赖的轻量指标登记与
// Prometheus 文本暴露。
//
// 设计目标是让核心服务在最小依赖下可被观测：工厂现场或
// 离线网络可以直接用标准 Prometheus 抓取 /metrics，而不必
// 引入客户端库。指标基数由调用方控制，避免无界标签。
package metrics

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// DefaultBuckets 是 HTTP 延迟直方图的默认分桶（秒）。
var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Registry 是并发安全的指标集合。
type Registry struct {
	mu     sync.Mutex
	series map[string]*series
}

type series struct {
	name   string
	help   string
	kind   string // counter | gauge | histogram
	labels map[string]string
	value  float64
	count  uint64
	bucket []float64
	counts []uint64
	fn     func() float64
}

// NewRegistry 创建空登记表。
func NewRegistry() *Registry {
	return &Registry{series: make(map[string]*series)}
}

func seriesKey(name string, labels map[string]string) string {
	if len(labels) == 0 {
		return name
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(name)
	for _, k := range keys {
		b.WriteString("\x00")
		b.WriteString(k)
		b.WriteString("\x00")
		b.WriteString(labels[k])
	}
	return b.String()
}

func cloneLabels(labels map[string]string) map[string]string {
	if len(labels) == 0 {
		return nil
	}
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		out[k] = v
	}
	return out
}

func (r *Registry) get(name, help, kind string, labels map[string]string) *series {
	key := seriesKey(name, labels)
	if s, ok := r.series[key]; ok {
		return s
	}
	s := &series{name: name, help: help, kind: kind, labels: cloneLabels(labels)}
	if kind == "histogram" {
		s.bucket = append([]float64(nil), DefaultBuckets...)
		s.counts = make([]uint64, len(s.bucket))
	}
	r.series[key] = s
	return s
}

// Inc 将计数器加一。
func (r *Registry) Inc(name, help string, labels map[string]string) {
	r.Add(name, help, 1, labels)
}

// Add 将计数器增加 v。
func (r *Registry) Add(name, help string, v float64, labels map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.get(name, help, "counter", labels).value += v
}

// Set 设置 gauge 的当前值。
func (r *Registry) Set(name, help string, v float64, labels map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.get(name, help, "gauge", labels).value = v
}

// Observe 记录一次直方图观测（秒）。
func (r *Registry) Observe(name, help string, v float64, labels map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.get(name, help, "histogram", labels)
	s.count++
	s.value += v
	for i, bound := range s.bucket {
		if v <= bound {
			s.counts[i]++
		}
	}
}

// GaugeFunc 注册在抓取时求值的 gauge。
func (r *Registry) GaugeFunc(name, help string, labels map[string]string, fn func() float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.get(name, help, "gauge", labels)
	s.fn = fn
}

// WriteTo 以 Prometheus 文本格式（version 0.0.4）写出。
func (r *Registry) Write(w io.Writer) error {
	r.mu.Lock()
	list := make([]*series, 0, len(r.series))
	for _, s := range r.series {
		list = append(list, s)
	}
	// 复制快照，避免持锁调用 GaugeFunc。
	snapshot := make([]series, 0, len(list))
	for _, s := range list {
		cp := *s
		cp.labels = cloneLabels(s.labels)
		cp.counts = append([]uint64(nil), s.counts...)
		cp.bucket = append([]float64(nil), s.bucket...)
		snapshot = append(snapshot, cp)
	}
	r.mu.Unlock()

	sort.Slice(snapshot, func(i, j int) bool {
		return seriesKey(snapshot[i].name, snapshot[i].labels) < seriesKey(snapshot[j].name, snapshot[j].labels)
	})
	seen := make(map[string]bool)
	for i := range snapshot {
		s := &snapshot[i]
		if s.fn != nil {
			s.value = s.fn()
			s.fn = nil
		}
		if !seen[s.name] {
			if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", s.name, escapeHelp(s.help), s.name, s.kind); err != nil {
				return err
			}
			seen[s.name] = true
		}
		switch s.kind {
		case "histogram":
			if _, err := fmt.Fprintf(w, "%s_sum%s %s\n%s_count%s %d\n", s.name, formatLabels(s.labels), formatFloat(s.value), s.name, formatLabels(s.labels), s.count); err != nil {
				return err
			}
			for j, bound := range s.bucket {
				labels := mergeLabel(s.labels, "le", formatFloat(bound))
				if _, err := fmt.Fprintf(w, "%s_bucket%s %d\n", s.name, labels, s.counts[j]); err != nil {
					return err
				}
			}
			labels := mergeLabel(s.labels, "le", "+Inf")
			if _, err := fmt.Fprintf(w, "%s_bucket%s %d\n", s.name, labels, s.count); err != nil {
				return err
			}
		default:
			if _, err := fmt.Fprintf(w, "%s%s %s\n", s.name, formatLabels(s.labels), formatFloat(s.value)); err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeLabel(labels map[string]string, k, v string) string {
	out := make(map[string]string, len(labels)+1)
	for key, value := range labels {
		out[key] = value
	}
	out[k] = v
	return formatLabels(out)
}

func formatLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("{")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(k)
		b.WriteString(`="`)
		b.WriteString(escapeLabel(labels[k]))
		b.WriteString(`"`)
	}
	b.WriteString("}")
	return b.String()
}

func escapeLabel(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return strings.ReplaceAll(s, `"`, `\"`)
}

func escapeHelp(s string) string {
	return strings.ReplaceAll(s, "\n", `\n`)
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}
