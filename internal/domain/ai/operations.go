package ai

import (
	"encoding/json"
	"errors"
	"time"
)

// JobStatus 是异步 AI 任务的状态。
type JobStatus string

// 异步任务状态取值；终态为 succeeded 与 failed。
const (
	JobQueued    JobStatus = "queued"
	JobRunning   JobStatus = "running"
	JobSucceeded JobStatus = "succeeded"
	JobFailed    JobStatus = "failed"
)

// 异步任务相关错误。
var (
	// ErrJobNotFound 表示异步任务不存在。
	ErrJobNotFound = errors.New("ai async job not found")
	// ErrJobLeaseLost 表示任务租约已不属于当前执行者。
	ErrJobLeaseLost = errors.New("ai async job lease lost")
)

// AsyncJob 是一次持久化的异步 AI 任务。
//
// Input 负载仅在排队与执行期间持久化，终态后擦除；对外 JSON 永不输出负载，
// 只暴露 InputHash 供幂等与审计关联。
type AsyncJob struct {
	ID             string         `json:"id"`
	ActionID       string         `json:"actionId"`
	ActionName     string         `json:"actionName"`
	PrincipalID    string         `json:"principalId"`
	IdempotencyKey string         `json:"idempotencyKey,omitempty"`
	Status         JobStatus      `json:"status"`
	Attempts       int            `json:"attempts"`
	MaxAttempts    int            `json:"maxAttempts"`
	Confirmed      bool           `json:"confirmed"`
	Input          map[string]any `json:"-"`
	InputHash      string         `json:"inputHash"`
	InvocationID   string         `json:"invocationId,omitempty"`
	LeaseOwner     string         `json:"-"`
	LeaseExpiresAt *time.Time     `json:"leaseExpiresAt,omitempty"`
	AvailableAt    time.Time      `json:"availableAt"`
	LastError      string         `json:"error,omitempty"`
	InputTokens    int            `json:"inputTokens"`
	OutputTokens   int            `json:"outputTokens"`
	CreatedAt      time.Time      `json:"createdAt"`
	UpdatedAt      time.Time      `json:"updatedAt"`
	StartedAt      *time.Time     `json:"startedAt,omitempty"`
	FinishedAt     *time.Time     `json:"finishedAt,omitempty"`
}

// JobFilter 是运维查询异步任务的条件。
type JobFilter struct {
	Status     JobStatus
	ActionName string
	Limit      int
}

// EvalRun 是一次离线 AI 评测的持久化留存。
type EvalRun struct {
	ID           string          `json:"id"`
	Suite        string          `json:"suite"`
	Capability   string          `json:"capability"`
	Version      string          `json:"version"`
	Provider     string          `json:"provider,omitempty"`
	Model        string          `json:"model,omitempty"`
	StartedAt    time.Time       `json:"startedAt"`
	Total        int             `json:"total"`
	Passed       int             `json:"passed"`
	Failed       int             `json:"failed"`
	PassRate     float64         `json:"passRate"`
	AvgLatencyMs int64           `json:"avgLatencyMs"`
	InputTokens  int64           `json:"inputTokens"`
	OutputTokens int64           `json:"outputTokens"`
	CostMicroUSD int64           `json:"costMicroUsd"`
	Report       json.RawMessage `json:"report,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
}

// EvalRunFilter 是评测留存的查询条件。
type EvalRunFilter struct {
	Suite      string
	Version    string
	Capability string
	Since      time.Time
	Limit      int
}

// EvalTrendPoint 是按 UTC 日期聚合的评测趋势点。
type EvalTrendPoint struct {
	Day          string  `json:"day"`
	Runs         int     `json:"runs"`
	Passed       int     `json:"passed"`
	Total        int     `json:"total"`
	PassRate     float64 `json:"passRate"`
	AvgLatencyMs int64   `json:"avgLatencyMs"`
	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
	CostMicroUSD int64   `json:"costMicroUsd"`
}

// EvalVersionSummary 是按版本聚合的最新评测摘要，用于版本对比。
type EvalVersionSummary struct {
	Version      string    `json:"version"`
	Capability   string    `json:"capability"`
	Provider     string    `json:"provider,omitempty"`
	Model        string    `json:"model,omitempty"`
	Runs         int       `json:"runs"`
	Passed       int       `json:"passed"`
	Total        int       `json:"total"`
	PassRate     float64   `json:"passRate"`
	AvgLatencyMs int64     `json:"avgLatencyMs"`
	InputTokens  int64     `json:"inputTokens"`
	OutputTokens int64     `json:"outputTokens"`
	CostMicroUSD int64     `json:"costMicroUsd"`
	LatestAt     time.Time `json:"latestAt"`
}
