package dms

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/dms"
)

// 在线预览稳定错误；HTTP 层据此映射 415/413/503/500。
var (
	// ErrPreviewUnsupported 表示文档格式不在只读预览支持范围内。
	ErrPreviewUnsupported = errors.New("dms preview format unsupported")
	// ErrPreviewUnavailable 表示转换器缺失、不可执行、超时或被取消。
	ErrPreviewUnavailable = errors.New("dms preview converter unavailable")
	// ErrPreviewTooLarge 表示转换器输出超过大小上限。
	ErrPreviewTooLarge = errors.New("dms preview output too large")
	// ErrPreviewFailed 表示源文件校验或转换过程失败。
	ErrPreviewFailed = errors.New("dms preview conversion failed")
)

// 预览默认参数；命令路径可由 Option 注入。
const (
	// DefaultPreviewCommand 是部署环境 LibreOffice headless 的默认命令路径。
	DefaultPreviewCommand = "/usr/bin/soffice"

	defaultPreviewTimeout         = 30 * time.Second
	defaultPreviewMaxOutputBytes  = int64(64 << 20)
	defaultPreviewMaxConcurrency  = 2
	defaultPreviewConverterVer    = "v1"
	maxPreviewConverterVerRunes   = 64
	previewCacheNamespaceFallback = "v1"
)

// 预览状态与目标格式。
const (
	PreviewStatusReady       = "ready"
	PreviewStatusUnsupported = "unsupported"
	PreviewStatusFailed      = "failed"
	PreviewFormatPDF         = "pdf"
)

// PreviewInfo 描述文档当前版本在线预览的元数据。
type PreviewInfo struct {
	DocumentID string `json:"documentId"`
	VersionNo  int    `json:"versionNo"`
	SHA256     string `json:"sha256"`
	Status     string `json:"status"`
	Format     string `json:"format"`
	Filename   string `json:"filename"`
	Size       int64  `json:"size"`
	Cached     bool   `json:"cached"`
	Reason     string `json:"reason,omitempty"`
}

// PreviewConverter 把临时目录内的单个输入文件转换为 PDF。
// 实现不得拼接 shell 字符串；CommandConverter 使用 exec.CommandContext 参数数组。
type PreviewConverter interface {
	// Convert 读取 inputPath，在 outputDir 内生成 PDF，并返回输出文件路径。
	Convert(ctx context.Context, inputPath, outputDir string) (string, error)
}

// CommandConverter 通过内网 LibreOffice headless 进程转换文档。
type CommandConverter struct {
	// Command 是 soffice/libreoffice 可执行文件路径，默认 DefaultPreviewCommand。
	Command string
}

// NewCommandConverter 创建命令行转换器；command 为空时使用 DefaultPreviewCommand。
func NewCommandConverter(command string) *CommandConverter {
	command = strings.TrimSpace(command)
	if command == "" {
		command = DefaultPreviewCommand
	}
	return &CommandConverter{Command: command}
}

// Convert 以固定参数数组执行转换，不经过 shell。
func (c *CommandConverter) Convert(ctx context.Context, inputPath, outputDir string) (string, error) {
	command := DefaultPreviewCommand
	if c != nil && strings.TrimSpace(c.Command) != "" {
		command = strings.TrimSpace(c.Command)
	}
	stat, err := os.Stat(command)
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("%w: converter command %q is not executable", ErrPreviewUnavailable, command)
	}

	args := []string{
		"--headless",
		"--nologo",
		"--nodefault",
		"--nofirststartwizard",
		"--norestore",
		"--convert-to", "pdf",
		"--outdir", outputDir,
		inputPath,
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = outputDir
	// 不继承服务进程的完整环境：PATH 固定，HOME/TMPDIR 指向私有临时目录。
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + outputDir,
		"TMPDIR=" + outputDir,
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
	}
	stdout := &previewLimitedBuffer{limit: 4 << 10}
	stderr := &previewLimitedBuffer{limit: 8 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second

	runErr := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", fmt.Errorf("%w: %v", ErrPreviewUnavailable, ctxErr)
	}
	if runErr != nil {
		if errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, os.ErrNotExist) {
			return "", fmt.Errorf("%w: converter unavailable: %v", ErrPreviewUnavailable, runErr)
		}
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 512 {
			detail = detail[:512]
		}
		return "", fmt.Errorf("%w: converter exited: %v (stderr: %s)", ErrPreviewFailed, runErr, detail)
	}

	outputPath := filepath.Join(outputDir, "input.pdf")
	fi, err := os.Lstat(outputPath)
	if err != nil || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%w: converter did not produce expected pdf", ErrPreviewFailed)
	}
	return outputPath, nil
}

