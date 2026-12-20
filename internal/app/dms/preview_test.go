package dms_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
)

const (
	previewActor       = "11111111-1111-4111-8111-111111111111"
	previewOtherActor  = "22222222-2222-4222-8222-222222222222"
	previewReaderActor = "33333333-3333-4333-8333-333333333333"
)

func previewFakePDFBytes() []byte {
	return []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<<>>\n%%EOF\n")
}

func previewWritePDF(outputDir string, data []byte) (string, error) {
	path := filepath.Join(outputDir, "input.pdf")
	return path, os.WriteFile(path, data, 0o600)
}

type previewFakeConverter struct {
	mu         sync.Mutex
	calls      int
	inputs     []string
	outputDirs []string
	fn         func(ctx context.Context, inputPath, outputDir string) (string, error)
}

func (f *previewFakeConverter) Convert(ctx context.Context, inputPath, outputDir string) (string, error) {
	f.mu.Lock()
	f.calls++
	f.inputs = append(f.inputs, inputPath)
	f.outputDirs = append(f.outputDirs, outputDir)
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, inputPath, outputDir)
	}
	return previewWritePDF(outputDir, previewFakePDFBytes())
}

func (f *previewFakeConverter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *previewFakeConverter) lastPaths() (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.inputs) == 0 {
		return "", ""
	}
	return f.inputs[len(f.inputs)-1], f.outputDirs[len(f.outputDirs)-1]
}

type previewFixture struct {
	docs   *appdms.Service
	repo   *fakeRepo
	audit  *auditSpy
	nodeID string
}

func newPreviewFixture(t *testing.T) *previewFixture {
	t.Helper()
	docs, repo, audit := newService(t)
	node, err := docs.CreateNode(context.Background(), appdms.CreateNodeInput{
		Actor: previewActor, Type: domaindms.NodeProject, Name: "在线预览测试",
	})
	if err != nil {
		t.Fatalf("create preview fixture node: %v", err)
	}
	return &previewFixture{docs: docs, repo: repo, audit: audit, nodeID: node.ID}
}

func (f *previewFixture) addDoc(t *testing.T, filename, contentType string, data []byte) (*domaindms.Document, *domaindms.Version) {
	t.Helper()
	ctx := context.Background()
	doc, err := f.docs.CreateDocument(ctx, appdms.CreateDocumentInput{
		Actor: previewActor, NodeID: f.nodeID, DocType: "需求规格说明书", Title: "预览 " + filename,
	})
	if err != nil {
		t.Fatalf("create preview document %q: %v", filename, err)
	}
	version, err := f.docs.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{
		Actor: previewActor, Filename: filename, ContentType: contentType, Label: "预览测试",
		Reader: bytes.NewReader(data),
	})
	if err != nil {
		t.Fatalf("upload preview version %q: %v", filename, err)
	}
	return doc, version
}

func newTestPreview(t *testing.T, docs *appdms.Service, opts ...appdms.PreviewOption) (*appdms.PreviewService, string) {
	t.Helper()
	cacheDir := filepath.Join(t.TempDir(), "previews")
	all := []appdms.PreviewOption{appdms.WithPreviewCacheDir(cacheDir)}
	all = append(all, opts...)
	return appdms.NewPreviewService(docs, all...), cacheDir
}

func previewCachePath(cacheDir, sha string) string {
	return filepath.Join(cacheDir, "v1", strings.ToLower(sha)+".pdf")
}

func requireNoPreviewCache(t *testing.T, cacheDir, sha string) {
	t.Helper()
	if _, err := os.Stat(previewCachePath(cacheDir, sha)); !os.IsNotExist(err) {
		t.Fatalf("failed, oversized or cancelled preview must not be cached: stat err=%v", err)
	}
}

func readPreviewStream(t *testing.T, reader io.ReadCloser) []byte {
	t.Helper()
	if reader == nil {
		t.Fatal("preview reader is nil")
	}
	defer func() { _ = reader.Close() }()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read preview stream: %v", err)
	}
	return body
}

