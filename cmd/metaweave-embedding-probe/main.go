// Command metaweave-embedding-probe 读取 METAWEAVE_AI_EMBEDDING_* 环境变量，
// 对配置好的提供方/分级路由执行一次真实向量化探针，并把脱敏后的 JSON 状态输出到
// stdout。它不依赖数据库或其他应用状态，适合部署后健康检查与排障。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/adapter/ai/embedding"
)

const (
	defaultProbeText    = "metaweave embedding probe"
	defaultProbeTimeout = 30 * time.Second
)

type probeResult struct {
	Status    string  `json:"status"`
	Routed    bool    `json:"routed"`
	DataClass string  `json:"dataClass,omitempty"`
	Model     string  `json:"model,omitempty"`
	Dimension int     `json:"dimension,omitempty"`
	Inputs    int     `json:"inputs"`
	Vectors   int     `json:"vectors"`
	LatencyMs float64 `json:"latencyMs"`
	Note      string  `json:"note,omitempty"`
	Error     string  `json:"error,omitempty"`
}

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr))
}

// run 返回进程退出码：0 成功；1 配置/探针失败；2 命令行用法错误。
func run(args []string, lookup func(string) (string, bool), stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("metaweave-embedding-probe", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: metaweave-embedding-probe [-data-class public|internal|sensitive] [-text string] [-timeout duration]")
		fs.PrintDefaults()
	}
	dataClassFlag := fs.String("data-class", "", "data class to probe (default: METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS / METAWEAVE_DATA_CLASSIFICATION / internal)")
	text := fs.String("text", defaultProbeText, "text to embed; avoid putting real sensitive content in shell history")
	timeout := fs.Duration("timeout", defaultProbeTimeout, "overall probe timeout")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *timeout <= 0 {
		writeProbeResult(stdout, probeResult{Status: "error", Error: "timeout must be positive"})
		return 2
	}
	class := resolveProbeClass(*dataClassFlag, lookup)

	embedder, err := embedding.NewFromEnv(lookup)
	if err != nil {
		writeProbeResult(stdout, probeResult{Status: "error", DataClass: class, Error: "embedding configuration error: " + err.Error()})
		return 1
	}
	if embedder == nil {
		writeProbeResult(stdout, probeResult{
			Status: "error", DataClass: class,
			Error: "no embedding provider configured: set METAWEAVE_AI_EMBEDDING_ROUTES (multi-provider routing) or METAWEAVE_AI_EMBEDDING_PROVIDER/BASE_URL/MODEL/DIM (legacy single provider)",
		})
		return 1
	}

	result := probeResult{DataClass: class, Inputs: 1}
	if reporter, ok := embedder.(interface{ Model() string }); ok {
		result.Model = reporter.Model()
	}
	if reporter, ok := embedder.(interface{ Dimension() int }); ok {
		result.Dimension = reporter.Dimension()
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	started := time.Now()
	var vectors [][]float32
	if classified, ok := embedder.(embedding.ClassifiedEmbedder); ok {
		result.Routed = true
		vectors, err = classified.EmbedClass(ctx, []string{*text}, class)
	} else {
		// 旧单提供方没有分级语义，仍可探测连通性，但必须在结果中明确标注。
		result.Note = "legacy single-provider mode ignores dataClass"
		vectors, err = embedder.Embed(ctx, []string{*text})
	}
	result.LatencyMs = float64(time.Since(started).Microseconds()) / 1000.0
	if err != nil {
		result.Status = "error"
		result.Error = publicProbeError(err)
		writeProbeResult(stdout, result)
		return 1
	}
	result.Vectors = len(vectors)
	if len(vectors) != 1 {
		result.Status = "error"
		result.Error = fmt.Sprintf("unexpected vector count: got %d, want 1", len(vectors))
		result.Vectors = 0
		writeProbeResult(stdout, result)
		return 1
	}
	dim := len(vectors[0])
	if dim == 0 {
		result.Status = "error"
		result.Error = "embedding provider returned an empty vector"
		result.Vectors = 0
		writeProbeResult(stdout, result)
		return 1
	}
	if result.Dimension == 0 {
		result.Dimension = dim
	}
	if result.Dimension != dim {
		result.Status = "error"
		result.Error = fmt.Sprintf("embedding dimension %d does not match configured %d", dim, result.Dimension)
		writeProbeResult(stdout, result)
		return 1
	}
	result.Status = "ok"
	writeProbeResult(stdout, result)
	return 0
}

func resolveProbeClass(flagValue string, lookup func(string) (string, bool)) string {
	if class := strings.ToLower(strings.TrimSpace(flagValue)); class != "" {
		return class
	}
	for _, key := range []string{"METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS", "METAWEAVE_DATA_CLASSIFICATION"} {
		if value, _ := lookup(key); strings.TrimSpace(value) != "" {
			return strings.ToLower(strings.TrimSpace(value))
		}
	}
	return embedding.DataClassInternal
}

func writeProbeResult(w io.Writer, result probeResult) {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(result)
}

// publicProbeError 只输出可公开的失败分类/状态，不输出提供方响应正文、请求正文、
// HTTP 头或 API key；路由模式使用已经脱敏的 RouterError。
func publicProbeError(err error) string {
	if err == nil {
		return ""
	}
	var routerErr *embedding.RouterError
	if errors.As(err, &routerErr) {
		return routerErr.Error()
	}
	var httpErr *embedding.HTTPError
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("embedding provider returned HTTP status %d", httpErr.StatusCode)
	}
	if errors.Is(err, embedding.ErrInvalidDataClass) {
		return err.Error()
	}
	for _, sentinel := range []error{
		embedding.ErrDimensionMismatch,
		embedding.ErrVectorCountMismatch,
		embedding.ErrResponseDecode,
		embedding.ErrVectorIndexOutOfRange,
		embedding.ErrVectorMissing,
		embedding.ErrNoEligibleProvider,
		embedding.ErrInputTooLarge,
	} {
		if errors.Is(err, sentinel) {
			return sentinel.Error()
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "embedding probe deadline exceeded"
	}
	if errors.Is(err, context.Canceled) {
		return "embedding probe canceled"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return "embedding provider request timed out"
		}
		return "embedding provider request failed"
	}
	return "embedding probe failed"
}
