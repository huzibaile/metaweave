package dms

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
	"golang.org/x/net/html"

	domain "github.com/huzibaile/metaweave/internal/domain/dms"
)

// 提取上限；可在 ADR-059 中查看取舍。
const (
	// extractMaxBytes 是参与正文提取的单个文件字节上限，超过则标记 unsupported（标题仍可检索）。
	extractMaxBytes = 20 << 20
	// indexMaxRunes 是单份文档写入索引的正文字符上限，超出部分截断。
	indexMaxRunes = 200_000
)

var errUnsupportedFormat = errors.New("unsupported document format")

// extractText 从文件字节中提取可供检索的纯文本。
// 返回的 status 只会是 ok / empty / unsupported / failed，不会 panic 到调用方。
func extractText(filename, contentType string, data []byte) (text string, status domain.IndexStatus) {
	status = domain.IndexUnsupported
	defer func() {
		if recover() != nil {
			text, status = "", domain.IndexFailed
		}
	}()
	raw, err := extractRaw(filename, contentType, data)
	if err != nil {
		if errors.Is(err, errUnsupportedFormat) {
			return "", domain.IndexUnsupported
		}
		return "", domain.IndexFailed
	}
	normalized := normalizeExtractedText(raw)
	if normalized == "" {
		return "", domain.IndexEmpty
	}
	return truncateRunes(normalized, indexMaxRunes), domain.IndexOK
}

func extractRaw(filename, contentType string, data []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if ext == "" {
		ext = extensionForMediaType(mediaType)
	}
	switch ext {
	case ".txt", ".md", ".markdown", ".csv", ".tsv", ".json", ".xml", ".yaml", ".yml",
		".log", ".ini", ".toml", ".sql", ".conf", ".properties", ".vue",
		".go", ".ts", ".tsx", ".js", ".jsx", ".css", ".scss", ".java", ".py", ".sh":
		return string(data), nil
	case ".html", ".htm", ".xhtml":
		return extractHTML(data)
	case ".docx", ".docm":
		return extractZIPXML(data, "word/document.xml", "", map[string]bool{"p": true, "tr": true})
	case ".xlsx", ".xlsm":
		return extractXLSX(data)
	case ".pptx", ".pptm":
		return extractZIPXML(data, "ppt/slides/slide", ".xml", map[string]bool{"p": true})
	case ".odt", ".ods", ".odp":
		return extractZIPXML(data, "content.xml", "", map[string]bool{"p": true, "h": true})
	case ".pdf":
		return extractPDF(data)
	default:
		return "", errUnsupportedFormat
	}
}

func extensionForMediaType(mediaType string) string {
	switch {
	case mediaType == "application/pdf":
		return ".pdf"
	case mediaType == "text/html":
		return ".html"
	case strings.Contains(mediaType, "wordprocessingml.document"):
		return ".docx"
	case strings.Contains(mediaType, "spreadsheetml.sheet"):
		return ".xlsx"
	case strings.Contains(mediaType, "presentationml.presentation"):
		return ".pptx"
	case strings.Contains(mediaType, "opendocument.text"), strings.Contains(mediaType, "opendocument.spreadsheet"), strings.Contains(mediaType, "opendocument.presentation"):
		return ".odt"
	case strings.HasPrefix(mediaType, "text/"), mediaType == "application/json", mediaType == "application/xml":
		return ".txt"
	default:
		return ""
	}
}

// extractZIPXML 读取 OOXML/ODF 包内的 XML 并收集字符数据。
// namePrefix 非空且 suffix 为空时匹配该前缀开头的全部条目（如 PPT 的每页 slideN.xml）。
func extractZIPXML(data []byte, name, suffix string, breaks map[string]bool) (string, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(reader.File))
	for _, file := range reader.File {
		if suffix != "" {
			if strings.HasPrefix(file.Name, name) && strings.HasSuffix(file.Name, suffix) && !strings.Contains(file.Name, "/_rels/") {
				names = append(names, file.Name)
			}
			continue
		}
		if file.Name == name {
			names = append(names, file.Name)
		}
	}
	if len(names) == 0 {
		return "", errUnsupportedFormat
	}
	sort.Strings(names)
	var out strings.Builder
	for _, wanted := range names {
		for _, file := range reader.File {
			if file.Name != wanted {
				continue
			}
			rc, err := file.Open()
			if err != nil {
				return "", err
			}
			content, readErr := io.ReadAll(io.LimitReader(rc, extractMaxBytes+1))
			_ = rc.Close()
			if readErr != nil {
				return "", readErr
			}
			if len(content) > extractMaxBytes {
				return "", errUnsupportedFormat
			}
			extracted, err := collectXMLText(content, breaks)
			if err != nil {
				return "", err
			}
			out.WriteString(extracted)
			out.WriteByte('\n')
		}
	}
	return out.String(), nil
}

