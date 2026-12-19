// Command metaweave-eval 以离线方式对 AI 动作执行固定评测集。
//
// 它调用 OpenAI 兼容的模型端点；指定 -server 时可把带成本与延迟的评测结果
// 回传 MetaWeave 的评测留存接口（POST /api/v1/ai/eval-runs），其余情况下不写业务数据。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	gateway "github.com/huzibaile/metaweave/internal/adapter/ai/gateway"
	aieval "github.com/huzibaile/metaweave/internal/app/ai/eval"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

func main() {
	failed, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "metaweave-eval:", err)
		os.Exit(2)
	}
	if failed {
		fmt.Fprintln(os.Stderr, "评测未通过")
		os.Exit(1)
	}
}

func run(args []string) (bool, error) {
	flags := flag.NewFlagSet("metaweave-eval", flag.ContinueOnError)
	suitePath := flags.String("suite", "", "评测集 JSON 文件路径")
	baseURL := flags.String("base-url", "", "OpenAI 兼容接口基址，例如 https://host/v1")
	model := flags.String("model", "", "模型名")
	capability := flags.String("capability", "", "覆盖评测集声明的逻辑能力")
	dataClass := flags.String("data-class", "", "覆盖数据等级：public/internal/sensitive")
	timeout := flags.Duration("timeout", 30*time.Second, "单次模型调用超时")
	reportPath := flags.String("report", "", "可选：将 JSON 报告写入该文件")
	version := flags.String("version", "", "评测版本标签（默认取模型名），用于留存后的版本对比")
	serverURL := flags.String("server", os.Getenv("METAWEAVE_EVAL_SERVER"), "可选：MetaWeave 服务地址，例如 http://127.0.0.1:8080")
	token := flags.String("token", os.Getenv("METAWEAVE_EVAL_TOKEN"), "可选：回传播放评测结果时使用的 Bearer 令牌")
	inputPrice := flags.Float64("input-price", 0, "可选：输入价格（美元/百万 token），用于估算成本")
	outputPrice := flags.Float64("output-price", 0, "可选：输出价格（美元/百万 token），用于估算成本")
	if err := flags.Parse(args); err != nil {
		return false, err
	}
	if *suitePath == "" || *baseURL == "" || *model == "" {
		return false, errors.New("-suite、-base-url 与 -model 均为必填")
	}
	if *inputPrice < 0 || *outputPrice < 0 {
		return false, errors.New("-input-price 与 -output-price 不能为负数")
	}

	payload, err := os.ReadFile(*suitePath)
	if err != nil {
		return false, fmt.Errorf("读取评测集: %w", err)
	}
	var suite aieval.Suite
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&suite); err != nil {
		return false, fmt.Errorf("解析评测集: %w", err)
	}
	if *capability != "" {
		suite.Capability = *capability
	}
	if *dataClass != "" {
		suite.DataClass = *dataClass
	}

	gw := gateway.New([]gateway.ProviderSpec{{
		Name:               "eval",
		BaseURL:            *baseURL,
		APIKey:             os.Getenv("METAWEAVE_EVAL_API_KEY"),
		Models:             map[string]string{suite.Capability: *model},
		AllowedDataClasses: []domainai.DataClassification{domainai.DataClassPublic, domainai.DataClassInternal, domainai.DataClassSensitive},
	}}, gateway.WithDefaultTimeout(*timeout))

	report, err := aieval.Run(context.Background(), gw, suite)
	if err != nil {
		return false, err
	}
	// 价格单位是美元/百万 token，乘 token 数后恰好得到微美元。
	report.CostMicroUSD = int64(math.Round(float64(report.InputTokens)*(*inputPrice) + float64(report.OutputTokens)*(*outputPrice)))
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return false, err
	}
	if *reportPath != "" {
		if err := os.WriteFile(*reportPath, append(encoded, '\n'), 0o644); err != nil {
			return false, fmt.Errorf("写入报告: %w", err)
		}
	}
	if strings.TrimSpace(*serverURL) != "" {
		label := strings.TrimSpace(*version)
		if label == "" {
			label = *model
		}
		if err := persistEvalRun(context.Background(), *serverURL, *token, evalRunPayload{
			Suite: report.Suite, Capability: suite.Capability, Version: label, Provider: "eval", Model: *model,
			StartedAt: report.StartedAt, Total: report.Total, Passed: report.Passed, Failed: report.Failed,
			AvgLatencyMs: report.AvgLatencyMS, InputTokens: int64(report.InputTokens), OutputTokens: int64(report.OutputTokens),
			CostMicroUSD: report.CostMicroUSD, Report: json.RawMessage(encoded),
		}); err != nil {
			return false, err
		}
	}
	fmt.Println(string(encoded))
	if report.Failed > 0 {
		fmt.Fprintf(os.Stderr, "评测未通过：%d/%d 失败\n", report.Failed, report.Total)
		return true, nil
	}
	return false, nil
}

// evalRunPayload 是评测留存接口的请求体（字段与 v1 API 对齐）。
type evalRunPayload struct {
	Suite        string          `json:"suite"`
	Capability   string          `json:"capability"`
	Version      string          `json:"version"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	StartedAt    string          `json:"startedAt"`
	Total        int             `json:"total"`
	Passed       int             `json:"passed"`
	Failed       int             `json:"failed"`
	AvgLatencyMs int64           `json:"avgLatencyMs"`
	InputTokens  int64           `json:"inputTokens"`
	OutputTokens int64           `json:"outputTokens"`
	CostMicroUSD int64           `json:"costMicroUsd"`
	Report       json.RawMessage `json:"report"`
}

// persistEvalRun 把评测报告 POST 到 /api/v1/ai/eval-runs；非 2xx 视为失败。
func persistEvalRun(ctx context.Context, serverURL, token string, payload evalRunPayload) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(strings.TrimSpace(serverURL), "/") + "/api/v1/ai/eval-runs"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("构造评测留存请求: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(token) != "" {
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("回传播放评测结果: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("回传播放评测结果失败：HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}
