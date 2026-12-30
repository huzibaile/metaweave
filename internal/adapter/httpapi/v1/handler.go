// Package v1 实现 API 版本 1 的 HTTP 处理器。
package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

// MetadataService 是元数据操作的应用服务。
type MetadataService interface {
	RegisterPackage(ctx context.Context, p domainmeta.Package, actor string) (*domainmeta.Package, error)
	RegisterResource(ctx context.Context, r domainmeta.Resource, actor string) (*domainmeta.Resource, error)
	RegisterField(ctx context.Context, f domainmeta.Field, actor string) (*domainmeta.Field, error)
	PublishPackage(ctx context.Context, packageID, version, actor string) (*domainmeta.PublishRecord, error)
	GetPublishedResourceSchema(ctx context.Context, packageNamespace, resourceLogicalID string) (*appsvc.UISchema, error)
	ListPublishedSchemas(ctx context.Context) ([]appsvc.UISchema, error)
	InstallPackage(ctx context.Context, manifest []byte, actor string) (*domainmeta.InstallRecord, error)
	InstallPackageWithAssets(ctx context.Context, manifest []byte, assets []domainmeta.PackageAsset, actor string) (*domainmeta.InstallRecord, error)
	GetPackageAsset(ctx context.Context, namespace, path string) (*domainmeta.PackageAsset, error)
	DeactivatePackage(ctx context.Context, namespace, actor string) (*domainmeta.InstallRecord, error)
	ReactivatePackage(ctx context.Context, namespace, actor string) (*domainmeta.InstallRecord, error)
	RollbackPackage(ctx context.Context, namespace, revisionID, actor string) (*domainmeta.InstallRecord, error)
	ListInstallRecords(ctx context.Context, namespace string) ([]domainmeta.InstallRecord, error)
}

// PermissionService 是权限操作的应用服务。
type PermissionService interface {
	CreatePrincipal(ctx context.Context, p domainperm.Principal) (*domainperm.Principal, error)
	CreateRole(ctx context.Context, r domainperm.Role) (*domainperm.Role, error)
	GetRoleByName(ctx context.Context, name string) (*domainperm.Role, error)
	AssignRole(ctx context.Context, principalID, roleID, actor string) error
	CreateGrant(ctx context.Context, g domainperm.Grant, actor string) (*domainperm.Grant, error)
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
	CreateOrgUnit(ctx context.Context, name, parentID, actor string) (*domainperm.OrgUnit, error)
	ListOrgUnits(ctx context.Context) ([]domainperm.OrgUnit, error)
	AssignPrincipalOrg(ctx context.Context, principalID, orgUnitID string, primary bool, actor string) (*domainperm.PrincipalOrg, error)
	ListPrincipalOrgs(ctx context.Context, principalID string) ([]domainperm.PrincipalOrg, error)
}

// DocumentServices 将文档层的依赖分组，供处理器使用。
type DocumentServices struct {
	Schema  domaindoc.SchemaRepository
	Service DocumentService
}

// Services 将 v1 API 所依赖的应用服务分组。
type Services struct {
	Metadata   MetadataService
	Permission PermissionService
	Documents  DocumentServices
	Actions    ActionService
	AI         AIService
	AIOps      AIOpsService
	AIDesign   AIDesignService
	Workflows  WorkflowService
	Retention  RetentionService
	DMS        DMSService
	// Accounts 是本地账号口令登录服务（DEF-053）；为空时不存在 /auth 端点。
	Accounts AccountService
	// DesignDrafts 是可视化设计工作台草稿服务（DEF-034）；为空时不存在设计草稿端点。
	DesignDrafts DesignDraftService
	// OpsAudit 记录运维接口（保留期清理、死信重放）的审计。
	OpsAudit OpsAudit
	// Automation 是受限 DSL 异步 Job 服务（DEF-022）；为空时不暴露端点。
	Automation AutomationService
	// Registry 是私有包仓库与签名制品分发服务（DEF-046）；为空时不暴露端点。
	Registry RegistryService
}

// OpsAudit 是运维操作审计的最小接口；由审计服务实现。
type OpsAudit interface {
	Write(ctx context.Context, record domainaudit.Record) error
}

