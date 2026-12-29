package v1

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	appregistry "github.com/huzibaile/metaweave/internal/app/registry"
	domain "github.com/huzibaile/metaweave/internal/domain/registry"
)

// RegistryService 是私有包仓库 HTTP 适配器所需的应用服务能力（DEF-046）。
// 具体由 *appregistry.Service 实现。注册/吊销信任 key 属于运维能力，不经用户
// HTTP API 暴露；它们由构造选项或内部服务方法管理。
type RegistryService interface {
	Publish(ctx context.Context, actor string, req appregistry.PublishRequest) (*domain.Artifact, bool, error)
	GetManifest(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error)
	GetArchive(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error)
	ListPackages(ctx context.Context, actor string, filter domain.ListFilter) (*domain.PackageList, error)
	ListVersions(ctx context.Context, actor, namespace, name string, filter domain.ListFilter) (*domain.VersionList, error)
	Yank(ctx context.Context, actor, namespace, name, version, reason string) (*domain.Artifact, error)
	Unyank(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error)
}

const (
	// 请求体硬上限包含硬上限 archive 的 base64 膨胀、最大 manifest、JSON envelope。
	registryYankBodyBytes int64 = 4 << 10
	registryPushBodyBytes int64 = (domain.HardMaxArchiveBytes+2)/3*4 + domain.HardMaxManifestBytes + (256 << 10)
)

// registerRegistryRoutes 在 v1 内部 mux 上注册私有包仓库端点。外部 /api/v1
// 前缀由上层 httpapi 的 StripPrefix 挂载；本方法不修改 Handler 结构体。
// 必须在 NewHandler 完成认证包装前调用；svc 为 nil 时不注册任何端点。
func (h *Handler) registerRegistryRoutes(svc RegistryService) {
	if svc == nil || h == nil || h.router == nil {
		return
	}
	rh := &registryHTTP{svc: svc}
	h.router.HandleFunc("GET /registry/packages", rh.listPackages)
	h.router.HandleFunc("GET /registry/packages/{namespace}/{name}", rh.listVersions)
	h.router.HandleFunc("GET /registry/packages/{namespace}/{name}/{version}", rh.getManifest)
	h.router.HandleFunc("GET /registry/packages/{namespace}/{name}/{version}/archive", rh.getArchive)
	h.router.HandleFunc("POST /registry/packages", rh.publish)
	h.router.HandleFunc("POST /registry/packages/{namespace}/{name}/{version}/yank", rh.yank)
	h.router.HandleFunc("POST /registry/packages/{namespace}/{name}/{version}/unyank", rh.unyank)
}

type registryHTTP struct {
	svc RegistryService
}

// registryActor 要求一个已认证主体。Bearer 认证中间件会先拦截未认证请求；在
// 开发模式（无 authenticator）下 X-Actor-ID 回退仍须是主体 UUID。Authorizer 的
// 细粒度拒绝由服务返回 ErrForbidden，最终映射为 403。
func registryActor(w http.ResponseWriter, r *http.Request) (string, bool) {
	if strings.TrimSpace(actor(r)) == "" {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication is required")
		return "", false
	}
	return requireActor(w, r)
}

func writeRegistryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrUnauthenticated):
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication is required")
	case errors.Is(err, domain.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "registry permission denied")
	case errors.Is(err, domain.ErrUntrustedKey):
		writeError(w, http.StatusForbidden, "untrusted_key", "manifest signature key is not trusted")
	case errors.Is(err, domain.ErrKeyRevoked):
		writeError(w, http.StatusForbidden, "key_revoked", "manifest signature key is revoked")
	case errors.Is(err, domain.ErrInvalidSignature):
		writeError(w, http.StatusBadRequest, "invalid_signature", "manifest signature verification failed")
	case errors.Is(err, domain.ErrSignatureRequired):
		writeError(w, http.StatusBadRequest, "signature_required", "manifest signature is required")
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", "registry request is invalid")
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "registry artifact not found")
	case errors.Is(err, domain.ErrYanked):
		writeError(w, http.StatusGone, "artifact_yanked", "registry artifact is yanked")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "immutable artifact already exists with different content")
	case errors.Is(err, domain.ErrKeyConflict):
		writeError(w, http.StatusConflict, "conflict", "registry key conflicts with an existing key")
	case errors.Is(err, domain.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "registry payload exceeds allowed size")
	default:
		// ErrIntegrity 与仓储/内部错误不向调用方泄露细节。
		writeError(w, http.StatusInternalServerError, "internal_error", "registry operation failed")
	}
}

func parseRegistryListFilter(r *http.Request) (domain.ListFilter, error) {
	query := r.URL.Query()
	filter := domain.ListFilter{
		NamespacePrefix: query.Get("namespace"),
		NamePrefix:      query.Get("name"),
	}
	switch strings.ToLower(query.Get("includeYanked")) {
	case "", "false", "0":
		filter.IncludeYanked = false
	case "true", "1":
		filter.IncludeYanked = true
	default:
		return filter, errors.New("includeYanked must be true or false")
	}
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return filter, errors.New("limit must be a positive integer")
		}
		filter.Limit = n
	}
	if raw := query.Get("offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return filter, errors.New("offset must be a non-negative integer")
		}
		filter.Offset = n
	}
	return filter, nil
}

