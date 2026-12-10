// Package v1 implements the API version 1 HTTP handlers.
package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	appsvc "metaweave/internal/app/metadata"
	permsvc "metaweave/internal/app/permission"
	domaindoc "metaweave/internal/domain/document"
	domainmeta "metaweave/internal/domain/metadata"
	domainperm "metaweave/internal/domain/permission"
)

// MetadataService is the application service for metadata operations.
type MetadataService interface {
	RegisterPackage(ctx context.Context, p domainmeta.Package, actor string) (*domainmeta.Package, error)
	RegisterResource(ctx context.Context, r domainmeta.Resource, actor string) (*domainmeta.Resource, error)
	RegisterField(ctx context.Context, f domainmeta.Field, actor string) (*domainmeta.Field, error)
	PublishPackage(ctx context.Context, packageID, version, actor string) (*domainmeta.PublishRecord, error)
	GetPublishedResourceSchema(ctx context.Context, packageNamespace, resourceLogicalID string) (*appsvc.UISchema, error)
	InstallPackage(ctx context.Context, manifest []byte, actor string) (*domainmeta.InstallRecord, error)
	DeactivatePackage(ctx context.Context, namespace, actor string) (*domainmeta.InstallRecord, error)
	ReactivatePackage(ctx context.Context, namespace, actor string) (*domainmeta.InstallRecord, error)
	RollbackPackage(ctx context.Context, namespace, revisionID, actor string) (*domainmeta.InstallRecord, error)
	ListInstallRecords(ctx context.Context, namespace string) ([]domainmeta.InstallRecord, error)
}

// PermissionService is the application service for permission operations.
type PermissionService interface {
	CreatePrincipal(ctx context.Context, p domainperm.Principal) (*domainperm.Principal, error)
	CreateRole(ctx context.Context, r domainperm.Role) (*domainperm.Role, error)
	AssignRole(ctx context.Context, principalID, roleID, actor string) error
	CreateGrant(ctx context.Context, g domainperm.Grant, actor string) (*domainperm.Grant, error)
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
}

// DocumentServices groups document-layer dependencies for handlers.
type DocumentServices struct {
	Schema  domaindoc.SchemaRepository
	Service DocumentService
}

// Services groups the application services the v1 API depends on.
type Services struct {
	Metadata   MetadataService
	Permission PermissionService
	Documents  DocumentServices
	Actions    ActionService
	Workflows  WorkflowService
}

// Handler is the v1 API handler.
type Handler struct {
	router     *http.ServeMux
	metadata   MetadataService
	permission PermissionService
	documents  DocumentServices
	actions    ActionService
	workflows  WorkflowService
}

// NewHandler creates a v1 handler.
func NewHandler(services Services) http.Handler {
	h := &Handler{
		router:     http.NewServeMux(),
		metadata:   services.Metadata,
		permission: services.Permission,
		documents:  services.Documents,
		actions:    services.Actions,
		workflows:  services.Workflows,
	}

	// Metadata endpoints
	h.router.HandleFunc("POST /packages", h.registerPackage)
	h.router.HandleFunc("POST /resources", h.registerResource)
	h.router.HandleFunc("POST /fields", h.registerField)
	h.router.HandleFunc("POST /packages/{id}/publish", h.publishPackage)
	h.router.HandleFunc("GET /schema/{namespace}/{resource}", h.getSchema)

	// Package installation endpoints
	h.registerInstallRoutes()

	// Permission endpoints
	h.router.HandleFunc("POST /principals", h.createPrincipal)
	h.router.HandleFunc("POST /roles", h.createRole)
	h.router.HandleFunc("POST /role-assignments", h.assignRole)
	h.router.HandleFunc("POST /grants", h.createGrant)
	h.router.HandleFunc("GET /decisions", h.getDecision)

	// Document endpoints
	h.registerDocumentRoutes()

	// Formula endpoints
	h.registerFormulaRoutes()

	// Action endpoints
	h.registerActionRoutes()

	// Workflow endpoints
	h.registerWorkflowRoutes()

	return h.router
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
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	g := domainperm.Grant{
		RoleID:     req.RoleID,
		ResourceID: req.ResourceID,
		Action:     req.Action,
		Effect:     domainperm.Effect(req.Effect),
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

func actor(r *http.Request) string {
	// TODO: replace with authenticated principal once IAM layer is implemented.
	return r.Header.Get("X-Actor-ID")
}

func mapMetadataError(w http.ResponseWriter, err error) {
	switch {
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
	case errors.Is(err, permsvc.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}

// decodeOrFail decodes the JSON request body, writing a 400 response on error.
func decodeOrFail(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := decodeJSON(w, r, dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return false
	}
	return true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("content type must be application/json")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	return json.NewDecoder(r.Body).Decode(dst)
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