func TestPreviewFormatDetection(t *testing.T) {
	fixture := newPreviewFixture(t)
	nativePDF := []byte("%PDF-1.4\n% native bytes\n%%EOF\n")
	officeBytes := []byte("fake office bytes; converter stub does not parse OOXML")
	docxMIME := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	xlsxMIME := "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	pptxMIME := "application/vnd.openxmlformats-officedocument.presentationml.presentation"

	cases := []struct {
		name        string
		filename    string
		contentType string
		data        []byte
		want        string
		wantInput   string
	}{
		{"docx", "方案.docx", docxMIME, officeBytes, "convert", "input.docx"},
		{"xlsx", "预算.xlsx", xlsxMIME, officeBytes, "convert", "input.xlsx"},
		{"pptx", "汇报.pptx", pptxMIME, officeBytes, "convert", "input.pptx"},
		{"odt", "说明.odt", "application/vnd.oasis.opendocument.text", officeBytes, "convert", "input.odt"},
		{"ods", "表格.ods", "application/vnd.oasis.opendocument.spreadsheet", officeBytes, "convert", "input.ods"},
		{"odp", "演示.odp", "application/vnd.oasis.opendocument.presentation", officeBytes, "convert", "input.odp"},
		{"doc", "旧方案.doc", "application/msword", officeBytes, "convert", "input.doc"},
		{"xls", "旧表格.xls", "application/vnd.ms-excel", officeBytes, "convert", "input.xls"},
		{"ppt", "旧演示.ppt", "application/vnd.ms-powerpoint", officeBytes, "convert", "input.ppt"},
		{"rtf", "说明.rtf", "application/rtf", officeBytes, "convert", "input.rtf"},
		{"uppercase extension", "REPORT.DOCX", "application/octet-stream", officeBytes, "convert", "input.docx"},
		{"content type fallback docx", "无扩展方案", docxMIME, officeBytes, "convert", "input.docx"},
		{"content type with parameters", "无扩展表格", xlsxMIME + "; charset=binary", officeBytes, "convert", "input.xlsx"},
		{"native pdf extension", "manual.pdf", "application/pdf", nativePDF, "native", ""},
		{"native pdf content type", "扫描件", "application/pdf", nativePDF, "native", ""},
		{"unsupported markdown", "README.md", "text/markdown", []byte("# not previewable"), "unsupported", ""},
		{"unsupported text", "note.txt", "text/plain", []byte("plain text"), "unsupported", ""},
		{"unsupported image", "diagram.png", "image/png", []byte("\x89PNG\r\n\x1a\n"), "unsupported", ""},
		{"unsupported macro format", "macro.docm", "application/vnd.ms-word.document.macroEnabled.12", officeBytes, "unsupported", ""},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, version := fixture.addDoc(t, tc.filename, tc.contentType, tc.data)
			converter := &previewFakeConverter{}
			preview, cacheDir := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))

			info, err := preview.Preview(ctx, doc.ID, previewActor)
			switch tc.want {
			case "convert":
				if err != nil {
					t.Fatalf("Preview(%q): %v", tc.filename, err)
				}
				if info.Status != appdms.PreviewStatusReady || info.Format != appdms.PreviewFormatPDF {
					t.Fatalf("unexpected preview info: %+v", info)
				}
				if info.DocumentID != doc.ID || info.VersionNo != version.VersionNo || info.SHA256 != version.SHA256 {
					t.Fatalf("preview identity mismatch: %+v version=%+v", info, version)
				}
				if info.Filename != "pdf" && filepath.Ext(info.Filename) != ".pdf" {
					t.Fatalf("expected .pdf filename, got %q", info.Filename)
				}
				if info.Cached || info.Size <= 0 || info.Reason != "" {
					t.Fatalf("unexpected fresh conversion info: %+v", info)
				}
				if converter.callCount() != 1 {
					t.Fatalf("expected one conversion, got %d", converter.callCount())
				}
				gotInput, gotOutputDir := converter.lastPaths()
				if filepath.Base(gotInput) != tc.wantInput {
					t.Fatalf("expected fixed input name %q, got %q", tc.wantInput, gotInput)
				}
				cachePath := previewCachePath(cacheDir, version.SHA256)
				if _, err := os.Stat(cachePath); err != nil {
					t.Fatalf("expected cache file: %v", err)
				}
				if _, err := os.Stat(gotOutputDir); !os.IsNotExist(err) {
					t.Fatalf("conversion temp dir should be cleaned up: stat err=%v", err)
				}
				reader, openInfo, err := preview.OpenPreview(ctx, doc.ID, previewActor)
				if err != nil {
					t.Fatalf("OpenPreview: %v", err)
				}
				body := readPreviewStream(t, reader)
				if !bytes.Equal(body, previewFakePDFBytes()) {
					t.Fatalf("unexpected converted PDF bytes: %q", body)
				}
				if openInfo == nil || !openInfo.Cached || openInfo.Status != appdms.PreviewStatusReady {
					t.Fatalf("expected cache hit info from second call, got %+v", openInfo)
				}
				if converter.callCount() != 1 {
					t.Fatalf("cache hit should not convert again, calls=%d", converter.callCount())
				}
			case "native":
				if err != nil {
					t.Fatalf("Preview(native pdf): %v", err)
				}
				if info.Status != appdms.PreviewStatusReady || info.Format != appdms.PreviewFormatPDF ||
					info.Cached || info.Size != int64(len(nativePDF)) || !strings.HasSuffix(info.Filename, ".pdf") {
					t.Fatalf("unexpected native pdf info: %+v", info)
				}
				if info.SHA256 != version.SHA256 || info.VersionNo != version.VersionNo {
					t.Fatalf("native pdf identity mismatch: %+v", info)
				}
				reader, openInfo, err := preview.OpenPreview(ctx, doc.ID, previewActor)
				if err != nil {
					t.Fatalf("OpenPreview(native pdf): %v", err)
				}
				if openInfo == nil || openInfo.Cached || openInfo.Size != int64(len(nativePDF)) {
					t.Fatalf("unexpected native pdf open info: %+v", openInfo)
				}
				if body := readPreviewStream(t, reader); !bytes.Equal(body, nativePDF) {
					t.Fatalf("native pdf bytes changed: %q", body)
				}
				if converter.callCount() != 0 {
					t.Fatalf("native pdf must not invoke converter, calls=%d", converter.callCount())
				}
			case "unsupported":
				if !errors.Is(err, appdms.ErrPreviewUnsupported) {
					t.Fatalf("expected ErrPreviewUnsupported, got %v", err)
				}
				if info == nil || info.Status != appdms.PreviewStatusUnsupported || info.Format != appdms.PreviewFormatPDF ||
					info.Reason == "" || info.Cached || info.Size != 0 {
					t.Fatalf("unexpected unsupported info: %+v", info)
				}
				reader, openInfo, openErr := preview.OpenPreview(ctx, doc.ID, previewActor)
				if reader != nil || openInfo == nil || openInfo.Status != appdms.PreviewStatusUnsupported ||
					!errors.Is(openErr, appdms.ErrPreviewUnsupported) {
					t.Fatalf("unexpected unsupported OpenPreview result: reader=%v info=%+v err=%v", reader, openInfo, openErr)
				}
				if converter.callCount() != 0 {
					t.Fatalf("unsupported format must not invoke converter, calls=%d", converter.callCount())
				}
			}
			_ = cacheDir
		})
	}
}