// previewLimitedBuffer 最多保留 limit 字节，其余输出静默丢弃，避免子进程输出撑爆内存。
type previewLimitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *previewLimitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if remaining := b.limit - b.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			b.buf.Write(p[:remaining])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *previewLimitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// PreviewOption 配置 PreviewService。
type PreviewOption func(*PreviewService)

// WithPreviewConverter 注入转换器（测试或定制 LibreOffice 包装脚本）。
func WithPreviewConverter(converter PreviewConverter) PreviewOption {
	return func(s *PreviewService) {
		if converter != nil {
			s.converter = converter
		}
	}
}

// WithPreviewCommand 使用指定可执行文件创建 CommandConverter。
func WithPreviewCommand(command string) PreviewOption {
	return func(s *PreviewService) {
		s.converter = NewCommandConverter(command)
	}
}

// WithPreviewCacheDir 设置受控预览缓存根目录；实际文件位于 <dir>/<converterVersion>/<sha256>.pdf。
func WithPreviewCacheDir(dir string) PreviewOption {
	return func(s *PreviewService) {
		if trimmed := strings.TrimSpace(dir); trimmed != "" {
			s.cacheDir = trimmed
		}
	}
}

// WithPreviewTimeout 设置单次转换（含排队）的超时；<=0 忽略。
func WithPreviewTimeout(timeout time.Duration) PreviewOption {
	return func(s *PreviewService) {
		if timeout > 0 {
			s.timeout = timeout
		}
	}
}

// WithPreviewMaxOutputBytes 设置转换结果大小上限；<=0 忽略。
func WithPreviewMaxOutputBytes(limit int64) PreviewOption {
	return func(s *PreviewService) {
		if limit > 0 {
			s.maxOutputBytes = limit
		}
	}
}

// WithPreviewMaxConcurrency 设置同时运行的转换器数量；<=0 忽略。
func WithPreviewMaxConcurrency(n int) PreviewOption {
	return func(s *PreviewService) {
		if n > 0 {
			s.maxConcurrency = n
		}
	}
}

// WithPreviewConverterVersion 设置转换器版本标签，用于缓存失效（升级 LibreOffice 后修改）。
func WithPreviewConverterVersion(version string) PreviewOption {
	return func(s *PreviewService) {
		s.converterVersion = version
	}
}

// PreviewService 提供文档当前版本的只读 PDF 预览。
// 它只读取 DMS 文档/版本与 blob，不修改版本、锁、定稿状态或审计。
type PreviewService struct {
	docs             *Service
	converter        PreviewConverter
	cacheDir         string
	converterVersion string
	timeout          time.Duration
	maxOutputBytes   int64
	maxConcurrency   int
	sem              chan struct{}

	mu       sync.Mutex
	inflight map[string]*previewInflight
}

type previewInflight struct {
	done chan struct{}
	info *PreviewInfo
	err  error
}

