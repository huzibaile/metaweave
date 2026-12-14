// Command metaweave-eval 以离线方式对 AI 动作执行固定评测集。
//
// 它只调用 OpenAI 兼容的模型端点，不连接 MetaWeave 数据库，也不写入业务数据。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	if err := flags.Parse(args); err != nil {
		return false, err
	}
	if *suitePath == "" || *baseURL == "" || *model == "" {
		return false, errors.New("-suite、-base-url 与 -model 均为必填")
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
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return false, err
	}
	if *reportPath != "" {
		if err := os.WriteFile(*reportPath, append(encoded, '\n'), 0o644); err != nil {
			return false, fmt.Errorf("写入报告: %w", err)
		}
	}
	fmt.Println(string(encoded))
	if report.Failed > 0 {
		fmt.Fprintf(os.Stderr, "评测未通过：%d/%d 失败\n", report.Failed, report.Total)
		return true, nil
	}
	return false, nil
}
