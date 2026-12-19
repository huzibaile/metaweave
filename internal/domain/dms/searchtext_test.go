package dms_test

import (
	"reflect"
	"strings"
	"testing"

	domain "github.com/huzibaile/metaweave/internal/domain/dms"
)

func TestTokenizeSearchText(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"empty", "", nil},
		{"punctuation", "  ！？。，、-— ", nil},
		{"latin words lowercase", "Hello, WORLD! Report 2026", []string{"hello", "world", "report", "2026"}},
		{"dedupe preserving order", "报告 Report 报告 REPORT", []string{"报告", "report"}},
		{"han bigrams and isolated char", "项目验收", []string{"项目", "目验", "验收"}},
		{"single han char", "项 目", []string{"项", "目"}},
		{"mixed latin and han", "v2需求说明API文档", []string{"v2", "需求", "求说", "说明", "api", "文档"}},
		{"long han run", "一二三四", []string{"一二", "二三", "三四"}},
		{"whitespace collapsed by tokenizer", "甲\n乙\t丙", []string{"甲", "乙", "丙"}},
		{"underscore is separator", "a_b", []string{"a", "b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := domain.TokenizeSearchText(tc.text)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("TokenizeSearchText(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestBuildSearchQuery(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		ok       bool
		tsQuery  string
		norm     string
		contains string
	}{
		{"latin prefix", "Report", true, "'report':*", "report", "report"},
		{"han phrase", "项目验收", true, "'项目' & '目验' & '验收'", "项目验收", "验收"},
		{"single han char uses substring fallback", "项", true, "", "项", ""},
		{"mixed punctuation", "  API、文档  ", true, "'api':* & '文档'", "api、文档", "api"},
		{"blank", "   ", false, "", "", ""},
		{"punctuation only", "！？ ,.", false, "", "", ""},
		{"dedupe tokens", "项目 项目", true, "'项目'", "项目 项目", "项目"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, ok := domain.BuildSearchQuery(tc.raw)
			if ok != tc.ok {
				t.Fatalf("BuildSearchQuery(%q) ok=%v, want %v", tc.raw, ok, tc.ok)
			}
			if !ok {
				return
			}
			if q.TSQuery != tc.tsQuery || q.Normalized != tc.norm {
				t.Fatalf("BuildSearchQuery(%q) = (%q, %q), want (%q, %q)", tc.raw, q.TSQuery, q.Normalized, tc.tsQuery, tc.norm)
			}
			if tc.contains != "" && !strings.Contains(q.TSQuery, tc.contains) {
				t.Fatalf("tsquery %q missing %q", q.TSQuery, tc.contains)
			}
		})
	}
}