func TestPreviewCacheHitDedupAndReadOnly(t *testing.T) {
	ctx := context.Background()
	fixture := newPreviewFixture(t)
	doc, version := fixture.addDoc(t, "并发方案.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte("office body"))

	converter := &previewFakeConverter{}
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	converter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return previewWritePDF(outputDir, previewFakePDFBytes())
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	preview, cacheDir := newTestPreview(t, fixture.docs,
		appdms.WithPreviewConverter(converter), appdms.WithPreviewTimeout(5*time.Second))

	beforeDoc, err := fixture.repo.GetDocument(ctx, doc.ID)
	if err != nil {
		t.Fatalf("get document before preview: %v", err)
	}
	beforeVersions, err := fixture.repo.ListVersions(ctx, doc.ID)
	if err != nil {
		t.Fatalf("list versions before preview: %v", err)
	}
	beforeAudit := append([]string(nil), fixture.audit.actions()...)

	type callResult struct {
		info *appdms.PreviewInfo
		err  error
	}
	results := make(chan callResult, 2)
	go func() {
		info, callErr := preview.Preview(ctx, doc.ID, previewActor)
		results <- callResult{info: info, err: callErr}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first conversion did not start")
	}
	secondLaunched := make(chan struct{})
	go func() {
		close(secondLaunched)
		info, callErr := preview.Preview(ctx, doc.ID, previewActor)
		results <- callResult{info: info, err: callErr}
	}()
	<-secondLaunched
	time.Sleep(100 * time.Millisecond)
	close(release)

	var first, second callResult
	for i := 0; i < 2; i++ {
		select {
		case res := <-results:
			if i == 0 {
				first = res
			} else {
				second = res
			}
		case <-time.After(3 * time.Second):
			t.Fatal("concurrent preview did not finish")
		}
	}
	if first.err != nil || second.err != nil {
		t.Fatalf("concurrent preview failed: first=%v second=%v", first.err, second.err)
	}
	if first.info == nil || second.info == nil ||
		first.info.Status != appdms.PreviewStatusReady || second.info.Status != appdms.PreviewStatusReady {
		t.Fatalf("unexpected concurrent preview info: first=%+v second=%+v", first.info, second.info)
	}
	if converter.callCount() != 1 {
		t.Fatalf("concurrent previews must deduplicate conversion, calls=%d", converter.callCount())
	}
	if first.info.Cached {
		t.Fatalf("leader should report a fresh conversion, got %+v", first.info)
	}
	if !second.info.Cached {
		t.Fatalf("shared in-flight waiter should report cached/shared result, got %+v", second.info)
	}

	cachePath := previewCachePath(cacheDir, version.SHA256)
	cacheInfo, err := os.Lstat(cachePath)
	if err != nil {
		t.Fatalf("stat preview cache: %v", err)
	}
	if !cacheInfo.Mode().IsRegular() || cacheInfo.Size() != first.info.Size || cacheInfo.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected cache file mode/size: mode=%v size=%d want=%d", cacheInfo.Mode(), cacheInfo.Size(), first.info.Size)
	}
	versionDirInfo, err := os.Stat(filepath.Dir(cachePath))
	if err != nil {
		t.Fatalf("stat preview version cache dir: %v", err)
	}
	if versionDirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("preview cache dir must be 0700, got %v", versionDirInfo.Mode().Perm())
	}
	rootInfo, err := os.Stat(cacheDir)
	if err != nil {
		t.Fatalf("stat preview cache root: %v", err)
	}
	if rootInfo.Mode().Perm() != 0o700 {
		t.Fatalf("preview cache root must be 0700, got %v", rootInfo.Mode().Perm())
	}
	rootEntries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("read preview cache root: %v", err)
	}
	if len(rootEntries) != 1 || rootEntries[0].Name() != "v1" {
		t.Fatalf("unexpected cache root entries (temp files should be cleaned): %v", rootEntries)
	}
	versionEntries, err := os.ReadDir(filepath.Dir(cachePath))
	if err != nil {
		t.Fatalf("read preview version cache dir: %v", err)
	}
	if len(versionEntries) != 1 || versionEntries[0].Name() != filepath.Base(cachePath) {
		t.Fatalf("unexpected version cache entries: %v", versionEntries)
	}

	hit, err := preview.Preview(ctx, doc.ID, previewActor)
	if err != nil {
		t.Fatalf("cached Preview: %v", err)
	}
	if !hit.Cached || hit.Status != appdms.PreviewStatusReady || hit.Size != first.info.Size {
		t.Fatalf("expected cached hit, got %+v", hit)
	}
	if converter.callCount() != 1 {
		t.Fatalf("cache hit must not invoke converter, calls=%d", converter.callCount())
	}
	reader, openInfo, err := preview.OpenPreview(ctx, doc.ID, previewActor)
	if err != nil {
		t.Fatalf("OpenPreview cache hit: %v", err)
	}
	if openInfo == nil || !openInfo.Cached {
		t.Fatalf("expected cached open info, got %+v", openInfo)
	}
	if body := readPreviewStream(t, reader); !bytes.Equal(body, previewFakePDFBytes()) {
		t.Fatalf("unexpected cached PDF bytes: %q", body)
	}

	afterDoc, err := fixture.repo.GetDocument(ctx, doc.ID)
	if err != nil {
		t.Fatalf("get document after preview: %v", err)
	}
	if !reflect.DeepEqual(*beforeDoc, *afterDoc) {
		t.Fatalf("preview changed document state:\nbefore=%+v\nafter=%+v", *beforeDoc, *afterDoc)
	}
	afterVersions, err := fixture.repo.ListVersions(ctx, doc.ID)
	if err != nil {
		t.Fatalf("list versions after preview: %v", err)
	}
	if !reflect.DeepEqual(beforeVersions, afterVersions) {
		t.Fatalf("preview changed versions:\nbefore=%+v\nafter=%+v", beforeVersions, afterVersions)
	}
	if afterAudit := fixture.audit.actions(); !reflect.DeepEqual(beforeAudit, afterAudit) {
		t.Fatalf("preview produced audit records: before=%v after=%v", beforeAudit, afterAudit)
	}
}

