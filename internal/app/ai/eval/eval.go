// Package eval 提供 AI 动作的离线评测：固定输入、可重复断言与机器可读报告。
// 它只调用模型网关，不写入业务数据，也不替代在线监控。
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

// Case 是一条评测用例。
type Case struct {
	ID          string   `json:"id"`
	Input       string   `json:"input"`
	System      string   `json:"system,omitempty"`
	ExpectJSON  bool     `json:"expectJson,omitempty"`
	Contains    []string `json:"contains,omitempty"`
	NotContains []string `json:"notContains,omitempty"`
	JSONKeys    []string `json:"jsonKeys,omitempty"`
}

// Suite 是一组共享能力与系统提示的用例。
type Suite struct {
	Name       string `json:"name"`
	Capability string `json:"capability"`
	DataClass  string `json:"dataClass,omitempty"`
	System     string `json:"system,omitempty"`
	Cases      []Case `json:"cases"`
}

// Result 是单条用例的结果。
type Result struct {
	ID           string `json:"id"`
	Passed       bool   `json:"passed"`
	Reason       string `json:"reason,omitempty"`
	Output       string `json:"output,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	DurationMS   int64  `json:"durationMs"`
	InputTokens  int    `json:"inputTokens"`
	OutputTokens int    `json:"outputTokens"`
}

// Report 是一次评测的汇总。
type Report struct {
	Suite        string   `json:"suite"`
	StartedAt    string   `json:"startedAt"`
	Total        int      `json:"total"`
	Passed       int      `json:"passed"`
	Failed       int      `json:"failed"`
	AvgLatencyMS int64    `json:"avgLatencyMs"`
	InputTokens  int      `json:"inputTokens"`
	OutputTokens int      `json:"outputTokens"`
	CostMicroUSD int64    `json:"costMicroUsd"`
	Results      []Result `json:"results"`
}

// Run 逐条执行用例并汇总结果；单条失败不会中断其余用例。
func Run(ctx context.Context, completer domainai.Completer, suite Suite) (Report, error) {
	if strings.TrimSpace(suite.Name) == "" {
		return Report{}, fmt.Errorf("eval: suite name must not be empty")
	}
	if strings.TrimSpace(suite.Capability) == "" {
		return Report{}, fmt.Errorf("eval: suite capability must not be empty")
	}
	if len(suite.Cases) == 0 {
		return Report{}, fmt.Errorf("eval: suite must contain at least one case")
	}
	if completer == nil {
		return Report{}, fmt.Errorf("eval: completer must not be nil")
	}
	seen := make(map[string]bool, len(suite.Cases))
	for _, testCase := range suite.Cases {
		if strings.TrimSpace(testCase.ID) == "" {
			return Report{}, fmt.Errorf("eval: case id must not be empty")
		}
		if seen[testCase.ID] {
			return Report{}, fmt.Errorf("eval: duplicate case id %q", testCase.ID)
		}
		seen[testCase.ID] = true
		if strings.TrimSpace(testCase.Input) == "" {
			return Report{}, fmt.Errorf("eval: case %q input must not be empty", testCase.ID)
		}
	}

	report := Report{
		Suite:     suite.Name,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		Total:     len(suite.Cases),
		Results:   make([]Result, 0, len(suite.Cases)),
	}
	for _, testCase := range suite.Cases {
		result := runCase(ctx, completer, suite, testCase)
		if result.Passed {
			report.Passed++
		} else {
			report.Failed++
		}
		report.Results = append(report.Results, result)
		report.InputTokens += result.InputTokens
		report.OutputTokens += result.OutputTokens
		report.AvgLatencyMS += result.DurationMS
	}
	if report.Total > 0 {
		report.AvgLatencyMS /= int64(report.Total)
	}
	return report, nil
}

func runCase(ctx context.Context, completer domainai.Completer, suite Suite, testCase Case) Result {
	system := testCase.System
	if strings.TrimSpace(system) == "" {
		system = suite.System
	}
	request := domainai.CompletionRequest{
		Capability: suite.Capability,
		DataClass:  dataClass(suite.DataClass),
		System:     system,
		Messages:   []domainai.Message{{Role: "user", Content: testCase.Input}},
		MaxTokens:  1024,
		ExpectJSON: testCase.ExpectJSON || len(testCase.JSONKeys) > 0,
	}
	started := time.Now()
	response, err := completer.Complete(ctx, request)
	result := Result{ID: testCase.ID, DurationMS: time.Since(started).Milliseconds()}
	if err != nil {
		result.Reason = "model call failed: " + err.Error()
		return result
	}
	result.Output = response.Text
	result.Provider = response.Provider
	result.Model = response.Model
	result.InputTokens = response.InputTokens
	result.OutputTokens = response.OutputTokens
	if reason := checkResponse(testCase, response); reason != "" {
		result.Reason = reason
		return result
	}
	result.Passed = true
	return result
}

func checkResponse(testCase Case, response domainai.CompletionResponse) string {
	text := response.Text
	lower := strings.ToLower(text)
	for _, want := range testCase.Contains {
		if !strings.Contains(lower, strings.ToLower(want)) {
			return fmt.Sprintf("output does not contain %q", want)
		}
	}
	for _, forbidden := range testCase.NotContains {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			return fmt.Sprintf("output contains forbidden text %q", forbidden)
		}
	}
	if len(testCase.JSONKeys) > 0 {
		if response.JSON == nil {
			return "expected JSON object output"
		}
		if _, ok := response.JSON["_eval_parse_error"]; ok {
			return "provider returned invalid JSON"
		}
		for _, key := range testCase.JSONKeys {
			if _, ok := response.JSON[key]; !ok {
				return fmt.Sprintf("JSON output missing key %q", key)
			}
		}
		encoded, err := json.Marshal(response.JSON)
		if err != nil {
			return "cannot encode JSON output"
		}
		text = string(encoded)
	}
	if testCase.ExpectJSON && strings.TrimSpace(text) == "" {
		return "expected non-empty output"
	}
	return ""
}

func dataClass(value string) domainai.DataClassification {
	if value == "" {
		return domainai.DataClassInternal
	}
	return domainai.DataClassification(value)
}
