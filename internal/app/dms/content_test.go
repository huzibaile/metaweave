package dms

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"

	domain "github.com/huzibaile/metaweave/internal/domain/dms"
)

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func simplePDF(text string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\nBT /F1 16 Tf 20 100 Td (%s) Tj ET\nendstream", len(fmt.Sprintf("BT /F1 16 Tf 20 100 Td (%s) Tj ET", text)), text),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, body := range objects {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}

func TestExtractTextFromOfficeDocuments(t *testing.T) {
	cases := []struct {
		name        string
		filename    string
		contentType string
		data        []byte
		wantStatus  domain.IndexStatus
		mustContain []string
		mustNot     []string
	}{
		{
			name: "markdown plain text", filename: "spec.md", contentType: "text/markdown",
			data: []byte("# 需求说明\n\n第一段\t内容 & <原样>"), wantStatus: domain.IndexOK,
			mustContain: []string{"需求说明", "第一段 内容 & <原样>"},
		},
		{
			name: "html drops script and style", filename: "report.html", contentType: "text/html",
			data:        []byte(`<html><head><style>.x{color:red}</style><script>alert("秘密脚本")</script></head><body><h1>年度报告</h1><p>第一段<b>重点</b></p><p>第二段</p></body></html>`),
			wantStatus:  domain.IndexOK,
			mustContain: []string{"年度报告", "第一段重点", "第二段"},
			mustNot:     []string{"alert", "秘密脚本", "color:red"},
		},
		{
			name: "docx word document", filename: "plan.docx", contentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			data: zipBytes(t, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>需求</w:t></w:r><w:r><w:t>规格</w:t></w:r></w:p><w:p><w:r><w:t>第二段</w:t></w:r></w:p></w:body></w:document>`,
				"docProps/core.xml": `<cp:coreProperties xmlns:cp="x"><dc:title>元数据标题不进入正文</dc:title></cp:coreProperties>`,
			}),
			wantStatus: domain.IndexOK, mustContain: []string{"需求规格 第二段"}, mustNot: []string{"元数据标题"},
		},
		{
			name: "xlsx shared strings and sheets", filename: "budget.xlsx", contentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			data: zipBytes(t, map[string]string{
				"xl/sharedStrings.xml":     `<sst><si><t>预算科目</t></si><si><t>差旅费</t></si></sst>`,
				"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row><c t="s"><v>0</v></c><c><v>2026</v></c></row><row><c t="s"><v>1</v></c></row></sheetData></worksheet>`,
			}),
			wantStatus: domain.IndexOK, mustContain: []string{"预算科目", "差旅费", "2026"},
		},
		{
			name: "pptx slides in order", filename: "deck.pptx", contentType: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
			data: zipBytes(t, map[string]string{
				"ppt/slides/slide1.xml":            `<p:sld xmlns:p="p" xmlns:a="a"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>第一页要点</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
				"ppt/slides/slide2.xml":            `<p:sld xmlns:p="p" xmlns:a="a"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>第二页要点</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
				"ppt/slides/_rels/slide1.xml.rels": `<Relationships><Relationship Target="slideLayout1.xml"/></Relationships>`,
			}),
			wantStatus: domain.IndexOK, mustContain: []string{"第一页要点", "第二页要点"},
		},
		{
			name: "odt content xml", filename: "note.odt", contentType: "application/vnd.oasis.opendocument.text",
			data:        zipBytes(t, map[string]string{"content.xml": `<office:document-content xmlns:office="o" xmlns:text="t"><text:p>开放文档正文</text:p></office:document-content>`}),
			wantStatus:  domain.IndexOK,
			mustContain: []string{"开放文档正文"},
		},
		{
			name: "content type fallback for text", filename: "blob-without-ext", contentType: "text/plain; charset=utf-8",
			data: []byte("按媒体类型识别正文"), wantStatus: domain.IndexOK, mustContain: []string{"按媒体类型识别正文"},
		},
		{
			name: "pdf text extraction", filename: "manual.pdf", contentType: "application/pdf",
			data: simplePDF("Hello Metaweave PDF"), wantStatus: domain.IndexOK, mustContain: []string{"Hello"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, status := extractText(tc.filename, tc.contentType, tc.data)
			if status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (text=%q)", status, tc.wantStatus, text)
			}
			for _, want := range tc.mustContain {
				if !strings.Contains(text, want) {
					t.Fatalf("extracted text %q missing %q", text, want)
				}
			}
			for _, unwanted := range tc.mustNot {
				if strings.Contains(text, unwanted) {
					t.Fatalf("extracted text %q should not contain %q", text, unwanted)
				}
			}
		})
	}
}

func TestExtractTextStatusesAndNormalization(t *testing.T) {
	// 不支持的二进制格式不读取字节内容。
	if text, status := extractText("archive.zip", "application/zip", []byte("PK 机密内容")); status != domain.IndexUnsupported || text != "" {
		t.Fatalf("zip should be unsupported, got status=%q text=%q", status, text)
	}
	if text, status := extractText("photo.png", "image/png", []byte("机密像素")); status != domain.IndexUnsupported || text != "" {
		t.Fatalf("png should be unsupported, got status=%q text=%q", status, text)
	}
	// 损坏的 docx 与 pdf 标记 failed，不把原始字节当正文。
	if text, status := extractText("broken.docx", "", []byte("not a zip archive 假内容")); status != domain.IndexFailed || text != "" {
		t.Fatalf("broken docx should fail, got status=%q text=%q", status, text)
	}
	if text, status := extractText("broken.pdf", "application/pdf", []byte("not a pdf")); status != domain.IndexFailed || text != "" {
		t.Fatalf("broken pdf should fail, got status=%q text=%q", status, text)
	}
	// 空/纯不可见字符文本标记 empty。
	if text, status := extractText("blank.txt", "text/plain", []byte(" \n\t\u200b\ufeff\x00  ")); status != domain.IndexEmpty || text != "" {
		t.Fatalf("blank text should be empty, got status=%q text=%q", status, text)
	}
	// 控制字符、零宽字符与多余空白折叠为单空格。
	text, status := extractText("mixed.txt", "text/plain", []byte("A\x00B\u200bC\ufeffD\n\n\t E   F"))
	if status != domain.IndexOK || text != "ABCD E F" {
		t.Fatalf("normalization mismatch: status=%q text=%q", status, text)
	}
	// 超长文本按字符数截断到上限。
	long := strings.Repeat("长", indexMaxRunes+25)
	truncated, status := extractText("long.txt", "text/plain", []byte(long))
	if status != domain.IndexOK || len([]rune(truncated)) != indexMaxRunes {
		t.Fatalf("truncation mismatch: status=%q runes=%d", status, len([]rune(truncated)))
	}
}