func TestPreviewTimeoutCancelAndRetry(t *testing.T) {
	ctx := context.Background()
	fixture := newPreviewFixture(t)
	doc, version := fixture.addDoc(t, "超时方案.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte("timeout body"))

	var mu sync.Mutex
	attempts := 0
	converter := &previewFakeConverter{}
	converter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
		mu.Lock()
		attempts++
		attempt := attempts
		mu.Unlock()
		if attempt == 1 {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return previewWritePDF(outputDir, previewFakePDFBytes())
	}
	preview, cacheDir := newTestPreview(t, fixture.docs,
		appdms.WithPreviewConverter(converter), appdms.WithPreviewTimeout(80*time.Millisecond))

	start := time.Now()
	info, err := preview.Preview(ctx, doc.ID, previewActor)
	if !errors.Is(err, appdms.ErrPreviewUnavailable) {
		t.Fatalf("expected ErrPreviewUnavailable on timeout, got %v", err)
	}
	if info == nil || info.Status != appdms.PreviewStatusFailed || info.Reason == "" || info.Cached {
		t.Fatalf("unexpected timeout info: %+v", info)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("preview timeout took too long: %v", elapsed)
	}
	requireNoPreviewCache(t, cacheDir, version.SHA256)
	mu.Lock()
	gotAttempts := attempts
	mu.Unlock()
	if gotAttempts != 1 {
		t.Fatalf("expected one timed-out attempt, got %d", gotAttempts)
	}

	// 超时失败不缓存，下一次请求可以重新转换成功。
	retryInfo, err := preview.Preview(ctx, doc.ID, previewActor)
	if err != nil {
		t.Fatalf("retry after timeout failed: %v", err)
	}
	if retryInfo.Status != appdms.PreviewStatusReady || retryInfo.Cached {
		t.Fatalf("unexpected retry info: %+v", retryInfo)
	}
	mu.Lock()
	gotAttempts = attempts
	mu.Unlock()
	if gotAttempts != 2 {
		t.Fatalf("expected two conversion attempts after retry, got %d", gotAttempts)
	}
	if _, err := os.Stat(previewCachePath(cacheDir, version.SHA256)); err != nil {
		t.Fatalf("retry should populate cache: %v", err)
	}

	// 显式取消调用方上下文应中止转换，不写缓存。
	doc2, version2 := fixture.addDoc(t, "取消方案.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte("cancel body"))
	started := make(chan struct{})
	cancelConverter := &previewFakeConverter{}
	cancelConverter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}
	cancelPreview, cancelCacheDir := newTestPreview(t, fixture.docs,
		appdms.WithPreviewConverter(cancelConverter), appdms.WithPreviewTimeout(5*time.Second))
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type callResult struct {
		info *appdms.PreviewInfo
		err  error
	}
	results := make(chan callResult, 1)
	go func() {
		callInfo, callErr := cancelPreview.Preview(callCtx, doc2.ID, previewActor)
		results <- callResult{info: callInfo, err: callErr}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellable conversion did not start")
	}
	cancel()
	select {
	case res := <-results:
		if !errors.Is(res.err, appdms.ErrPreviewUnavailable) {
			t.Fatalf("expected ErrPreviewUnavailable after cancel, got %v", res.err)
		}
		if res.info == nil || res.info.Status != appdms.PreviewStatusFailed || res.info.Reason == "" {
			t.Fatalf("unexpected cancelled info: %+v", res.info)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled preview did not return")
	}
	if cancelConverter.callCount() != 1 {
		t.Fatalf("expected one cancelled conversion, got %d", cancelConverter.callCount())
	}
	requireNoPreviewCache(t, cancelCacheDir, version2.SHA256)
}

func TestPreviewConversionFailuresAreRetryableAndNotCached(t *testing.T) {
	ctx := context.Background()
	docxMIME := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

	t.Run("converter error then retry", func(t *testing.T) {
		fixture := newPreviewFixture(t)
		doc, version := fixture.addDoc(t, "失败方案.docx", docxMIME, []byte("failure body"))
		var mu sync.Mutex
		attempts := 0
		converter := &previewFakeConverter{}
		converter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
			mu.Lock()
			attempts++
			attempt := attempts
			mu.Unlock()
			if attempt == 1 {
				return "", errors.New("soffice crashed with sensitive-detail-marker")
			}
			return previewWritePDF(outputDir, previewFakePDFBytes())
		}
		preview, cacheDir := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))
		info, err := preview.Preview(ctx, doc.ID, previewActor)
		if !errors.Is(err, appdms.ErrPreviewFailed) {
			t.Fatalf("expected ErrPreviewFailed, got %v", err)
		}
		if info == nil || info.Status != appdms.PreviewStatusFailed || info.Reason == "" {
			t.Fatalf("unexpected failed info: %+v", info)
		}
		if strings.Contains(info.Reason, "sensitive-detail-marker") {
			t.Fatalf("public preview reason leaked converter detail: %q", info.Reason)
		}
		requireNoPreviewCache(t, cacheDir, version.SHA256)
		retryInfo, err := preview.Preview(ctx, doc.ID, previewActor)
		if err != nil {
			t.Fatalf("retry after converter error: %v", err)
		}
		if retryInfo.Status != appdms.PreviewStatusReady || converter.callCount() != 2 {
			t.Fatalf("retry should convert successfully: info=%+v calls=%d", retryInfo, converter.callCount())
		}
	})

	t.Run("invalid pdf output", func(t *testing.T) {
		fixture := newPreviewFixture(t)
		doc, version := fixture.addDoc(t, "非法输出.docx", docxMIME, []byte("invalid pdf body"))
		converter := &previewFakeConverter{fn: func(ctx context.Context, inputPath, outputDir string) (string, error) {
			return previewWritePDF(outputDir, []byte("not a pdf at all"))
		}}
		preview, cacheDir := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))
		info, err := preview.Preview(ctx, doc.ID, previewActor)
		if !errors.Is(err, appdms.ErrPreviewFailed) || info == nil || info.Status != appdms.PreviewStatusFailed {
			t.Fatalf("expected failed preview for non-PDF output: info=%+v err=%v", info, err)
		}
		requireNoPreviewCache(t, cacheDir, version.SHA256)
	})

	t.Run("empty output", func(t *testing.T) {
		fixture := newPreviewFixture(t)
		doc, version := fixture.addDoc(t, "空输出.docx", docxMIME, []byte("empty output body"))
		converter := &previewFakeConverter{fn: func(ctx context.Context, inputPath, outputDir string) (string, error) {
			return previewWritePDF(outputDir, nil)
		}}
		preview, cacheDir := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))
		info, err := preview.Preview(ctx, doc.ID, previewActor)
		if !errors.Is(err, appdms.ErrPreviewFailed) || info == nil || info.Status != appdms.PreviewStatusFailed {
			t.Fatalf("expected failed preview for empty output: info=%+v err=%v", info, err)
		}
		requireNoPreviewCache(t, cacheDir, version.SHA256)
	})

	t.Run("missing converter command", func(t *testing.T) {
		fixture := newPreviewFixture(t)
		doc, version := fixture.addDoc(t, "无转换器.docx", docxMIME, []byte("missing converter body"))
		preview, cacheDir := newTestPreview(t, fixture.docs,
			appdms.WithPreviewCommand(filepath.Join(t.TempDir(), "missing-soffice")))
		info, err := preview.Preview(ctx, doc.ID, previewActor)
		if !errors.Is(err, appdms.ErrPreviewUnavailable) {
			t.Fatalf("expected ErrPreviewUnavailable for missing converter, got %v", err)
		}
		if info == nil || info.Status != appdms.PreviewStatusFailed || info.Reason == "" {
			t.Fatalf("unexpected missing converter info: %+v", info)
		}
		requireNoPreviewCache(t, cacheDir, version.SHA256)
	})
}