// Handler 是 v1 API 处理器。
type Handler struct {
	router *http.ServeMux
	// opsRouter 承载仅接受运维令牌的系统接口，先于用户认证中间件分发。
	opsRouter    *http.ServeMux
	metadata     MetadataService
	permission   PermissionService
	documents    DocumentServices
	actions      ActionService
	ai           AIService
	aiOps        AIOpsService
	aiDesign     AIDesignService
	workflows    WorkflowService
	retention    RetentionService
	dms          DMSService
	accounts     AccountService
	designDrafts DesignDraftService
	// authenticator 非空时强制 Bearer 令牌，忽略 X-Actor-ID。
	authenticator auth.Authenticator
	// operationsToken 保护运维接口；为空时运维接口一律拒绝。
	operationsToken string
	// opsAudit 记录运维接口的请求与结果。
	opsAudit   OpsAudit
	automation AutomationService
	registry   RegistryService
}

// Option 配置 v1 处理器。
type Option func(*Handler)

// WithOperationsToken 设置 /retention 与 /outbox 接口所需的
// 运维令牌；未设置时这些接口返回 403，避免默认匿名可调用。
func WithOperationsToken(token string) Option {
	return func(h *Handler) { h.operationsToken = token }
}

// WithAuthenticator 启用请求主体认证；未启用时保留开发用 X-Actor-ID。
func WithAuthenticator(a auth.Authenticator) Option {
	return func(h *Handler) { h.authenticator = a }
}

// NewHandler 创建 v1 处理器。
func NewHandler(services Services, opts ...Option) http.Handler {
	h := &Handler{
		router:       http.NewServeMux(),
		opsRouter:    http.NewServeMux(),
		metadata:     services.Metadata,
		permission:   services.Permission,
		documents:    services.Documents,
		actions:      services.Actions,
		ai:           services.AI,
		aiOps:        services.AIOps,
		aiDesign:     services.AIDesign,
		workflows:    services.Workflows,
		retention:    services.Retention,
		dms:          services.DMS,
		accounts:     services.Accounts,
		designDrafts: services.DesignDrafts,
		opsAudit:     services.OpsAudit,
		automation:   services.Automation,
		registry:     services.Registry,
	}
	for _, opt := range opts {
		opt(h)
	}

	// 元数据端点（写操作要求 package.manage 许可）
	h.router.HandleFunc("POST /packages", h.requirePlatformPermission(permsvc.ActionPackageManage, h.registerPackage))
	h.router.HandleFunc("POST /resources", h.requirePlatformPermission(permsvc.ActionPackageManage, h.registerResource))
	h.router.HandleFunc("POST /fields", h.requirePlatformPermission(permsvc.ActionPackageManage, h.registerField))
	h.router.HandleFunc("POST /packages/{id}/publish", h.requirePlatformPermission(permsvc.ActionPackageManage, h.publishPackage))
	h.router.HandleFunc("GET /schema/{namespace}/{resource}", h.getSchema)
	h.router.HandleFunc("GET /schemas", h.listSchemas)
	h.router.HandleFunc("GET /me", h.getMe)

	// 包安装端点
	h.registerInstallRoutes()

	// 权限端点（写操作要求 permission.manage 许可；读操作要求已认证主体）
	h.router.HandleFunc("POST /principals", h.requirePlatformPermission(permsvc.ActionPermissionManage, h.createPrincipal))
	h.router.HandleFunc("POST /roles", h.requirePlatformPermission(permsvc.ActionPermissionManage, h.createRole))
	h.router.HandleFunc("GET /roles/{name}", h.requireAuthenticated(h.getRoleByName))
	h.router.HandleFunc("POST /role-assignments", h.requirePlatformPermission(permsvc.ActionPermissionManage, h.assignRole))
	h.router.HandleFunc("POST /grants", h.requirePlatformPermission(permsvc.ActionPermissionManage, h.createGrant))
	h.router.HandleFunc("GET /decisions", h.requireAuthenticated(h.getDecision))
	h.router.HandleFunc("POST /org-units", h.requirePlatformPermission(permsvc.ActionPermissionManage, h.createOrgUnit))
	h.router.HandleFunc("GET /org-units", h.requireAuthenticated(h.listOrgUnits))
	h.router.HandleFunc("POST /principals/{id}/org-units", h.requirePlatformPermission(permsvc.ActionPermissionManage, h.assignPrincipalOrg))
	h.router.HandleFunc("GET /principals/{id}/org-units", h.requireAuthenticated(h.listPrincipalOrgs))

	// 文档端点
	h.registerDocumentRoutes()

	// 公式端点
	h.registerFormulaRoutes()

	// 动作端点
	h.registerActionRoutes()

	// 运维保留期清理
	h.registerRetentionRoutes()

	// 受控 AI 端点
	h.registerAIRoutes()
	h.registerAIOpsRoutes()
	h.registerAIDesignRoutes()

	// 工作流端点
	h.registerWorkflowRoutes()

	// 文档多版本管理端点
	h.registerDMSRoutes()
	// 文档只读在线预览端点（DEF-050）：应用服务未启用预览时保持端点不存在。
	if preview, ok := h.dms.(DMSPreviewService); ok {
		h.registerDMSPreviewRoutes(preview)
	}
	// 受限 DSL 异步 Job（DEF-022）
	if h.automation != nil {
		h.registerAutomationRoutes(h.automation)
	}
	// 私有包仓库与签名制品分发（DEF-046）
	if h.registry != nil {
		h.registerRegistryRoutes(h.registry)
	}

	// 设计工作台草稿端点（DEF-034）
	h.registerDesignDraftRoutes()

	// 本地账号登录端点（DEF-053）：/auth/login 必须匿名可达，登出要求已认证。
	if h.accounts != nil {
		h.router.HandleFunc("POST /auth/login", h.login)
		h.router.HandleFunc("POST /auth/logout", h.logout)
	}

	var business http.Handler = h.router
	if h.authenticator != nil {
		business = h.authenticated(h.router)
	}
	if h.opsRouter == nil {
		return business
	}
	// 运维接口以独立令牌鉴权（requireOperations），不能被全局用户 JWT
	// 中间件抢先返回 401；命中运维路由模式时只交给 opsRouter，
	// 未携带/携带错误令牌由 requireOperations 统一返回 403。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := h.opsRouter.Handler(r); pattern != "" {
			h.opsRouter.ServeHTTP(w, r)
			return
		}
		business.ServeHTTP(w, r)
	})
}

