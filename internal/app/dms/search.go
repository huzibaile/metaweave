package dms

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	domain "github.com/huzibaile/metaweave/internal/domain/dms"
)

// 检索默认值与提示片段窗口；可在 ADR-059 中查看取舍。
const (
	defaultSearchLimit  = 20
	maxSearchLimit      = 50
	maxSearchQueryRunes = 200
	snippetBefore       = 36
	snippetAfter        = 84
	reindexResourceKind = "dms_search"
)

// 命中位置取值，与前端展示标签一一对应。
const (
	MatchTitle   = "title"
	MatchContent = "content"
	MatchBoth    = "both"
)

// contentExtraction 是一次正文提取的结果。
type contentExtraction struct {
	text   string
	status domain.IndexStatus
}

// extractVersionContent 从 blob 读取版本内容并提取正文。
// 任何失败都只影响正文索引状态，不会阻断版本写入。
func (s *Service) extractVersionContent(storageKey, filename, contentType string) contentExtraction {
	reader, err := s.blobs.Open(storageKey)
	if err != nil {
		return contentExtraction{status: domain.IndexFailed}
	}
	defer func() { _ = reader.Close() }()
	data, err := io.ReadAll(io.LimitReader(reader, extractMaxBytes+1))
	if err != nil {
		return contentExtraction{status: domain.IndexFailed}
	}
	if len(data) > extractMaxBytes {
		return contentExtraction{status: domain.IndexUnsupported}
	}
	text, status := extractText(filename, contentType, data)
	return contentExtraction{text: text, status: status}
}

// buildIndexRecord 由版本与提取结果构造索引记录；切词在写事务外完成。
func buildIndexRecord(version *domain.Version, extraction contentExtraction) *domain.DocumentIndex {
	status := extraction.status
	if status == "" {
		status = domain.IndexFailed
	}
	record := &domain.DocumentIndex{
		DocumentID: version.DocumentID,
		VersionNo:  version.VersionNo,
		SHA256:     version.SHA256,
		Status:     status,
		IndexedAt:  version.CreatedAt,
	}
	if status != domain.IndexOK {
		return record
	}
	tokens := domain.TokenizeSearchText(extraction.text)
	if len(tokens) == 0 {
		record.Status = domain.IndexEmpty
		return record
	}
	record.ContentText = extraction.text
	record.Tokens = tokens
	return record
}

// SearchDocuments 按关键词检索文档当前版本，返回带摘要片段的命中列表。
// 先做 dms.read 授权判定，未获授权的主体不会触发任何仓储查询。
func (s *Service) SearchDocuments(ctx context.Context, query string, limit int, principalID string) ([]domain.SearchHit, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > maxSearchQueryRunes {
		return nil, fmt.Errorf("%w: 检索词长度必须为 1-%d 个字符", domain.ErrInvalidInput, maxSearchQueryRunes)
	}
	searchQuery, ok := domain.BuildSearchQuery(trimmed)
	if !ok {
		return nil, fmt.Errorf("%w: 检索词不包含可检索的字符", domain.ErrInvalidInput)
	}
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	searchQuery.Limit = limit

	hits, err := s.repo.SearchDocuments(ctx, searchQuery)
	if err != nil {
		return nil, err
	}
	// 倒排没有命中时退回一次标题/正文子串匹配，
	// 覆盖单个汉字、被标点切开的词元等倒排切词无法命中的边角写法。
	if len(hits) == 0 && searchQuery.TSQuery != "" {
		fallback := searchQuery
		fallback.TSQuery = ""
		hits, err = s.repo.SearchDocuments(ctx, fallback)
		if err != nil {
			return nil, err
		}
	}
	if hits == nil {
		hits = make([]domain.SearchHit, 0)
	}
	for i := range hits {
		hits[i].MatchedIn, hits[i].Snippet = describeHit(hits[i].Title, hits[i].ContentText, searchQuery.Normalized)
		hits[i].ContentText = ""
	}
	return hits, nil
}