func TestPreviewRejectsOversizeInvalidAndEscapedOutput(t *testing.T) {
	ctx := context.Background()
	docxMIME := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

	t.Run("oversize output is not cached and retry succeeds", func(t *testing.T) {
		fixture := newPreviewFixture(t)
		doc, version := fixture.addDoc(t, "超大输出.docx", docxMIME, []byte("oversize body"))
		oversize := append(append([]byte(nil), previewFakePDFBytes()...), bytes.Repeat([]byte("x"), 256)...)
		var mu sync.Mutex
		attempts := 0
		converter := &previewFakeConverter{}
		converter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
			mu.Lock()
			attempts++
			attempt := attempts
			mu.Unlock()
			if attempt == 1 {
				return previewWritePDF(outputDir, oversize)
			}
			return previewWritePDF(outputDir, previewFakePDFBytes())
		}
		limit := int64(len(previewFakePDFBytes()) + 16)
		preview, cacheDir := newTestPreview(t, fixture.docs,
			appdms.WithPreviewConverter(converter), appdms.WithPreviewMaxOutputBytes(limit))
		info, err := preview.Preview(ctx, doc.ID, previewActor)
		if !errors.Is(err, appdms.ErrPreviewTooLarge) {
			t.Fatalf("expected ErrPreviewTooLarge, got %v", err)
		}
		if info == nil || info.Status != appdms.PreviewStatusFailed || info.Size != 0 {
			t.Fatalf("unexpected oversized info: %+v", info)
		}
		requireNoPreviewCache(t, cacheDir, version.SHA256)
		retryInfo, err := preview.Preview(ctx, doc.ID, previewActor)
		if err != nil {
			t.Fatalf("retry within limit should succeed: %v", err)
		}
		if retryInfo.Status != appdms.PreviewStatusReady || retryInfo.Size > limit || converter.callCount() != 2 {
			t.Fatalf("unexpected retry result after oversize: info=%+v calls=%d", retryInfo, converter.callCount())
		}
	})

	t.Run("converter output outside temp dir is rejected", func(t *testing.T) {
		fixture := newPreviewFixture(t)
		doc, version := fixture.addDoc(t, "越界输出.docx", docxMIME, []byte("escaped output body"))
		var escapedPath string
		converter := &previewFakeConverter{}
		converter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
			escapedPath = filepath.Join(filepath.Dir(outputDir), "escaped-output.pdf")
			return escapedPath, os.WriteFile(escapedPath, previewFakePDFBytes(), 0o600)
		}
		preview, cacheDir := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))
		t.Cleanup(func() {
			if escapedPath != "" {
				_ = os.Remove(escapedPath)
			}
		})
		info, err := preview.Preview(ctx, doc.ID, previewActor)
		if !errors.Is(err, appdms.ErrPreviewFailed) || info == nil || info.Status != appdms.PreviewStatusFailed {
			t.Fatalf("expected ErrPreviewFailed for escaped output path: info=%+v err=%v", info, err)
		}
		requireNoPreviewCache(t, cacheDir, version.SHA256)
	})

	t.Run("symlink converter output is rejected", func(t *testing.T) {
		fixture := newPreviewFixture(t)
		doc, version := fixture.addDoc(t, "符号链接输出.docx", docxMIME, []byte("symlink output body"))
		targetDir := t.TempDir()
		target := filepath.Join(targetDir, "outside.pdf")
		if err := os.WriteFile(target, previewFakePDFBytes(), 0o600); err != nil {
			t.Fatalf("write outside pdf: %v", err)
		}
		converter := &previewFakeConverter{}
		converter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
			link := filepath.Join(outputDir, "input.pdf")
			if err := os.Symlink(target, link); err != nil {
				return "", err
			}
			return link, nil
		}
		preview, cacheDir := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))
		info, err := preview.Preview(ctx, doc.ID, previewActor)
		if !errors.Is(err, appdms.ErrPreviewFailed) || info == nil || info.Status != appdms.PreviewStatusFailed {
			t.Fatalf("expected ErrPreviewFailed for symlink output: info=%+v err=%v", info, err)
		}
		requireNoPreviewCache(t, cacheDir, version.SHA256)
	})
}

type previewAuthorizer struct {
	allow map[string]map[string]bool
	seen  []string
}

func (a *previewAuthorizer) Authorize(_ context.Context, principalID, action string) error {
	a.seen = append(a.seen, principalID+":"+action)
	if a.allow[principalID][action] {
		return nil
	}
	return domaindms.ErrForbidden
}

func TestPreviewAuthorizationAndMissingDocuments(t *testing.T) {
	ctx := context.Background()
	fixture := newPreviewFixture(t)
	doc, _ := fixture.addDoc(t, "权限方案.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte("auth body"))
	emptyDoc, err := fixture.docs.CreateDocument(ctx, appdms.CreateDocumentInput{
		Actor: previewActor, NodeID: fixture.nodeID, DocType: "需求规格说明书", Title: "暂无版本文档",
	})
	if err != nil {
		t.Fatalf("create empty document: %v", err)
	}
	auth := &previewAuthorizer{allow: map[string]map[string]bool{
		previewReaderActor: {appdms.ActionRead: true},
		previewOtherActor:  {appdms.ActionWrite: true},
	}}
	fixture.docs.SetAuthorizer(auth)
	converter := &previewFakeConverter{}
	preview, _ := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))

	info, err := preview.Preview(ctx, doc.ID, previewOtherActor)
	if !errors.Is(err, domaindms.ErrForbidden) || info != nil {
		t.Fatalf("write-only principal must be forbidden from preview: info=%+v err=%v", info, err)
	}
	if converter.callCount() != 0 {
		t.Fatalf("forbidden preview must not convert, calls=%d", converter.callCount())
	}
	info, err = preview.Preview(ctx, doc.ID, "")
	if !errors.Is(err, domaindms.ErrForbidden) || info != nil {
		t.Fatalf("empty principal must not bypass preview authorization: info=%+v err=%v", info, err)
	}

	info, err = preview.Preview(ctx, doc.ID, previewReaderActor)
	if err != nil {
		t.Fatalf("dms.read principal should preview: %v", err)
	}
	if info.Status != appdms.PreviewStatusReady {
		t.Fatalf("unexpected authorized preview info: %+v", info)
	}
	if converter.callCount() != 1 {
		t.Fatalf("authorized preview should convert once, calls=%d", converter.callCount())
	}

	info, err = preview.Preview(ctx, "missing-document", previewReaderActor)
	if !errors.Is(err, domaindms.ErrNotFound) || info != nil {
		t.Fatalf("missing document should return ErrNotFound: info=%+v err=%v", info, err)
	}
	info, err = preview.Preview(ctx, doc.ID, "unknown-principal")
	if !errors.Is(err, domaindms.ErrForbidden) || info != nil {
		t.Fatalf("unknown principal should be forbidden: info=%+v err=%v", info, err)
	}
	info, err = preview.Preview(ctx, emptyDoc.ID, previewReaderActor)
	if !errors.Is(err, domaindms.ErrNotFound) || info != nil {
		t.Fatalf("document without version should return ErrNotFound: info=%+v err=%v", info, err)
	}
	if converter.callCount() != 1 {
		t.Fatalf("rejected/missing previews must not convert, calls=%d", converter.callCount())
	}
	for _, seen := range auth.seen {
		if !strings.HasSuffix(seen, ":"+appdms.ActionRead) {
			t.Fatalf("preview checked unexpected action %q", seen)
		}
	}
}