func extractXLSX(data []byte) (string, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(reader.File))
	for _, file := range reader.File {
		if file.Name == "xl/sharedStrings.xml" || (strings.HasPrefix(file.Name, "xl/worksheets/sheet") && strings.HasSuffix(file.Name, ".xml")) {
			names = append(names, file.Name)
		}
	}
	if len(names) == 0 {
		return "", errUnsupportedFormat
	}
	sort.Strings(names)
	var out strings.Builder
	for _, file := range reader.File {
		if !containsString(names, file.Name) {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return "", err
		}
		content, readErr := io.ReadAll(io.LimitReader(rc, extractMaxBytes+1))
		_ = rc.Close()
		if readErr != nil {
			return "", readErr
		}
		if len(content) > extractMaxBytes {
			return "", errUnsupportedFormat
		}
		extracted, err := collectXMLText(content, map[string]bool{"row": true, "si": true})
		if err != nil {
			return "", err
		}
		out.WriteString(extracted)
		out.WriteByte('\n')
	}
	return out.String(), nil
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// collectXMLText 收集 XML 文档中的全部字符数据；结束标签名命中 breaks 时补一个换行。
func collectXMLText(content []byte, breaks map[string]bool) (string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(content))
	decoder.Strict = false
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	var out strings.Builder
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		switch typed := token.(type) {
		case xml.CharData:
			out.Write(typed)
		case xml.EndElement:
			if breaks[typed.Name.Local] {
				out.WriteByte('\n')
			}
		}
	}
	return out.String(), nil
}

func extractHTML(data []byte) (string, error) {
	tokenizer := html.NewTokenizer(bytes.NewReader(data))
	var out strings.Builder
	rawTag := ""
	for {
		kind := tokenizer.Next()
		switch kind {
		case html.ErrorToken:
			if tokenizer.Err() == io.EOF {
				return out.String(), nil
			}
			return "", tokenizer.Err()
		case html.TextToken:
			if rawTag == "" {
				out.Write(tokenizer.Text())
			}
		case html.StartTagToken:
			name, _ := tokenizer.TagName()
			tag := strings.ToLower(string(name))
			if tag == "script" || tag == "style" {
				rawTag = tag
			}
			if blockTag(tag) {
				out.WriteByte('\n')
			}
		case html.EndTagToken:
			name, _ := tokenizer.TagName()
			tag := strings.ToLower(string(name))
			if tag == rawTag {
				rawTag = ""
			}
			if blockTag(tag) {
				out.WriteByte('\n')
			}
		}
	}
}

func blockTag(tag string) bool {
	switch tag {
	case "p", "div", "br", "li", "tr", "td", "th", "h1", "h2", "h3", "h4", "h5", "h6", "section", "article", "title":
		return true
	default:
		return false
	}
}

func extractPDF(data []byte) (text string, err error) {
	defer func() {
		if recover() != nil {
			text, err = "", errors.New("pdf text extraction failed")
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	plain, err := reader.GetPlainText()
	if err != nil {
		return "", err
	}
	content, err := io.ReadAll(io.LimitReader(plain, indexMaxRunes*4))
	if err != nil {
		return "", err
	}
	return string(content), nil
}

// normalizeExtractedText 折叠空白与不可见控制字符，得到单行正文。
func normalizeExtractedText(raw string) string {
	var out strings.Builder
	out.Grow(len(raw))
	pendingSpace := false
	wrote := false
	for _, r := range raw {
		if r == 0 || r == '\u200b' || r == '\ufeff' || unicode.IsControl(r) {
			if r == '\n' || r == '\r' || r == '\t' {
				if wrote {
					pendingSpace = true
				}
			}
			continue
		}
		if unicode.IsSpace(r) {
			if wrote {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			out.WriteByte(' ')
			pendingSpace = false
		}
		out.WriteRune(r)
		wrote = true
	}
	return out.String()
}

func truncateRunes(text string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit])
}
