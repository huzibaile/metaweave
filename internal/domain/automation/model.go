// Package automation 定义受控 DSL 动作与有界异步 Job 的领域模型。
//
// 本包只包含数据模型、状态机与存储端口；DSL 的静态校验在 dsl.go，执行在
// app/automation。这里没有任意代码执行、网络、文件系统、环境变量或反射入口。
package automation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// DSL 与 Job 的硬性边界。所有层（HTTP、服务、仓储、执行器）共享这些常量。
const (
	MaxSteps          = 20
	MaxWaits          = 5
	MaxWaitMS         = 2000
	MaxDSLBytes       = 32 << 10
	MaxResultBytes    = 32 << 10
	MaxStringBytes    = 4096
	MaxInputKeys      = 32
	MaxTimeoutMS      = 60_000
	DefaultTimeoutMS  = 15_000
	MinAttempts       = 1
	MaxAttempts       = 3
	MaxActivePerOwner = 5
	MaxNameBytes      = 200
	MaxIdempotencyKey = 128
	MaxVarNameBytes   = 64
	MaxAbsNumber      = 1e15
	MaxListLimit      = 100
	DefaultListLimit  = 50
)

var (
	// ErrInvalidInput 表示请求/DLS 静态校验失败或执行时出现确定性失败。
	ErrInvalidInput = errors.New("invalid automation input")
	// ErrNotFound 表示 Job 不存在。
	ErrNotFound = errors.New("automation job not found")
	// ErrForbidden 表示 Job 存在但不属于当前主体。
	ErrForbidden = errors.New("automation job forbidden")
	// ErrIdempotencyConflict 表示同一主体的幂等键被用于不同请求。
	ErrIdempotencyConflict = errors.New("automation job idempotency conflict")
	// ErrQuotaExceeded 表示主体同时处于 queued/running 的 Job 已达上限。
	ErrQuotaExceeded = errors.New("automation job quota exceeded")
	// ErrLeaseLost 表示执行器更新时不再持有该 Job 的租约/尝试号。
	ErrLeaseLost = errors.New("automation job lease lost")
	// ErrAuditFailed 供调用方识别审计写入错误（审计失败不会静默）。
	ErrAuditFailed = errors.New("automation audit write failed")
)

// Status 是 Job 的生命周期状态。
type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCanceled  Status = "canceled"
)

// Valid 报告状态是否属于允许集合。
func (s Status) Valid() bool {
	switch s {
	case StatusQueued, StatusRunning, StatusSucceeded, StatusFailed, StatusCanceled:
		return true
	default:
		return false
	}
}

// Terminal 报告状态是否为终态。
func (s Status) Terminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCanceled
}

// ParseStatus 校验并转换外部输入的状态过滤值；空值表示不过滤。
func ParseStatus(raw string) (Status, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	status := Status(raw)
	if !status.Valid() {
		return "", invalidf("unsupported status filter %q", raw)
	}
	return status, nil
}

// Job 是一次受控 DSL 动作的执行记录。JSON 字段沿用仓库 API 的 camelCase 风格。
type Job struct {
	ID              string                `json:"id"`
	PrincipalID     string                `json:"principalId"`
	IdempotencyKey  string                `json:"idempotencyKey,omitempty"`
	Name            string                `json:"name"`
	DSL             json.RawMessage       `json:"dsl"`
	Input           map[string]InputValue `json:"input,omitempty"`
	RequestHash     string                `json:"-"`
	Status          Status                `json:"status"`
	Attempt         int                   `json:"attempt"`
	MaxAttempts     int                   `json:"maxAttempts"`
	TimeoutMS       int64                 `json:"timeoutMs"`
	Progress        int                   `json:"progress"`
	Result          json.RawMessage       `json:"result,omitempty"`
	Error           string                `json:"error,omitempty"`
	CancelRequested bool                  `json:"cancelRequested"`
	WorkerID        string                `json:"workerId,omitempty"`
	LeaseExpiresAt  *time.Time            `json:"leaseExpiresAt,omitempty"`
	AvailableAt     time.Time             `json:"availableAt"`
	CreatedAt       time.Time             `json:"createdAt"`
	UpdatedAt       time.Time             `json:"updatedAt"`
	StartedAt       *time.Time            `json:"startedAt,omitempty"`
	FinishedAt      *time.Time            `json:"finishedAt,omitempty"`
}

// Clone 返回不共享可变字节切片的副本。
func (j Job) Clone() Job {
	clone := j
	if j.DSL != nil {
		clone.DSL = append(json.RawMessage(nil), j.DSL...)
	}
	if j.Input != nil {
		clone.Input = make(map[string]InputValue, len(j.Input))
		for key, value := range j.Input {
			clone.Input[key] = value
		}
	}
	if j.Result != nil {
		clone.Result = append(json.RawMessage(nil), j.Result...)
	}
	if j.LeaseExpiresAt != nil {
		t := *j.LeaseExpiresAt
		clone.LeaseExpiresAt = &t
	}
	if j.StartedAt != nil {
		t := *j.StartedAt
		clone.StartedAt = &t
	}
	if j.FinishedAt != nil {
		t := *j.FinishedAt
		clone.FinishedAt = &t
	}
	return clone
}