// NewPreviewService 创建预览服务。默认转换器为 /usr/bin/soffice，
// 缓存目录为 <blobRoot>/previews，超时 30s，输出上限 64 MiB，并发 2。
func NewPreviewService(docs *Service, opts ...PreviewOption) *PreviewService {
	cacheDir := ""
	if docs != nil && docs.blobs != nil {
		cacheDir = filepath.Join(docs.blobs.Root(), "previews")
	}
	s := &PreviewService{
		docs:             docs,
		converter:        NewCommandConverter(DefaultPreviewCommand),
		cacheDir:         cacheDir,
		converterVersion: defaultPreviewConverterVer,
		timeout:          defaultPreviewTimeout,
		maxOutputBytes:   defaultPreviewMaxOutputBytes,
		maxConcurrency:   defaultPreviewMaxConcurrency,
		inflight:         make(map[string]*previewInflight),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.converter == nil {
		s.converter = NewCommandConverter(DefaultPreviewCommand)
	}
	if s.timeout <= 0 {
		s.timeout = defaultPreviewTimeout
	}
	if s.maxOutputBytes <= 0 {
		s.maxOutputBytes = defaultPreviewMaxOutputBytes
	}
	if s.maxConcurrency <= 0 {
		s.maxConcurrency = defaultPreviewMaxConcurrency
	}
	if s.cacheDir != "" {
		if abs, err := filepath.Abs(s.cacheDir); err == nil {
			s.cacheDir = abs
		} else {
			s.cacheDir = filepath.Clean(s.cacheDir)
		}
	}
	s.sem = make(chan struct{}, s.maxConcurrency)
	return s
}

// previewServiceRegistry 让已有 *Service 也可直接满足 HTTP 预览接口，
// 同时保留 NewPreviewService 的显式独立构造方式；不在 Service 结构体上加字段。
var previewServiceRegistry sync.Map // map[*Service]*PreviewService

// EnablePreview 为当前 DMS 服务注册显式配置的预览服务并将其返回。
func (s *Service) EnablePreview(opts ...PreviewOption) *PreviewService {
	preview := NewPreviewService(s, opts...)
	if s != nil {
		previewServiceRegistry.Store(s, preview)
	}
	return preview
}

func previewServiceFor(s *Service) *PreviewService {
	if s == nil {
		return NewPreviewService(nil)
	}
	if existing, ok := previewServiceRegistry.Load(s); ok {
		if preview, ok := existing.(*PreviewService); ok && preview != nil {
			return preview
		}
	}
	preview := NewPreviewService(s)
	actual, _ := previewServiceRegistry.LoadOrStore(s, preview)
	if loaded, ok := actual.(*PreviewService); ok && loaded != nil {
		return loaded
	}
	return preview
}

// Preview 在 *Service 上提供预览元数据入口；未显式 EnablePreview 时按默认参数懒初始化。
func (s *Service) Preview(ctx context.Context, docID, principalID string) (*PreviewInfo, error) {
	return previewServiceFor(s).Preview(ctx, docID, principalID)
}

// OpenPreview 在 *Service 上提供预览 PDF 流入口；未显式 EnablePreview 时按默认参数懒初始化。
func (s *Service) OpenPreview(ctx context.Context, docID, principalID string) (io.ReadCloser, *PreviewInfo, error) {
	return previewServiceFor(s).OpenPreview(ctx, docID, principalID)
}

// Preview 确认当前版本有可读预览并返回元数据；不支持的格式返回 ErrPreviewUnsupported 与 status=unsupported。
func (s *PreviewService) Preview(ctx context.Context, docID, principalID string) (*PreviewInfo, error) {
	info, _, err := s.resolvePreview(ctx, docID, principalID)
	return info, err
}

// OpenPreview 确认当前版本有可读预览并返回 PDF 流；调用方负责 Close。
func (s *PreviewService) OpenPreview(ctx context.Context, docID, principalID string) (io.ReadCloser, *PreviewInfo, error) {
	info, target, err := s.resolvePreview(ctx, docID, principalID)
	if err != nil {
		return nil, info, err
	}
	if target.native {
		reader, openErr := s.docs.blobs.Open(target.version.StorageKey)
		if openErr != nil {
			return nil, info, fmt.Errorf("%w: open source pdf: %v", ErrPreviewFailed, openErr)
		}
		return reader, info, nil
	}
	reader, openErr := os.Open(target.cachePath)
	if openErr != nil {
		return nil, info, fmt.Errorf("%w: open cached preview: %v", ErrPreviewFailed, openErr)
	}
	return reader, info, nil
}

type previewKind int

const (
	previewKindUnsupported previewKind = iota
	previewKindNativePDF
	previewKindConvertible
)

type previewTarget struct {
	info      *PreviewInfo
	version   *domain.Version
	native    bool
	cachePath string
}

func (s *PreviewService) resolvePreview(ctx context.Context, docID, principalID string) (*PreviewInfo, *previewTarget, error) {
	if s == nil || s.docs == nil {
		return nil, nil, fmt.Errorf("%w: preview service is not configured", ErrPreviewFailed)
	}
	// 预览端点必须携带主体；避免绕过 Service.authorize 对空主体的既有兼容行为。
	if strings.TrimSpace(principalID) == "" {
		return nil, nil, fmt.Errorf("%w: preview requires an authenticated principal", domain.ErrForbidden)
	}
	// GetDocument 复用 dms.read 授权与文档存在性校验。
	doc, err := s.docs.GetDocument(ctx, docID, principalID)
	if err != nil {
		return nil, nil, err
	}
	if doc.CurrentVersion < 1 {
		return nil, nil, fmt.Errorf("%w: 文档还没有可预览的版本", domain.ErrNotFound)
	}
	version, err := s.docs.repo.GetVersion(ctx, doc.ID, doc.CurrentVersion)
	if err != nil {
		return nil, nil, err
	}

	ext, kind := detectPreviewFormat(version.Filename, version.ContentType)
	switch kind {
	case previewKindNativePDF:
		info := &PreviewInfo{
			DocumentID: version.DocumentID,
			VersionNo:  version.VersionNo,
			SHA256:     strings.ToLower(strings.TrimSpace(version.SHA256)),
			Status:     PreviewStatusReady,
			Format:     PreviewFormatPDF,
			Filename:   previewFilename(version.Filename),
			Size:       version.Size,
			Cached:     false,
		}
		return info, &previewTarget{info: info, version: version, native: true}, nil
	case previewKindConvertible:
		info := previewBaseInfo(version)
		sha := strings.ToLower(strings.TrimSpace(version.SHA256))
		if !isSHA256Hex(sha) {
			info.Reason = "源文件摘要不合法"
			return info, nil, fmt.Errorf("%w: invalid source sha256", ErrPreviewFailed)
		}
		if s.cacheDir == "" {
			info.Reason = "预览缓存目录未配置"
			return info, nil, fmt.Errorf("%w: preview cache directory is not configured", ErrPreviewFailed)
		}
		sha = strings.ToLower(sha)
		cachePath := filepath.Join(s.cacheDir, sanitizePreviewVersion(s.converterVersion), sha+".pdf")
		if cached, ok := s.cachedPreview(cachePath, version, sha); ok {
			return cached, &previewTarget{info: cached, version: version, cachePath: cachePath}, nil
		}
		converted, convErr := s.runConversion(ctx, version, ext, cachePath)
		if convErr != nil {
			return converted, nil, convErr
		}
		return converted, &previewTarget{info: converted, version: version, cachePath: cachePath}, nil
	default:
		info := &PreviewInfo{
			DocumentID: version.DocumentID,
			VersionNo:  version.VersionNo,
			SHA256:     strings.ToLower(strings.TrimSpace(version.SHA256)),
			Status:     PreviewStatusUnsupported,
			Format:     PreviewFormatPDF,
			Filename:   "",
			Size:       0,
			Cached:     false,
			Reason:     "仅支持 Office 文档（docx/xlsx/pptx/odt/ods/odp/doc/xls/ppt/rtf）与 PDF 在线预览",
		}
		return info, nil, ErrPreviewUnsupported
	}
}

func previewBaseInfo(version *domain.Version) *PreviewInfo {
	return &PreviewInfo{
		DocumentID: version.DocumentID,
		VersionNo:  version.VersionNo,
		SHA256:     strings.ToLower(strings.TrimSpace(version.SHA256)),
		Status:     PreviewStatusFailed,
		Format:     PreviewFormatPDF,
		Filename:   previewFilename(version.Filename),
		Size:       0,
		Cached:     false,
	}
}

// detectPreviewFormat 先按扩展名、空扩展名时按 contentType 判定支持格式。
func detectPreviewFormat(filename, contentType string) (string, previewKind) {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" {
		ext = previewExtensionForContentType(contentType)
	}
	switch ext {
	case ".pdf":
		return ext, previewKindNativePDF
	case ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp", ".doc", ".xls", ".ppt", ".rtf":
		return ext, previewKindConvertible
	default:
		return "", previewKindUnsupported
	}
}

