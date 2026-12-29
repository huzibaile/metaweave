package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	domainautomation "github.com/huzibaile/metaweave/internal/domain/automation"
)

// MemoryStore 是 Store 的并发安全内存实现，供服务层单测与本地演示使用。
// 它与 PostgreSQL 实现共享相同的幂等、配额、租约与状态迁移语义。
type MemoryStore struct {
	mu   sync.Mutex
	jobs map[string]domainautomation.Job
}

// NewMemoryStore 创建空的内存 Job 仓储。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{jobs: make(map[string]domainautomation.Job)}
}

var _ domainautomation.Store = (*MemoryStore)(nil)

func (m *MemoryStore) CreateJob(_ context.Context, job domainautomation.Job, quota domainautomation.Quota) (domainautomation.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.jobs[job.ID]; exists {
		return domainautomation.Job{}, fmt.Errorf("automation memory store: duplicate job id %q", job.ID)
	}
	if job.IdempotencyKey != "" {
		for _, existing := range m.jobs {
			if existing.PrincipalID != job.PrincipalID || existing.IdempotencyKey != job.IdempotencyKey {
				continue
			}
			if existing.RequestHash != job.RequestHash {
				return domainautomation.Job{}, domainautomation.ErrIdempotencyConflict
			}
			return existing.Clone(), nil
		}
	}
	active := 0
	for _, existing := range m.jobs {
		if existing.PrincipalID != job.PrincipalID {
			continue
		}
		if existing.Status == domainautomation.StatusQueued || existing.Status == domainautomation.StatusRunning {
			active++
		}
	}
	if quota.MaxActive > 0 && active >= quota.MaxActive {
		return domainautomation.Job{}, domainautomation.ErrQuotaExceeded
	}
	stored := job.Clone()
	if stored.DSL == nil {
		stored.DSL = json.RawMessage("[]")
	}
	if stored.Input == nil {
		stored.Input = map[string]domainautomation.InputValue{}
	}
	m.jobs[stored.ID] = stored
	return stored.Clone(), nil
}

func (m *MemoryStore) GetJob(_ context.Context, jobID string) (domainautomation.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok {
		return domainautomation.Job{}, domainautomation.ErrNotFound
	}
	return job.Clone(), nil
}

func (m *MemoryStore) ListJobs(_ context.Context, principalID string, filter domainautomation.ListFilter) ([]domainautomation.Job, error) {
	normalized, err := filter.Normalize()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	jobs := make([]domainautomation.Job, 0)
	for _, job := range m.jobs {
		if job.PrincipalID != principalID {
			continue
		}
		if normalized.Status != "" && job.Status != normalized.Status {
			continue
		}
		jobs = append(jobs, job.Clone())
	}
	sort.Slice(jobs, func(i, j int) bool {
		if !jobs[i].CreatedAt.Equal(jobs[j].CreatedAt) {
			return jobs[i].CreatedAt.After(jobs[j].CreatedAt)
		}
		return jobs[i].ID > jobs[j].ID
	})
	if normalized.Offset >= len(jobs) {
		return []domainautomation.Job{}, nil
	}
	jobs = jobs[normalized.Offset:]
	if len(jobs) > normalized.Limit {
		jobs = jobs[:normalized.Limit]
	}
	return jobs, nil
}

func (m *MemoryStore) ClaimJob(_ context.Context, workerID string, lease time.Duration, now time.Time) (domainautomation.Job, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	candidates := make([]domainautomation.Job, 0)
	for _, job := range m.jobs {
		if job.Status != domainautomation.StatusQueued {
			continue
		}
		if job.AvailableAt.After(now) {
			continue
		}
		if job.Attempt >= job.MaxAttempts {
			// 非正常数据：不领取，留给人工/恢复流程处理。
			continue
		}
		candidates = append(candidates, job)
	}
	if len(candidates) == 0 {
		return domainautomation.Job{}, false, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].AvailableAt.Equal(candidates[j].AvailableAt) {
			return candidates[i].AvailableAt.Before(candidates[j].AvailableAt)
		}
		if !candidates[i].CreatedAt.Equal(candidates[j].CreatedAt) {
			return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
		}
		return candidates[i].ID < candidates[j].ID
	})
	job := candidates[0]
	job.Status = domainautomation.StatusRunning
	job.Attempt++
	job.WorkerID = workerID
	job.LeaseExpiresAt = timePointer(now.Add(lease))
	job.AvailableAt = now
	job.UpdatedAt = now
	if job.StartedAt == nil {
		job.StartedAt = timePointer(now)
	}
	job.FinishedAt = nil
	job.Progress = 0
	job.Result = nil
	job.Error = ""
	m.jobs[job.ID] = job.Clone()
	return job.Clone(), true, nil
}

func (m *MemoryStore) HeartbeatJob(_ context.Context, jobID, workerID string, attempt, progress int, now time.Time) (domainautomation.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok {
		return domainautomation.Job{}, domainautomation.ErrNotFound
	}
	if job.Status != domainautomation.StatusRunning || job.WorkerID != workerID || job.Attempt != attempt {
		return domainautomation.Job{}, domainautomation.ErrLeaseLost
	}
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	if progress > job.Progress {
		job.Progress = progress
	}
	job.UpdatedAt = now
	m.jobs[jobID] = job.Clone()
	return job.Clone(), nil
}

