package dms

import (
	"strings"
	"unicode"
)

// TokenizeSearchText 把正文切成写入倒排索引的词元：
//   - 连续的拉丁/其它非汉字字母与数字转小写后整体作为一个词元，检索时支持前缀匹配；
//   - 连续汉字按相邻二元组切分，孤立的单个汉字保留为单字词元；
//   - 其余字符（标点、空白、符号）一律视为分隔符。
//
// 词元去重并保持首次出现的顺序。该函数是纯函数，应用层、仓储测试与前端说明共用同一套规则。
func TokenizeSearchText(text string) []string {
	tokens := make([]string, 0)
	seen := make(map[string]struct{})
	add := func(tok string) {
		if tok == "" {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}
	han := make([]rune, 0, 8)
	word := make([]rune, 0, 16)
	flushHan := func() {
		if len(han) == 0 {
			return
		}
		if len(han) == 1 {
			add(string(han))
		} else {
			for i := 0; i+1 < len(han); i++ {
				add(string(han[i : i+2]))
			}
		}
		han = han[:0]
	}
	flushWord := func() {
		if len(word) == 0 {
			return
		}
		add(strings.ToLower(string(word)))
		word = word[:0]
	}
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			han = append(han, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushHan()
			word = append(word, r)
		default:
			flushHan()
			flushWord()
		}
	}
	flushHan()
	flushWord()
	return tokens
}

// BuildSearchQuery 把用户输入转换为仓储查询。
// 第二个返回值为 false 表示输入里没有任何可检索字符（纯空白或标点）。
//
// 单个汉字无法命中二元组索引，因此不生成 TSQuery，由仓储执行子串匹配；
// 其它情况生成 AND 连接的 tsquery：拉丁词元加 :* 前缀匹配，汉字二元组精确匹配。
func BuildSearchQuery(raw string) (SearchQuery, bool) {
	trimmed := strings.TrimSpace(raw)
	q := SearchQuery{Raw: trimmed, Normalized: strings.ToLower(trimmed)}
	tokens := TokenizeSearchText(trimmed)
	if len(tokens) == 0 {
		return q, false
	}
	onlySingleHan := true
	for _, tok := range tokens {
		rs := []rune(tok)
		if len(rs) != 1 || !unicode.Is(unicode.Han, rs[0]) {
			onlySingleHan = false
			break
		}
	}
	if onlySingleHan {
		return q, true
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if isHanToken(tok) {
			parts = append(parts, "'"+tok+"'")
		} else {
			// 词元只包含字母与数字，不含引号；这里仍做转义以防规则调整。
			escaped := strings.ReplaceAll(tok, "'", "''")
			parts = append(parts, "'"+escaped+"':*")
		}
	}
	q.TSQuery = strings.Join(parts, " & ")
	return q, true
}

func isHanToken(token string) bool {
	if token == "" {
		return false
	}
	for _, r := range token {
		if !unicode.Is(unicode.Han, r) {
			return false
		}
	}
	return true
}