// ReindexReport 是管理员重建检索索引的统计结果。
type ReindexReport struct {
	Total       int `json:"total"`
	Indexed     int `json:"indexed"`
	Empty       int `json:"empty"`
	Unsupported int `json:"unsupported"`
	Failed      int `json:"failed"`
	Skipped     int `json:"skipped"`
}

// ReindexSearch 为全部有当前版本的文档重新提取正文并刷新索引，仅 dms.admin 可执行。
func (s *Service) ReindexSearch(ctx context.Context, actor string) (*ReindexReport, error) {
	if err := s.authorize(ctx, actor, ActionAdmin); err != nil {
		return nil, err
	}
	docs, err := s.repo.ListAllDocuments(ctx)
	if err != nil {
		return nil, err
	}
	report := &ReindexReport{Total: len(docs)}
	for i := range docs {
		doc := docs[i]
		if doc.CurrentVersion < 1 {
			report.Skipped++
			continue
		}
		version, err := s.repo.GetVersion(ctx, doc.ID, doc.CurrentVersion)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				report.Skipped++
				continue
			}
			return nil, err
		}
		extraction := s.extractVersionContent(version.StorageKey, version.Filename, version.ContentType)
		record := buildIndexRecord(version, extraction)
		if err := s.repo.UpsertSearchIndex(ctx, record); err != nil {
			return nil, err
		}
		switch record.Status {
		case domain.IndexOK:
			report.Indexed++
		case domain.IndexEmpty:
			report.Empty++
		case domain.IndexUnsupported:
			report.Unsupported++
		default:
			report.Failed++
		}
	}
	if err := s.writeAudit(ctx, actor, "dms.search.reindex", reindexResourceKind, "all", map[string]any{
		"total":       report.Total,
		"indexed":     report.Indexed,
		"empty":       report.Empty,
		"unsupported": report.Unsupported,
		"failed":      report.Failed,
		"skipped":     report.Skipped,
	}); err != nil {
		return nil, err
	}
	return report, nil
}

// describeHit 计算命中位置与正文摘要片段。needle 为已小写的检索词。
func describeHit(title, content, needle string) (matchedIn, snippet string) {
	inTitle := needle != "" && strings.Contains(strings.ToLower(title), needle)
	inContent := needle != "" && content != "" && strings.Contains(strings.ToLower(content), needle)
	switch {
	case inTitle && inContent:
		matchedIn = MatchBoth
	case inTitle:
		matchedIn = MatchTitle
		return matchedIn, ""
	case inContent:
		matchedIn = MatchContent
	case content != "":
		// 倒排按全部词元命中但字面写法不连续时，仍标注为正文命中并取开头片段。
		matchedIn = MatchContent
		return matchedIn, snippetAround(content, "")
	default:
		matchedIn = MatchTitle
	}
	return matchedIn, snippetAround(content, needle)
}

// snippetAround 截取命中词附近的正文，前后用省略号标记截断。
func snippetAround(content, needle string) string {
	if content == "" {
		return ""
	}
	runes := []rune(content)
	position := -1
	if needle != "" {
		needleRunes := []rune(needle)
		lowered := make([]rune, len(runes))
		for i, r := range runes {
			lowered[i] = unicode.ToLower(r)
		}
		position = indexRunes(lowered, needleRunes)
	}
	begin := 0
	end := len(runes)
	if position >= 0 {
		begin = position - snippetBefore
		if begin < 0 {
			begin = 0
		}
		// 摘要最多保留「前文 + 检索词 + 后文」，超长检索词也不至于撑爆响应。
		needleLen := len([]rune(needle))
		window := snippetBefore + needleLen + snippetAfter
		if end > begin+window {
			end = begin + window
		}
	} else if end > snippetBefore+snippetAfter+40 {
		end = snippetBefore + snippetAfter + 40
	}
	if begin > end {
		begin = end
	}
	var b strings.Builder
	if begin > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[begin:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return b.String()
}

func indexRunes(haystack, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return -1
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		matched := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
