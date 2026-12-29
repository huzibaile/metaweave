package eval

import (
	"context"
	"errors"
	"strings"
	"testing"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

type fakeCompleter struct {
	response domainai.CompletionResponse
	err      error
	byInput  map[string]domainai.CompletionResponse
	requests []domainai.CompletionRequest
}

func (f *fakeCompleter) Enabled() bool { return true }

func (f *fakeCompleter) Complete(_ context.Context, request domainai.CompletionRequest) (domainai.CompletionResponse, error) {
	f.requests = append(f.requests, request)
	if f.err != nil {
		return domainai.CompletionResponse{}, f.err
	}
	if f.byInput != nil {
		if response, ok := f.byInput[request.Messages[0].Content]; ok {
			return response, nil
		}
	}
	return f.response, nil
}

func TestRunPassesAndDefaultsDataClass(t *testing.T) {
	completer := &fakeCompleter{response: domainai.CompletionResponse{
		Text: "BILLING issue detected", Provider: "stub", Model: "m1",
	}}
	report, err := Run(context.Background(), completer, Suite{
		Name: "ticket", Capability: "text.classify", System: "classify",
		Cases: []Case{{ID: "c1", Input: "my invoice is wrong", Contains: []string{"billing"}}},
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.Total != 1 || report.Passed != 1 || report.Failed != 0 {
		t.Fatalf("report = %+v", report)
	}
	if len(completer.requests) != 1 {
		t.Fatalf("requests = %d", len(completer.requests))
	}
	request := completer.requests[0]
	if request.Capability != "text.classify" || request.DataClass != domainai.DataClassInternal {
		t.Fatalf("request = %+v", request)
	}
	if request.System != "classify" || request.Messages[0].Content != "my invoice is wrong" {
		t.Fatalf("request = %+v", request)
	}
}

func TestRunReportsFailuresWithoutAborting(t *testing.T) {
	completer := &fakeCompleter{byInput: map[string]domainai.CompletionResponse{
		"missing":   {Text: "nothing useful"},
		"forbidden": {Text: "internal secret"},
		"json":      {Text: `{"category":"billing"}`, JSON: map[string]any{"category": "billing"}},
	}}
	suite := Suite{
		Name: "failures", Capability: "text.classify",
		Cases: []Case{
			{ID: "missing", Input: "missing", Contains: []string{"billing"}},
			{ID: "forbidden", Input: "forbidden", NotContains: []string{"secret"}},
			{ID: "json", Input: "json", ExpectJSON: true, JSONKeys: []string{"priority"}},
			{ID: "error", Input: "error"},
		},
	}
	completer.err = nil
	// 让 error 用例返回调用错误：使用自定义包装的 completer 更直接。
	completer.byInput["error"] = domainai.CompletionResponse{}
	report, err := Run(context.Background(), &erroringCompleter{fake: completer, failInput: "error"}, suite)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.Total != 4 || report.Passed != 0 || report.Failed != 4 {
		t.Fatalf("report = %+v", report)
	}
	reasons := map[string]string{}
	for _, result := range report.Results {
		reasons[result.ID] = result.Reason
	}
	if !strings.Contains(reasons["missing"], "does not contain") {
		t.Fatalf("missing reason = %q", reasons["missing"])
	}
	if !strings.Contains(reasons["forbidden"], "forbidden text") {
		t.Fatalf("forbidden reason = %q", reasons["forbidden"])
	}
	if !strings.Contains(reasons["json"], "missing key") {
		t.Fatalf("json reason = %q", reasons["json"])
	}
	if !strings.Contains(reasons["error"], "model call failed") {
		t.Fatalf("error reason = %q", reasons["error"])
	}
}

type erroringCompleter struct {
	fake      *fakeCompleter
	failInput string
}

func (e *erroringCompleter) Enabled() bool { return true }

func (e *erroringCompleter) Complete(ctx context.Context, request domainai.CompletionRequest) (domainai.CompletionResponse, error) {
	if request.Messages[0].Content == e.failInput {
		e.fake.requests = append(e.fake.requests, request)
		return domainai.CompletionResponse{}, errors.New("provider down")
	}
	return e.fake.Complete(ctx, request)
}

func TestRunRejectsInvalidSuites(t *testing.T) {
	completer := &fakeCompleter{response: domainai.CompletionResponse{Text: "ok"}}
	valid := Suite{Name: "s", Capability: "text.classify", Cases: []Case{{ID: "c1", Input: "x"}}}
	cases := map[string]struct {
		suite     Suite
		completer domainai.Completer
	}{
		"empty name":       {Suite{Capability: "c", Cases: []Case{{ID: "c1", Input: "x"}}}, completer},
		"empty capability": {Suite{Name: "s", Cases: []Case{{ID: "c1", Input: "x"}}}, completer},
		"no cases":         {Suite{Name: "s", Capability: "c"}, completer},
		"duplicate id":     {Suite{Name: "s", Capability: "c", Cases: []Case{{ID: "c1", Input: "x"}, {ID: "c1", Input: "y"}}}, completer},
		"empty input":      {Suite{Name: "s", Capability: "c", Cases: []Case{{ID: "c1", Input: " "}}}, completer},
		"nil completer":    {valid, nil},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Run(context.Background(), testCase.completer, testCase.suite); err == nil {
				t.Fatal("expected invalid suite to be rejected")
			}
		})
	}
}

func TestRunAggregatesTokensAndLatency(t *testing.T) {
	completer := &fakeCompleter{
		byInput: map[string]domainai.CompletionResponse{
			"first":  {Text: "alpha", InputTokens: 7, OutputTokens: 3},
			"second": {Text: "beta", InputTokens: 11, OutputTokens: 5},
		},
	}
	report, err := Run(context.Background(), completer, Suite{
		Name: "metrics", Capability: "text.classify", Cases: []Case{
			{ID: "c1", Input: "first", Contains: []string{"alpha"}},
			{ID: "c2", Input: "second", Contains: []string{"beta"}},
		},
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.InputTokens != 18 || report.OutputTokens != 8 || report.AvgLatencyMS < 0 {
		t.Fatalf("unexpected aggregate metrics: %+v", report)
	}
	if len(report.Results) != 2 || report.Results[0].InputTokens != 7 || report.Results[1].OutputTokens != 5 {
		t.Fatalf("unexpected per-result metrics: %+v", report.Results)
	}
}