type principalContextKey struct{}

// authenticated 校验 Bearer 令牌并把主体放入上下文；失败直接 401。
func (h *Handler) authenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 口令登录本身不能要求 Bearer 令牌。
		if h.accounts != nil && r.Method == http.MethodPost && r.URL.Path == "/auth/login" {
			next.ServeHTTP(w, r)
			return
		}
		principal, err := h.authenticator.Authenticate(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid credentials")
			return
		}
		ctx := context.WithValue(r.Context(), principalContextKey{}, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *Handler) registerPackage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Kind      string `json:"kind"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	p := domainmeta.Package{
		Namespace: req.Namespace,
		Name:      req.Name,
		Kind:      domainmeta.PackageKind(req.Kind),
	}
	created, err := h.metadata.RegisterPackage(r.Context(), p, actor(r))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) registerResource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PackageID   string `json:"packageId"`
		LogicalID   string `json:"logicalId"`
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		Label       string `json:"label"`
		PluralLabel string `json:"pluralLabel"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	res := domainmeta.Resource{
		PackageID:   req.PackageID,
		LogicalID:   req.LogicalID,
		Name:        req.Name,
		Kind:        domainmeta.ResourceKind(req.Kind),
		Label:       req.Label,
		PluralLabel: req.PluralLabel,
	}
	created, err := h.metadata.RegisterResource(r.Context(), res, actor(r))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) registerField(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ResourceID          string `json:"resourceId"`
		LogicalID           string `json:"logicalId"`
		Name                string `json:"name"`
		Label               string `json:"label"`
		Type                string `json:"type"`
		Required            bool   `json:"required"`
		Unique              bool   `json:"unique"`
		Indexed             bool   `json:"indexed"`
		DefaultValue        string `json:"defaultValue"`
		Formula             string `json:"formula"`
		ReferenceResourceID string `json:"referenceResourceId"`
		ReadPermission      string `json:"readPermission"`
		WritePermission     string `json:"writePermission"`
		SortOrder           int    `json:"sortOrder"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	f := domainmeta.Field{
		ResourceID:          req.ResourceID,
		LogicalID:           req.LogicalID,
		Name:                req.Name,
		Label:               req.Label,
		FieldType:           domainmeta.FieldType(req.Type),
		Required:            req.Required,
		Unique:              req.Unique,
		Indexed:             req.Indexed,
		DefaultValue:        req.DefaultValue,
		Formula:             req.Formula,
		ReferenceResourceID: req.ReferenceResourceID,
		ReadPermission:      req.ReadPermission,
		WritePermission:     req.WritePermission,
		SortOrder:           req.SortOrder,
	}
	created, err := h.metadata.RegisterField(r.Context(), f, actor(r))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) publishPackage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Version string `json:"version"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	record, err := h.metadata.PublishPackage(r.Context(), id, req.Version, actor(r))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, record)
}

func (h *Handler) getSchema(w http.ResponseWriter, r *http.Request) {
	namespace := r.PathValue("namespace")
	resource := r.PathValue("resource")
	schema, err := h.metadata.GetPublishedResourceSchema(r.Context(), namespace, resource)
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, schema)
}