func (rh *registryHTTP) listPackages(w http.ResponseWriter, r *http.Request) {
	actorID, ok := registryActor(w, r)
	if !ok {
		return
	}
	filter, err := parseRegistryListFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	result, err := rh.svc.ListPackages(r.Context(), actorID, filter)
	if err != nil {
		writeRegistryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (rh *registryHTTP) listVersions(w http.ResponseWriter, r *http.Request) {
	actorID, ok := registryActor(w, r)
	if !ok {
		return
	}
	filter, err := parseRegistryListFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	// 包级列表只接受前缀过滤；版本列表的路径已锁定精确 namespace/name。
	filter.NamespacePrefix = ""
	filter.NamePrefix = ""
	result, err := rh.svc.ListVersions(r.Context(), actorID, r.PathValue("namespace"), r.PathValue("name"), filter)
	if err != nil {
		writeRegistryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// etagMatches 实现 If-None-Match 的弱比较与列表/通配符匹配。
func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

func (rh *registryHTTP) getManifest(w http.ResponseWriter, r *http.Request) {
	actorID, ok := registryActor(w, r)
	if !ok {
		return
	}
	artifact, err := rh.svc.GetManifest(r.Context(), actorID, r.PathValue("namespace"), r.PathValue("name"), r.PathValue("version"))
	if err != nil {
		writeRegistryError(w, err)
		return
	}
	etag := `"` + artifact.ManifestDigest + `"`
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Registry-Artifact-SHA256", artifact.SHA256)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(artifact.Manifest)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(artifact.Manifest)
	}
}

func (rh *registryHTTP) getArchive(w http.ResponseWriter, r *http.Request) {
	actorID, ok := registryActor(w, r)
	if !ok {
		return
	}
	artifact, err := rh.svc.GetArchive(r.Context(), actorID, r.PathValue("namespace"), r.PathValue("name"), r.PathValue("version"))
	if err != nil {
		writeRegistryError(w, err)
		return
	}
	etag := `"` + artifact.SHA256 + `"`
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	// 版本内容不可变，但信任 key 可被吊销、制品也可被 yank。因此不允许
	// 缓存跳过服务端再验证；每次使用 ETag 条件请求确认当前可拉取状态。
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Registry-Manifest-Digest", artifact.ManifestDigest)
	w.Header().Set("Content-Disposition", `attachment; filename="`+artifact.Name+"-"+artifact.Version+`.archive"`)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(artifact.Archive)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(artifact.Archive)
	}
}

type registryPublishRequest struct {
	Manifest json.RawMessage `json:"manifest"`
	Archive  string          `json:"archive"`
}

func (rh *registryHTTP) publish(w http.ResponseWriter, r *http.Request) {
	actorID, ok := registryActor(w, r)
	if !ok {
		return
	}
	if contentType := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json") {
		writeError(w, http.StatusBadRequest, "invalid_input", "content type must be application/json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, registryPushBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "registry publish request is too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_input", "cannot read registry publish request")
		return
	}
	var req registryPublishRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid registry publish JSON")
		return
	}
	if len(req.Manifest) == 0 || string(req.Manifest) == "null" {
		writeError(w, http.StatusBadRequest, "invalid_input", "manifest is required")
		return
	}
	archive, err := base64.StdEncoding.Strict().DecodeString(req.Archive)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "archive must be canonical standard base64")
		return
	}
	artifact, created, err := rh.svc.Publish(r.Context(), actorID, appregistry.PublishRequest{
		Manifest: []byte(req.Manifest),
		Archive:  archive,
	})
	if err != nil {
		writeRegistryError(w, err)
		return
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	w.Header().Set("ETag", `"`+artifact.ManifestDigest+`"`)
	writeJSON(w, status, artifact)
}

type registryYankRequest struct {
	Reason string `json:"reason"`
}

func (rh *registryHTTP) yank(w http.ResponseWriter, r *http.Request) {
	actorID, ok := registryActor(w, r)
	if !ok {
		return
	}
	var req registryYankRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, registryYankBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "yank request is too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_input", "cannot read yank request")
		return
	}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "invalid yank JSON")
			return
		}
	}
	artifact, err := rh.svc.Yank(r.Context(), actorID, r.PathValue("namespace"), r.PathValue("name"), r.PathValue("version"), req.Reason)
	if err != nil {
		writeRegistryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, artifact)
}

func (rh *registryHTTP) unyank(w http.ResponseWriter, r *http.Request) {
	actorID, ok := registryActor(w, r)
	if !ok {
		return
	}
	artifact, err := rh.svc.Unyank(r.Context(), actorID, r.PathValue("namespace"), r.PathValue("name"), r.PathValue("version"))
	if err != nil {
		writeRegistryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, artifact)
}