func previewExtensionForContentType(contentType string) string {
	raw := strings.TrimSpace(contentType)
	if raw == "" {
		return ""
	}
	mediaType := ""
	if parsed, _, err := mime.ParseMediaType(raw); err == nil {
		mediaType = parsed
	} else {
		mediaType = strings.TrimSpace(strings.SplitN(raw, ";", 2)[0])
	}
	switch strings.ToLower(mediaType) {
	case "application/pdf":
		return ".pdf"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return ".docx"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return ".xlsx"
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return ".pptx"
	case "application/vnd.oasis.opendocument.text":
		return ".odt"
	case "application/vnd.oasis.opendocument.spreadsheet":
		return ".ods"
	case "application/vnd.oasis.opendocument.presentation":
		return ".odp"
	case "application/msword":
		return ".doc"
	case "application/vnd.ms-excel":
		return ".xls"
	case "application/vnd.ms-powerpoint":
		return ".ppt"
	case "application/rtf", "text/rtf":
		return ".rtf"
	default:
		return ""
	}
}

func (s *PreviewService) cachedPreview(cachePath string, version *domain.Version, sha string) (*PreviewInfo, bool) {
	fi, err := os.Lstat(cachePath)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > s.maxOutputBytes {
		return nil, false
	}
	if err := ensurePDFMagic(cachePath); err != nil {
		return nil, false
	}
	info := previewBaseInfo(version)
	info.Status = PreviewStatusReady
	info.Size = fi.Size()
	info.Cached = true
	info.SHA256 = sha
	return info, true
}