// listSchemas 返回所有已启用包中的已发布资源描述，供前端导航与渲染器发现资源。
func (h *Handler) listSchemas(w http.ResponseWriter, r *http.Request) {
	schemas, err := h.metadata.ListPublishedSchemas(r.Context())
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	if schemas == nil {
		schemas = []appsvc.UISchema{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"schemas": schemas})
}

// getMe 返回当前请求的主体。SPA 用它在登录后验证令牌并取得权限判定所需的
// principalId；它不返回任何令牌或密钥内容。
func (h *Handler) getMe(w http.ResponseWriter, r *http.Request) {
	if principal, ok := r.Context().Value(principalContextKey{}).(auth.Principal); ok {
		writeJSON(w, http.StatusOK, map[string]any{"principalId": principal.ID, "kind": string(principal.Kind)})
		return
	}
	id := actor(r)
	if !actorUUIDPattern.MatchString(id) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "no authenticated principal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"principalId": id, "kind": "user"})
}

func (h *Handler) createPrincipal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind  string `json:"kind"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	p := domainperm.Principal{
		Kind:   domainperm.PrincipalKind(req.Kind),
		Name:   req.Name,
		Email:  req.Email,
		Active: true,
	}
	created, err := h.permission.CreatePrincipal(r.Context(), p)
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) createRole(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	role := domainperm.Role{Name: req.Name, Description: req.Description}
	created, err := h.permission.CreateRole(r.Context(), role)
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// getRoleByName 返回种子角色，供实施人员按稳定名称分配权限。
func (h *Handler) getRoleByName(w http.ResponseWriter, r *http.Request) {
	role, err := h.permission.GetRoleByName(r.Context(), r.PathValue("name"))
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, role)
}

func (h *Handler) assignRole(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PrincipalID string `json:"principalId"`
		RoleID      string `json:"roleId"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	if err := h.permission.AssignRole(r.Context(), req.PrincipalID, req.RoleID, actor(r)); err != nil {
		mapPermissionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) createGrant(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RoleID     string `json:"roleId"`
		ResourceID string `json:"resourceId"`
		Action     string `json:"action"`
		Effect     string `json:"effect"`
		DataScope  string `json:"dataScope"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	g := domainperm.Grant{
		RoleID:     req.RoleID,
		ResourceID: req.ResourceID,
		Action:     req.Action,
		Effect:     domainperm.Effect(req.Effect),
		DataScope:  domainperm.DataScope(req.DataScope),
	}
	created, err := h.permission.CreateGrant(r.Context(), g, actor(r))
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) getDecision(w http.ResponseWriter, r *http.Request) {
	principalID := r.URL.Query().Get("principalId")
	resourceID := r.URL.Query().Get("resourceId")
	action := r.URL.Query().Get("action")
	if principalID == "" || resourceID == "" || action == "" {
		writeError(w, http.StatusBadRequest, "invalid_input", "principalId, resourceId and action are required")
		return
	}
	decision, err := h.permission.Decide(r.Context(), principalID, resourceID, action)
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, decision)
}

var actorUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func actor(r *http.Request) string {
	if principal, ok := r.Context().Value(principalContextKey{}).(auth.Principal); ok {
		return principal.ID
	}
	// 仅在未启用认证的开发/测试模式下回退到请求头；启用认证后中间件保证上下文有主体。
	return r.Header.Get("X-Actor-ID")
}

// requireActor 提取并校验操作者；格式不合法时直接写出 400。
func requireActor(w http.ResponseWriter, r *http.Request) (string, bool) {
	a := actor(r)
	if !actorUUIDPattern.MatchString(a) {
		writeError(w, http.StatusBadRequest, "invalid_actor", "X-Actor-ID 必须是主体 UUID")
		return "", false
	}
	return a, true
}

const forbiddenMessage = "当前账号无权执行此操作，请联系管理员授权"

// requirePlatformPermission 在业务执行前校验调用主体对 platform 资源对应管理动作
// 的允许授权（契约第 2、3 节）。主体一律取认证上下文或开发 header，拒绝时写 best-effort 审计。
func (h *Handler) requirePlatformPermission(action string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actorID := actor(r)
		if !actorUUIDPattern.MatchString(actorID) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "缺少有效的已认证主体")
			return
		}
		if h.permission == nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
			return
		}
		decision, err := h.permission.Decide(r.Context(), actorID, permsvc.PlatformResource, action)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
			return
		}
		if !decision.Allowed {
			h.writeDenialAudit(r, actorID, action)
			writeError(w, http.StatusForbidden, "forbidden", forbiddenMessage)
			return
		}
		next.ServeHTTP(w, r)
	}
}

// requireAuthenticated 要求请求具备有效主体身份（用于权限读取类接口）。
func (h *Handler) requireAuthenticated(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !actorUUIDPattern.MatchString(actor(r)) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "缺少有效的已认证主体")
			return
		}
		next.ServeHTTP(w, r)
	}
}

// writeDenialAudit 以 best-effort 写越权拒绝审计。审计服务内部负责记录失败日志与
// metaweave_audit_write_failures_total 指标，此处忽略返回错误以保证 403 不被改写（ADR-031）。
func (h *Handler) writeDenialAudit(r *http.Request, actorID, requiredAction string) {
	if h.opsAudit == nil {
		return
	}
	_ = h.opsAudit.Write(r.Context(), domainaudit.Record{
		Timestamp:    time.Now().UTC(),
		PrincipalID:  actorID,
		Action:       "permission.access_denied",
		ResourceKind: permsvc.PlatformResource,
		ResourceID:   permsvc.PlatformResource,
		Effect:       domainaudit.EffectDeny,
		Severity:     domainaudit.SeverityWarning,
		Outcome:      "denied",
		Message:      "越权调用管理接口被拒绝",
		After: map[string]any{
			"requiredAction": requiredAction,
			"method":         r.Method,
			"path":           r.URL.Path,
		},
	})
}

func mapMetadataError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appsvc.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", forbiddenMessage)
	case errors.Is(err, appsvc.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "resource not found")
	case errors.Is(err, appsvc.ErrInvalidInput), errors.Is(err, appsvc.ErrValidation):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, appsvc.ErrAlreadyExists):
		writeError(w, http.StatusConflict, "already_exists", err.Error())
	case errors.Is(err, appsvc.ErrNotPublished):
		writeError(w, http.StatusNotFound, "not_published", "package has no published revision")
	case errors.Is(err, appsvc.ErrPackageDisabled):
		writeError(w, http.StatusConflict, "package_disabled", err.Error())
	case errors.Is(err, appsvc.ErrInstallConflict):
		writeError(w, http.StatusConflict, "install_conflict", err.Error())
	case errors.Is(err, appsvc.ErrDependencyNotSatisfied):
		writeError(w, http.StatusConflict, "dependency_not_satisfied", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}

func mapPermissionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, permsvc.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", forbiddenMessage)
	case errors.Is(err, permsvc.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "permission object not found")
	case errors.Is(err, permsvc.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}

// decodeOrFail 解码 JSON 请求体，出错时写出 400 响应。
func decodeOrFail(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := decodeJSON(w, r, dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return false
	}
	return true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSONWithOptions(w, r, dst, false)
}

// decodeJSONExactNumbers 与 decodeJSON 相同，但把未类型化的
// JSON 数字保留为 json.Number，避免请求载荷中的高精度小数
// 在进入文档服务前被 float64 截断。
func decodeJSONExactNumbers(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSONWithOptions(w, r, dst, true)
}

func decodeJSONWithOptions(w http.ResponseWriter, r *http.Request, dst any, exactNumbers bool) error {
	if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("content type must be application/json")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if exactNumbers {
		dec.UseNumber()
	}
	return dec.Decode(dst)
}

func decodeDocumentOrFail(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := decodeJSONExactNumbers(w, r, dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, response any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if response != nil {
		_ = json.NewEncoder(w).Encode(response)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Code: code, Message: message})
}

type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (h *Handler) createOrgUnit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		ParentID string `json:"parentId"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	unit, err := h.permission.CreateOrgUnit(r.Context(), req.Name, req.ParentID, actor(r))
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, unit)
}

func (h *Handler) listOrgUnits(w http.ResponseWriter, r *http.Request) {
	units, err := h.permission.ListOrgUnits(r.Context())
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": units})
}

func (h *Handler) assignPrincipalOrg(w http.ResponseWriter, r *http.Request) {
	principalID := r.PathValue("id")
	var req struct {
		OrgUnitID string `json:"orgUnitId"`
		Primary   bool   `json:"primary"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	m, err := h.permission.AssignPrincipalOrg(r.Context(), principalID, req.OrgUnitID, req.Primary, actor(r))
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (h *Handler) listPrincipalOrgs(w http.ResponseWriter, r *http.Request) {
	items, err := h.permission.ListPrincipalOrgs(r.Context(), r.PathValue("id"))
	if err != nil {
		mapPermissionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