func (m *MemoryStore) FinishJob(_ context.Context, jobID, workerID string, attempt int, status domainautomation.Status, progress int, result json.RawMessage, errMsg string, now time.Time) (domainautomation.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok {
		return domainautomation.Job{}, domainautomation.ErrNotFound
	}
	if job.Status != domainautomation.StatusRunning || job.WorkerID != workerID || job.Attempt != attempt {
		return domainautomation.Job{}, domainautomation.ErrLeaseLost
	}
	if status != domainautomation.StatusSucceeded && status != domainautomation.StatusFailed && status != domainautomation.StatusCanceled {
		return domainautomation.Job{}, fmt.Errorf("%w: invalid terminal status %q", domainautomation.ErrInvalidInput, status)
	}
	if job.CancelRequested && status != domainautomation.StatusCanceled {
		status = domainautomation.StatusCanceled
	}
	if status == domainautomation.StatusCanceled {
		errMsg = "canceled by request"
		result = nil
	}
	if status == domainautomation.StatusSucceeded {
		errMsg = ""
	}
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	if progress > job.Progress {
		job.Progress = progress
	}
	job.Status = status
	job.Error = errMsg
	if result != nil {
		job.Result = append(json.RawMessage(nil), result...)
	} else {
		job.Result = nil
	}
	job.LeaseExpiresAt = nil
	job.FinishedAt = timePointer(now)
	job.UpdatedAt = now
	m.jobs[jobID] = job.Clone()
	return job.Clone(), nil
}

func (m *MemoryStore) RetryJob(_ context.Context, jobID, workerID string, attempt int, errMsg string, availableAt, now time.Time) (domainautomation.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok {
		return domainautomation.Job{}, domainautomation.ErrNotFound
	}
	if job.Status != domainautomation.StatusRunning || job.WorkerID != workerID || job.Attempt != attempt {
		return domainautomation.Job{}, domainautomation.ErrLeaseLost
	}
	job.Result = nil
	job.LeaseExpiresAt = nil
	job.UpdatedAt = now
	if job.CancelRequested {
		job.Status = domainautomation.StatusCanceled
		job.Error = "canceled by request"
		job.Progress = 0
		job.FinishedAt = timePointer(now)
		m.jobs[jobID] = job.Clone()
		return job.Clone(), nil
	}
	job.Status = domainautomation.StatusQueued
	job.WorkerID = ""
	job.Error = errMsg
	job.AvailableAt = availableAt
	job.FinishedAt = nil
	job.Progress = 0
	m.jobs[jobID] = job.Clone()
	return job.Clone(), nil
}

func (m *MemoryStore) CancelJob(_ context.Context, principalID, jobID string, now time.Time) (domainautomation.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok {
		return domainautomation.Job{}, domainautomation.ErrNotFound
	}
	if job.PrincipalID != principalID {
		return domainautomation.Job{}, domainautomation.ErrForbidden
	}
	if job.Status.Terminal() {
		return job.Clone(), nil
	}
	switch job.Status {
	case domainautomation.StatusQueued:
		job.Status = domainautomation.StatusCanceled
		job.CancelRequested = true
		job.Error = "canceled by request"
		job.WorkerID = ""
		job.LeaseExpiresAt = nil
		job.AvailableAt = now
		job.Progress = 0
		job.Result = nil
		job.FinishedAt = timePointer(now)
		job.UpdatedAt = now
	case domainautomation.StatusRunning:
		if !job.CancelRequested {
			job.CancelRequested = true
			job.UpdatedAt = now
		}
	default:
		return job.Clone(), nil
	}
	m.jobs[jobID] = job.Clone()
	return job.Clone(), nil
}

func (m *MemoryStore) RecoverExpired(_ context.Context, now time.Time, limit int) ([]domainautomation.RecoveredJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	expired := make([]domainautomation.Job, 0)
	for _, job := range m.jobs {
		if job.Status != domainautomation.StatusRunning {
			continue
		}
		if job.LeaseExpiresAt == nil || job.LeaseExpiresAt.After(now) {
			continue
		}
		expired = append(expired, job)
	}
	sort.Slice(expired, func(i, j int) bool {
		if !expired[i].LeaseExpiresAt.Equal(*expired[j].LeaseExpiresAt) {
			return expired[i].LeaseExpiresAt.Before(*expired[j].LeaseExpiresAt)
		}
		return expired[i].ID < expired[j].ID
	})
	if limit > 0 && len(expired) > limit {
		expired = expired[:limit]
	}
	recovered := make([]domainautomation.RecoveredJob, 0, len(expired))
	for _, snapshot := range expired {
		job := m.jobs[snapshot.ID]
		action := domainautomation.RecoverRetry
		job.LeaseExpiresAt = nil
		job.Result = nil
		job.UpdatedAt = now
		switch {
		case job.CancelRequested:
			action = domainautomation.RecoverCancel
			job.Status = domainautomation.StatusCanceled
			job.Error = "canceled by request after lease expiry"
			job.FinishedAt = timePointer(now)
			job.Progress = 0
		case job.Attempt >= job.MaxAttempts:
			action = domainautomation.RecoverFail
			job.Status = domainautomation.StatusFailed
			job.Error = "lease expired; attempts exhausted"
			job.FinishedAt = timePointer(now)
			job.Progress = 0
		default:
			action = domainautomation.RecoverRetry
			job.Status = domainautomation.StatusQueued
			job.WorkerID = ""
			job.Error = "lease expired; requeued"
			job.AvailableAt = now
			job.FinishedAt = nil
			job.Progress = 0
		}
		m.jobs[job.ID] = job.Clone()
		recovered = append(recovered, domainautomation.RecoveredJob{
			JobID:          job.ID,
			PrincipalID:    job.PrincipalID,
			PreviousStatus: domainautomation.StatusRunning,
			Status:         job.Status,
			Attempt:        job.Attempt,
			MaxAttempts:    job.MaxAttempts,
			Action:         action,
		})
	}
	return recovered, nil
}

func timePointer(t time.Time) *time.Time { return &t }