func (s *PreviewService) runConversion(ctx context.Context, version *domain.Version, ext, cachePath string) (*PreviewInfo, error) {
	s.mu.Lock()
	if call, ok := s.inflight[cachePath]; ok {
		s.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return call.info, call.err
			}
			shared := *call.info
			shared.Cached = true
			return &shared, nil
		case <-ctx.Done():
			failed := previewBaseInfo(version)
			failed.Reason = "预览转换排队超时或已取消"
			return failed, fmt.Errorf("%w: %v", ErrPreviewUnavailable, ctx.Err())
		}
	}
	call := &previewInflight{done: make(chan struct{})}
	s.inflight[cachePath] = call
	s.mu.Unlock()

	info, err := s.convertToCache(ctx, version, ext, cachePath)
	call.info, call.err = info, err
	s.mu.Lock()
	delete(s.inflight, cachePath)
	s.mu.Unlock()
	close(call.done)
	if err != nil {
		return info, err
	}
	return info, nil
}

func (s *PreviewService) convertToCache(parent context.Context, version *domain.Version, ext, cachePath string) (*PreviewInfo, error) {
	failed := previewBaseInfo(version)
	sha := failed.SHA256
	ctx, cancel := context.WithTimeout(parent, s.timeout)
	defer cancel()

	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		failed.Reason = "预览转换排队超时或已取消"
		return failed, fmt.Errorf("%w: %v", ErrPreviewUnavailable, ctx.Err())
	}

	// 排队或单飞去重期间可能已有其他转换完成。
	if cached, ok := s.cachedPreview(cachePath, version, sha); ok {
		return cached, nil
	}
	if err := ensurePrivateDir(s.cacheDir); err != nil {
		failed.Reason = "预览缓存目录不可用"
		return failed, fmt.Errorf("%w: prepare preview cache: %v", ErrPreviewFailed, err)
	}
	if err := ensurePrivateDir(filepath.Dir(cachePath)); err != nil {
		failed.Reason = "预览缓存目录不可用"
		return failed, fmt.Errorf("%w: prepare preview cache: %v", ErrPreviewFailed, err)
	}
	tempDir, err := os.MkdirTemp(s.cacheDir, ".convert-*")
	if err != nil {
		failed.Reason = "预览临时目录不可用"
		return failed, fmt.Errorf("%w: create preview temp dir: %v", ErrPreviewFailed, err)
	}
	_ = os.Chmod(tempDir, 0o700)
	defer os.RemoveAll(tempDir)

	// 输入文件名固定为 input.<allowlisted ext>，不携带用户可控字符串。
	inputPath := filepath.Join(tempDir, "input"+ext)
	if err := s.copySourceToFile(version, inputPath); err != nil {
		failed.Reason = "源文档读取或摘要校验失败"
		return failed, fmt.Errorf("%w: %v", ErrPreviewFailed, err)
	}
	if err := ctx.Err(); err != nil {
		failed.Reason = "预览转换服务不可用或超时"
		return failed, fmt.Errorf("%w: %v", ErrPreviewUnavailable, err)
	}

	outputPath, err := s.converter.Convert(ctx, inputPath, tempDir)
	if err != nil {
		switch {
		case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, ErrPreviewUnavailable):
			failed.Reason = "预览转换服务不可用或超时"
			if errors.Is(err, ErrPreviewUnavailable) {
				return failed, err
			}
			return failed, fmt.Errorf("%w: %v", ErrPreviewUnavailable, err)
		case errors.Is(err, ErrPreviewTooLarge):
			failed.Reason = "预览转换结果超过大小上限"
			return failed, err
		default:
			failed.Reason = "文档转换失败"
			if errors.Is(err, ErrPreviewFailed) {
				return failed, err
			}
			return failed, fmt.Errorf("%w: %v", ErrPreviewFailed, err)
		}
	}
	if err := ctx.Err(); err != nil {
		failed.Reason = "预览转换服务不可用或超时"
		return failed, fmt.Errorf("%w: %v", ErrPreviewUnavailable, err)
	}

	cleanOut := filepath.Clean(outputPath)
	rel, relErr := filepath.Rel(tempDir, cleanOut)
	if relErr != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		failed.Reason = "转换器输出路径不合法"
		return failed, fmt.Errorf("%w: converter output is outside the temporary directory", ErrPreviewFailed)
	}
	fi, err := os.Lstat(cleanOut)
	if err != nil {
		failed.Reason = "转换器未生成输出文件"
		return failed, fmt.Errorf("%w: stat converter output: %v", ErrPreviewFailed, err)
	}
	if !fi.Mode().IsRegular() {
		failed.Reason = "转换器输出不是普通文件"
		return failed, fmt.Errorf("%w: converter output is not a regular file", ErrPreviewFailed)
	}
	if fi.Size() <= 0 {
		failed.Reason = "转换器生成的文件为空"
		return failed, fmt.Errorf("%w: converter output is empty", ErrPreviewFailed)
	}
	if fi.Size() > s.maxOutputBytes {
		failed.Reason = fmt.Sprintf("预览转换结果超过 %d 字节上限", s.maxOutputBytes)
		return failed, fmt.Errorf("%w: preview output %d exceeds limit %d", ErrPreviewTooLarge, fi.Size(), s.maxOutputBytes)
	}
	if err := ensurePDFMagic(cleanOut); err != nil {
		failed.Reason = "转换器输出不是有效 PDF"
		return failed, fmt.Errorf("%w: %v", ErrPreviewFailed, err)
	}
	// 转换完成后再次校验源 blob 摘要，确保转换期间源内容未变化。
	if err := s.verifySourceSHA(version.StorageKey, sha); err != nil {
		failed.Reason = "源文档在转换期间发生变化"
		return failed, fmt.Errorf("%w: %v", ErrPreviewFailed, err)
	}
	if err := ctx.Err(); err != nil {
		failed.Reason = "预览转换服务不可用或超时"
		return failed, fmt.Errorf("%w: %v", ErrPreviewUnavailable, err)
	}
	if err := os.Chmod(cleanOut, 0o600); err != nil {
		failed.Reason = "预览缓存写入失败"
		return failed, fmt.Errorf("%w: chmod preview output: %v", ErrPreviewFailed, err)
	}
	if err := syncPreviewFile(cleanOut); err != nil {
		failed.Reason = "预览缓存写入失败"
		return failed, fmt.Errorf("%w: sync preview output: %v", ErrPreviewFailed, err)
	}
	if err := os.Rename(cleanOut, cachePath); err != nil {
		failed.Reason = "预览缓存写入失败"
		return failed, fmt.Errorf("%w: commit preview cache: %v", ErrPreviewFailed, err)
	}

	info := previewBaseInfo(version)
	info.Status = PreviewStatusReady
	info.Size = fi.Size()
	info.Cached = false
	info.SHA256 = sha
	info.Reason = ""
	return info, nil
}