func TestPreviewLeavesLockedAndFinalizedStateUntouched(t *testing.T) {
	ctx := context.Background()
	docxMIME := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	fixture := newPreviewFixture(t)
	converter := &previewFakeConverter{}
	preview, _ := newTestPreview(t, fixture.docs, appdms.WithPreviewConverter(converter))

	lockedDoc, _ := fixture.addDoc(t, "检出中文档.docx", docxMIME, []byte("locked body"))
	if _, err := fixture.docs.Lock(ctx, lockedDoc.ID, previewOtherActor); err != nil {
		t.Fatalf("lock document: %v", err)
	}
	beforeLocked, err := fixture.repo.GetDocument(ctx, lockedDoc.ID)
	if err != nil {
		t.Fatalf("get locked document before preview: %v", err)
	}
	if beforeLocked.LockedBy != previewOtherActor {
		t.Fatalf("expected lock held by other actor, got %+v", beforeLocked)
	}
	info, err := preview.Preview(ctx, lockedDoc.ID, previewActor)
	if err != nil || info.Status != appdms.PreviewStatusReady {
		t.Fatalf("locked document preview failed: info=%+v err=%v", info, err)
	}
	afterLocked, err := fixture.repo.GetDocument(ctx, lockedDoc.ID)
	if err != nil {
		t.Fatalf("get locked document after preview: %v", err)
	}
	if !reflect.DeepEqual(*beforeLocked, *afterLocked) {
		t.Fatalf("preview changed lock state:\nbefore=%+v\nafter=%+v", *beforeLocked, *afterLocked)
	}

	finalDoc, _ := fixture.addDoc(t, "已定稿文档.docx", docxMIME, []byte("finalized body"))
	if _, err := fixture.docs.Finalize(ctx, finalDoc.ID, previewOtherActor); err != nil {
		t.Fatalf("finalize document: %v", err)
	}
	beforeFinal, err := fixture.repo.GetDocument(ctx, finalDoc.ID)
	if err != nil {
		t.Fatalf("get finalized document before preview: %v", err)
	}
	if beforeFinal.State != domaindms.StateFinalized {
		t.Fatalf("expected finalized state, got %+v", beforeFinal)
	}
	info, err = preview.Preview(ctx, finalDoc.ID, previewActor)
	if err != nil || info.Status != appdms.PreviewStatusReady {
		t.Fatalf("finalized document preview failed: info=%+v err=%v", info, err)
	}
	afterFinal, err := fixture.repo.GetDocument(ctx, finalDoc.ID)
	if err != nil {
		t.Fatalf("get finalized document after preview: %v", err)
	}
	if !reflect.DeepEqual(*beforeFinal, *afterFinal) {
		t.Fatalf("preview changed finalized state:\nbefore=%+v\nafter=%+v", *beforeFinal, *afterFinal)
	}
}