// CanTransition 报告状态机是否允许 from -> to。除正常流转外，允许同一状态
// 的自转换（例如重试调度/重复取消的幂等返回），终态不得再变更。
func CanTransition(from, to Status) bool {
	if !from.Valid() || !to.Valid() {
		return false
	}
	switch from {
	case StatusQueued:
		return to == StatusQueued || to == StatusRunning || to == StatusCanceled
	case StatusRunning:
		return to == StatusRunning || to == StatusQueued || to == StatusSucceeded || to == StatusFailed || to == StatusCanceled
	default:
		return from == to
	}
}

// ListFilter 是本人 Job 列表的过滤/分页条件。0 值 Limit 使用 DefaultListLimit。
type ListFilter struct {
	Status Status
	Limit  int
	Offset int
}

// Normalize 校验并补全列表条件。
func (f ListFilter) Normalize() (ListFilter, error) {
	if f.Status != "" && !f.Status.Valid() {
		return ListFilter{}, invalidf("unsupported status filter %q", f.Status)
	}
	if f.Offset < 0 {
		return ListFilter{}, invalidf("offset must be >= 0")
	}
	if f.Limit < 0 {
		return ListFilter{}, invalidf("limit must be >= 0")
	}
	if f.Limit == 0 {
		f.Limit = DefaultListLimit
	}
	if f.Limit > MaxListLimit {
		return ListFilter{}, invalidf("limit must be <= %d", MaxListLimit)
	}
	return f, nil
}

// Quota 描述创建时的每主体在途配额策略：只要 Job 仍处于 queued 或 running，
// 即使租约已过期也占用配额；过期租约由 worker 恢复为 queued/failed 后，
// 只有不再处于 queued/running 才会释放名额。
type Quota struct {
	MaxActive int
}

// RecoverAction 是租约恢复对 Job 采取的动作。
type RecoverAction string

const (
	RecoverRetry  RecoverAction = "retry"
	RecoverFail   RecoverAction = "fail"
	RecoverCancel RecoverAction = "cancel"
)

// RecoveredJob 描述一次过期租约恢复的结果，供服务写审计。
type RecoveredJob struct {
	JobID          string
	PrincipalID    string
	PreviousStatus Status
	Status         Status
	Attempt        int
	MaxAttempts    int
	Action         RecoverAction
}

// Store 是 Job 的持久化端口。实现必须保证 Claim/Recover/Cancel/Finish 的
// 原子性与所有者约束；服务层不直接依赖 SQL。
type Store interface {
	// CreateJob 原子地执行配额检查与幂等去重后创建 queued Job。
	// - 非空幂等键命中同一主体已有 Job：原样返回已有 Job（不更改任何字段）。
	// - 同名幂等键但请求指纹不同：返回 ErrIdempotencyConflict。
	// - 在途（queued/running 且未过期）数量达到 quota.MaxActive：返回 ErrQuotaExceeded。
	// - 成功创建时返回 job 的已写入副本。
	CreateJob(ctx context.Context, job Job, quota Quota) (Job, error)
	// GetJob 返回 Job 副本；不存在返回 ErrNotFound。所有者过滤由服务负责。
	GetJob(ctx context.Context, jobID string) (Job, error)
	// ListJobs 返回主体自己的 Job，按 created_at DESC, id DESC；不返回 DSL 以外的秘密字段。
	ListJobs(ctx context.Context, principalID string, filter ListFilter) ([]Job, error)
	// ClaimJob 领取一个到期的 queued Job：单语句原子改为 running、attempt+1、
	// 设置 worker/lease/started_at。没有可领取任务时返回 (zero,false,nil)。
	ClaimJob(ctx context.Context, workerID string, lease time.Duration, now time.Time) (Job, bool, error)
	// HeartbeatJob 更新仍在当前 worker/attempt 名下的 running Job 的进度，并返回
	// 最新行（含 CancelRequested）。租约丢失返回 ErrLeaseLost。
	HeartbeatJob(ctx context.Context, jobID, workerID string, attempt, progress int, now time.Time) (Job, error)
	// FinishJob 在当前 worker/attempt 名下终结 running Job（succeeded/failed/canceled）。
	// 租约丢失返回 ErrLeaseLost。
	FinishJob(ctx context.Context, jobID, workerID string, attempt int, status Status, progress int, result json.RawMessage, errMsg string, now time.Time) (Job, error)
	// RetryJob 在当前 worker/attempt 名下把 running Job 放回 queued 并设置 availableAt。
	// 若此时 cancel_requested=true，则改为 canceled 终态并返回该 Job。
	RetryJob(ctx context.Context, jobID, workerID string, attempt int, errMsg string, availableAt, now time.Time) (Job, error)
	// CancelJob 实现本人的取消：queued 立即 canceled；running 仅置
	// cancel_requested=true；终态原样返回。非本人返回 ErrForbidden，不存在返回 ErrNotFound。
	CancelJob(ctx context.Context, principalID, jobID string, now time.Time) (Job, error)
	// RecoverExpired 恢复租约到期的 running Job：attempt < max_attempts 且未请求取消
	// → queued（available_at=now）；attempt 用尽 → failed；已请求取消 → canceled。
	RecoverExpired(ctx context.Context, now time.Time, limit int) ([]RecoveredJob, error)
}