func (s *PreviewService) copySourceToFile(version *domain.Version, inputPath string) error {
	src, err := s.docs.blobs.Open(version.StorageKey)
	if err != nil {
		return fmt.Errorf("open source blob: %w", err)
	}
	defer src.Close()
	dst, err := os.OpenFile(inputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create preview input: %w", err)
	}
	hasher := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(dst, hasher), src)
	closeErr := dst.Close()
	if copyErr != nil {
		return fmt.Errorf("copy source blob: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close preview input: %w", closeErr)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	want := strings.ToLower(strings.TrimSpace(version.SHA256))
	if actual != want {
		return fmt.Errorf("source sha256 mismatch before conversion")
	}
	return nil
}

func (s *PreviewService) verifySourceSHA(storageKey, want string) error {
	src, err := s.docs.blobs.Open(storageKey)
	if err != nil {
		return fmt.Errorf("open source blob after conversion: %w", err)
	}
	defer src.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, src); err != nil {
		return fmt.Errorf("hash source blob after conversion: %w", err)
	}
	if actual := hex.EncodeToString(hasher.Sum(nil)); actual != want {
		return fmt.Errorf("source sha256 mismatch after conversion")
	}
	return nil
}

func ensurePDFMagic(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open pdf output: %w", err)
	}
	defer f.Close()
	header := make([]byte, 5)
	if _, err := io.ReadFull(f, header); err != nil {
		return fmt.Errorf("read pdf header: %w", err)
	}
	if string(header) != "%PDF-" {
		return errors.New("output is not a PDF")
	}
	return nil
}

func syncPreviewFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

func isSHA256Hex(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func sanitizePreviewVersion(version string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return previewCacheNamespaceFallback
	}
	var out strings.Builder
	count := 0
	for _, r := range version {
		if count >= maxPreviewConverterVerRunes {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			out.WriteRune(r)
		} else {
			out.WriteByte('_')
		}
		count++
	}
	cleaned := strings.Trim(out.String(), ".")
	if cleaned == "" {
		return previewCacheNamespaceFallback
	}
	return cleaned
}

// previewFilename 返回用于预览输出的安全文件名（固定 .pdf 后缀）。
func previewFilename(name string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	if base == "" || base == "." || base == ".." || base == "/" {
		base = "document"
	}
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, base)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" || stem == "." || stem == ".." {
		stem = "document"
	}
	return stem + ".pdf"
}

type previewer interface {
	Preview(ctx context.Context, docID, principalID string) (*PreviewInfo, error)
	OpenPreview(ctx context.Context, docID, principalID string) (io.ReadCloser, *PreviewInfo, error)
}

var (
	_ previewer = (*PreviewService)(nil)
	_ previewer = (*Service)(nil)
)