func TestPreviewBoundsConcurrentConversionsWithDefaultSemaphore(t *testing.T) {
	ctx := context.Background()
	fixture := newPreviewFixture(t)
	docxMIME := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	docs := make([]*domaindms.Document, 3)
	for i := range docs {
		doc, _ := fixture.addDoc(t, "并发文档"+string(rune('A'+i))+".docx", docxMIME, []byte("distinct body "+string(rune('A'+i))))
		docs[i] = doc
	}

	started := make(chan string, len(docs))
	release := make(chan struct{})
	var mu sync.Mutex
	active, peak := 0, 0
	converter := &previewFakeConverter{}
	converter.fn = func(ctx context.Context, inputPath, outputDir string) (string, error) {
		mu.Lock()
		active++
		if active > peak {
			peak = active
		}
		mu.Unlock()
		started <- inputPath
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()
		select {
		case <-release:
			return previewWritePDF(outputDir, previewFakePDFBytes())
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	// 不显式传入并发选项，验证默认并发上限为 2。
	preview, _ := newTestPreview(t, fixture.docs,
		appdms.WithPreviewConverter(converter), appdms.WithPreviewTimeout(5*time.Second))

	type callResult struct {
		info *appdms.PreviewInfo
		err  error
	}
	results := make(chan callResult, len(docs))
	for _, doc := range docs {
		doc := doc
		go func() {
			info, err := preview.Preview(ctx, doc.ID, previewActor)
			results <- callResult{info: info, err: err}
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("expected two conversions to start, got %d", i)
		}
	}
	time.Sleep(150 * time.Millisecond)
	select {
	case <-started:
		t.Fatal("third conversion started while both semaphore slots were held")
	default:
	}
	mu.Lock()
	gotActive, gotPeak := active, peak
	mu.Unlock()
	if gotActive != 2 || gotPeak != 2 {
		t.Fatalf("expected active=2 and peak=2, got active=%d peak=%d", gotActive, gotPeak)
	}

	close(release)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("queued conversion did not start after a slot was released")
	}
	for i := 0; i < len(docs); i++ {
		select {
		case res := <-results:
			if res.err != nil || res.info == nil || res.info.Status != appdms.PreviewStatusReady {
				t.Fatalf("concurrent conversion %d failed: info=%+v err=%v", i, res.info, res.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("concurrent conversion %d did not finish", i)
		}
	}
	if converter.callCount() != len(docs) {
		t.Fatalf("expected one conversion per distinct document, calls=%d", converter.callCount())
	}
	mu.Lock()
	gotActive, gotPeak = active, peak
	mu.Unlock()
	if gotActive != 0 || gotPeak != 2 {
		t.Fatalf("unexpected final concurrency state: active=%d peak=%d", gotActive, gotPeak)
	}
}

func previewRelHasParentComponent(rel string) bool {
	for _, part := range strings.Split(filepath.Clean(rel), string(os.PathSeparator)) {
		if part == ".." {
			return true
		}
	}
	return false
}

func TestPreviewCacheNamespacesAreSanitizedAndVersioned(t *testing.T) {
	ctx := context.Background()
	fixture := newPreviewFixture(t)
	doc, version := fixture.addDoc(t, "命名空间方案.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte("namespace body"))

	cacheDir := filepath.Join(t.TempDir(), "previews")
	firstPDF := previewFakePDFBytes()
	secondPDF := []byte("%PDF-1.4\n% second converter version\n%%EOF\n")
	firstConverter := &previewFakeConverter{}
	// 版本标签包含路径分隔符和 ..；缓存目录必须是受控根目录内的单级目录名。
	first, _ := newTestPreview(t, fixture.docs,
		appdms.WithPreviewCacheDir(cacheDir),
		appdms.WithPreviewConverter(firstConverter),
		appdms.WithPreviewConverterVersion("../../v2 beta/.."))
	info, err := first.Preview(ctx, doc.ID, previewActor)
	if err != nil || info.Status != appdms.PreviewStatusReady || firstConverter.callCount() != 1 {
		t.Fatalf("first namespaced preview failed: info=%+v err=%v calls=%d", info, err, firstConverter.callCount())
	}

	var cachedPaths []string
	if err := filepath.WalkDir(cacheDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(cacheDir, path)
		if err != nil {
			return err
		}
		if filepath.IsAbs(rel) || previewRelHasParentComponent(rel) || strings.HasPrefix(filepath.Base(rel), ".") {
			t.Fatalf("preview cache escaped configured root: %q", rel)
		}
		if namespace := filepath.Dir(rel); strings.HasPrefix(namespace, ".") {
			t.Fatalf("preview cache namespace must be sanitized, got %q", namespace)
		}
		if strings.Count(rel, string(os.PathSeparator)) != 1 || filepath.Base(rel) != version.SHA256+".pdf" {
			t.Fatalf("preview cache must be directly under one sanitized namespace directory, got %q", rel)
		}
		cachedPaths = append(cachedPaths, path)
		return nil
	}); err != nil {
		t.Fatalf("walk preview cache: %v", err)
	}
	if len(cachedPaths) != 1 {
		t.Fatalf("expected exactly one cached pdf inside previews root, got %v", cachedPaths)
	}
	for _, escaped := range []string{
		filepath.Join(filepath.Dir(cacheDir), "v2 beta"),
		filepath.Join(filepath.Dir(filepath.Dir(cacheDir)), "v2 beta"),
		filepath.Join(cacheDir, "..", "..", "v2 beta"),
	} {
		if _, err := os.Stat(escaped); !os.IsNotExist(err) {
			t.Fatalf("version label escaped cache root to %q: stat err=%v", escaped, err)
		}
	}
	reader, openInfo, err := first.OpenPreview(ctx, doc.ID, previewActor)
	if err != nil || openInfo == nil || !openInfo.Cached {
		t.Fatalf("first namespace cache hit failed: info=%+v err=%v", openInfo, err)
	}
	if got := readPreviewStream(t, reader); !bytes.Equal(got, firstPDF) {
		t.Fatalf("unexpected first namespace pdf bytes: %q", got)
	}
	if firstConverter.callCount() != 1 {
		t.Fatalf("first namespace cache hit converted again: calls=%d", firstConverter.callCount())
	}

	// 转换器版本变化时同一源 sha256 不复用旧命名空间缓存。
	secondConverter := &previewFakeConverter{fn: func(ctx context.Context, inputPath, outputDir string) (string, error) {
		return previewWritePDF(outputDir, secondPDF)
	}}
	second, _ := newTestPreview(t, fixture.docs,
		appdms.WithPreviewCacheDir(cacheDir),
		appdms.WithPreviewConverter(secondConverter),
		appdms.WithPreviewConverterVersion("v3"))
	info, err = second.Preview(ctx, doc.ID, previewActor)
	if err != nil || info.Status != appdms.PreviewStatusReady || info.Cached || secondConverter.callCount() != 1 {
		t.Fatalf("new converter version should rebuild preview: info=%+v err=%v calls=%d", info, err, secondConverter.callCount())
	}
	reader, openInfo, err = second.OpenPreview(ctx, doc.ID, previewActor)
	if err != nil || openInfo == nil || !openInfo.Cached {
		t.Fatalf("second namespace cache open failed: info=%+v err=%v", openInfo, err)
	}
	if got := readPreviewStream(t, reader); !bytes.Equal(got, secondPDF) {
		t.Fatalf("second namespace returned wrong pdf bytes: %q", got)
	}

	// 旧版本仍只命中自己命名空间的缓存，不会被新版本覆盖或混用。
	reader, openInfo, err = first.OpenPreview(ctx, doc.ID, previewActor)
	if err != nil || openInfo == nil || !openInfo.Cached {
		t.Fatalf("original namespace should still hit its own cache: info=%+v err=%v", openInfo, err)
	}
	if got := readPreviewStream(t, reader); !bytes.Equal(got, firstPDF) {
		t.Fatalf("original namespace cache was polluted by new version: %q", got)
	}

	var secondWalk []string
	if err := filepath.WalkDir(cacheDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(cacheDir, path)
		if err != nil {
			return err
		}
		if filepath.IsAbs(rel) || previewRelHasParentComponent(rel) || strings.Count(rel, string(os.PathSeparator)) != 1 || filepath.Base(rel) != version.SHA256+".pdf" {
			t.Fatalf("unexpected preview cache layout: %q", rel)
		}
		secondWalk = append(secondWalk, rel)
		return nil
	}); err != nil {
		t.Fatalf("walk preview cache after second version: %v", err)
	}
	if len(secondWalk) != 2 {
		t.Fatalf("expected two isolated cached pdfs for two converter versions, got %v", secondWalk)
	}
	if secondConverter.callCount() != 1 || firstConverter.callCount() != 1 {
		t.Fatalf("unexpected converter calls across namespaces: first=%d second=%d", firstConverter.callCount(), secondConverter.callCount())
	}
}

func TestServiceEnablePreviewExposesPreviewInterface(t *testing.T) {
	ctx := context.Background()
	fixture := newPreviewFixture(t)
	converter := &previewFakeConverter{}
	cacheDir := filepath.Join(t.TempDir(), "previews")
	preview := fixture.docs.EnablePreview(
		appdms.WithPreviewConverter(converter),
		appdms.WithPreviewCacheDir(cacheDir),
	)
	if preview == nil {
		t.Fatal("EnablePreview returned nil")
	}
	doc, version := fixture.addDoc(t, "接线方案.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte("wiring body"))

	var svc interface {
		Preview(ctx context.Context, docID, principalID string) (*appdms.PreviewInfo, error)
		OpenPreview(ctx context.Context, docID, principalID string) (io.ReadCloser, *appdms.PreviewInfo, error)
	} = fixture.docs
	info, err := svc.Preview(ctx, doc.ID, previewActor)
	if err != nil || info.Status != appdms.PreviewStatusReady {
		t.Fatalf("*Service.Preview via registry failed: info=%+v err=%v", info, err)
	}
	reader, openInfo, err := svc.OpenPreview(ctx, doc.ID, previewActor)
	if err != nil {
		t.Fatalf("*Service.OpenPreview via registry failed: %v", err)
	}
	if openInfo == nil || !openInfo.Cached {
		t.Fatalf("expected cached result via configured registry, got %+v", openInfo)
	}
	if body := readPreviewStream(t, reader); !bytes.Equal(body, previewFakePDFBytes()) {
		t.Fatalf("unexpected stream bytes via registry: %q", body)
	}
	if converter.callCount() != 1 {
		t.Fatalf("expected single shared conversion via registry, calls=%d", converter.callCount())
	}
	if _, err := os.Stat(previewCachePath(cacheDir, version.SHA256)); err != nil {
		t.Fatalf("expected configured cache path to be used: %v", err)
	}
}

func writePreviewScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "soffice")
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("write fake converter script: %v", err)
	}
	return path
}

func TestCommandConverterUsesArgvFixedEnvironmentAndSafePaths(t *testing.T) {
	script := writePreviewScript(t, `#!/bin/sh
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd) || exit 1
: > "$script_dir/args.txt"
: > "$script_dir/env.txt"
outdir=""
expect_outdir=0
for arg in "$@"; do
  printf '%s\n' "$arg" >> "$script_dir/args.txt"
  if [ "$expect_outdir" = "1" ]; then
    outdir="$arg"
    expect_outdir=0
  fi
  if [ "$arg" = "--outdir" ]; then
    expect_outdir=1
  fi
done
env > "$script_dir/env.txt"
if [ -z "$outdir" ]; then
  exit 9
fi
printf '%%PDF-1.4\n%% fake soffice remote\n%%%%EOF\n' > "$outdir/input.pdf"
`)
	scriptDir := filepath.Dir(script)
	t.Setenv("METAWEAVE_PREVIEW_TEST_SECRET", "must-not-reach-converter")

	// 路径含空格、命令替换、引号和分号：转换为参数数组后不得被 shell 解释。
	weirdDir := filepath.Join(t.TempDir(), `space $(touch pwned); echo 'x' "q"`)
	if err := os.MkdirAll(weirdDir, 0o700); err != nil {
		t.Fatalf("mkdir weird input dir: %v", err)
	}
	inputPath := filepath.Join(weirdDir, "input.docx")
	if err := os.WriteFile(inputPath, []byte("office input"), 0o600); err != nil {
		t.Fatalf("write converter input: %v", err)
	}
	outputDir := t.TempDir()
	converter := appdms.NewCommandConverter(script)
	outputPath, err := converter.Convert(context.Background(), inputPath, outputDir)
	if err != nil {
		t.Fatalf("CommandConverter.Convert: %v", err)
	}
	if outputPath != filepath.Join(outputDir, "input.pdf") {
		t.Fatalf("unexpected converter output path %q", outputPath)
	}
	pdf, err := os.ReadFile(outputPath)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatalf("fake converter output missing or invalid PDF: bytes=%q err=%v", pdf, err)
	}
	argsRaw, err := os.ReadFile(filepath.Join(scriptDir, "args.txt"))
	if err != nil {
		t.Fatalf("read captured args: %v", err)
	}
	gotArgs := strings.Split(strings.TrimSuffix(string(argsRaw), "\n"), "\n")
	wantArgs := []string{
		"--headless", "--nologo", "--nodefault", "--nofirststartwizard", "--norestore",
		"--convert-to", "pdf", "--outdir", outputDir, inputPath,
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("unexpected argv:\n got=%#v\nwant=%#v", gotArgs, wantArgs)
	}
	for _, dir := range []string{outputDir, scriptDir} {
		if _, err := os.Stat(filepath.Join(dir, "pwned")); !os.IsNotExist(err) {
			t.Fatalf("shell metacharacters in input path were interpreted (stat err=%v, dir=%s)", err, dir)
		}
	}
	envRaw, err := os.ReadFile(filepath.Join(scriptDir, "env.txt"))
	if err != nil {
		t.Fatalf("read captured environment: %v", err)
	}
	envText := string(envRaw)
	if strings.Contains(envText, "METAWEAVE_PREVIEW_TEST_SECRET") || strings.Contains(envText, "must-not-reach-converter") {
		t.Fatalf("service environment leaked to converter: %s", envText)
	}
	for _, want := range []string{
		"PATH=/usr/local/bin:/usr/bin:/bin\n",
		"HOME=" + outputDir + "\n",
		"TMPDIR=" + outputDir + "\n",
		"LANG=C.UTF-8\n",
		"LC_ALL=C.UTF-8\n",
	} {
		if !strings.Contains("\n"+envText+"\n", "\n"+want) {
			t.Fatalf("converter environment missing %q:\n%s", strings.TrimSuffix(want, "\n"), envText)
		}
	}
}

func TestCommandConverterMissingNonexecTimeoutAndStderrLimit(t *testing.T) {
	inputPath := filepath.Join(t.TempDir(), "input.docx")
	if err := os.WriteFile(inputPath, []byte("input"), 0o600); err != nil {
		t.Fatalf("write dummy input: %v", err)
	}

	t.Run("missing executable", func(t *testing.T) {
		converter := appdms.NewCommandConverter(filepath.Join(t.TempDir(), "missing-soffice"))
		_, err := converter.Convert(context.Background(), inputPath, t.TempDir())
		if !errors.Is(err, appdms.ErrPreviewUnavailable) {
			t.Fatalf("expected ErrPreviewUnavailable for missing command, got %v", err)
		}
	})

	t.Run("non executable file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "soffice")
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
			t.Fatalf("write non-executable script: %v", err)
		}
		converter := appdms.NewCommandConverter(path)
		_, err := converter.Convert(context.Background(), inputPath, t.TempDir())
		if !errors.Is(err, appdms.ErrPreviewUnavailable) {
			t.Fatalf("expected ErrPreviewUnavailable for non-executable command, got %v", err)
		}
	})

	t.Run("context timeout kills converter", func(t *testing.T) {
		script := writePreviewScript(t, "#!/bin/sh\nexec sleep 10\n")
		converter := appdms.NewCommandConverter(script)
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := converter.Convert(ctx, inputPath, t.TempDir())
		elapsed := time.Since(start)
		if !errors.Is(err, appdms.ErrPreviewUnavailable) {
			t.Fatalf("expected ErrPreviewUnavailable on timeout, got %v", err)
		}
		if elapsed > 3*time.Second {
			t.Fatalf("converter process was not killed promptly: elapsed=%v", elapsed)
		}
	})

	t.Run("failure captures bounded stderr", func(t *testing.T) {
		script := writePreviewScript(t, `#!/bin/sh
i=0
while [ "$i" -lt 2000 ]; do
  printf '0123456789ABCDEF' >&2
  i=$((i + 1))
done
printf 'TAIL_MARKER' >&2
exit 7
`)
		converter := appdms.NewCommandConverter(script)
		_, err := converter.Convert(context.Background(), inputPath, t.TempDir())
		if !errors.Is(err, appdms.ErrPreviewFailed) {
			t.Fatalf("expected ErrPreviewFailed for non-zero exit, got %v", err)
		}
		if !strings.Contains(err.Error(), "stderr: 0123456789") {
			t.Fatalf("stderr detail missing from converter error: %v", err)
		}
		if strings.Contains(err.Error(), "TAIL_MARKER") {
			t.Fatalf("stderr was not bounded: %v", err)
		}
		if len(err.Error()) > 900 {
			t.Fatalf("converter error too large (%d bytes): %v", len(err.Error()), err)
		}
	})
}
