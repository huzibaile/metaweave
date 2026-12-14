// Package ai 使用 PostgreSQL 实现受控 AI 动作仓储。
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

const (
	actionNameConstraint    = "mw_ai_action_name_key"
	invocationKeyConstraint = "mw_ai_invocation_idempotency_idx"
)

// Repository 使用 PostgreSQL 实现 app/ai.Repository。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 返回新的 AI 仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// RunInTx 在数据库事务中运行 fn，使 AI 动作注册与审计
// 能够原子提交。
func (r *Repository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// CreateAction 持久化 AI 动作。
func (r *Repository) CreateAction(ctx context.Context, definition *domain.Definition) error {
	inputSchema, err := marshalObject(definition.InputSchema)
	if err != nil {
		return fmt.Errorf("marshal input schema: %w", err)
	}
	outputSchema, err := marshalObject(definition.OutputSchema)
	if err != nil {
		return fmt.Errorf("marshal output schema: %w", err)
	}
	tools, err := json.Marshal(definition.Tools)
	if err != nil {
		return fmt.Errorf("marshal tools: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_ai_action (
			id, name, description, package_id, prompt_version, prompt_template, capability,
			input_schema, output_schema, tools, permission, resource_id, data_classification,
			requires_confirmation, max_context_tokens, timeout_millis, max_retries,
			quota_per_minute, fallback, enabled, created_at, updated_at
		) VALUES (
			$1::uuid,$2,$3,nullif($4,'')::uuid,$5,$6,$7,
			$8,$9,$10,$11,$12::uuid,$13,
			$14,$15,$16,$17,
			$18,$19,$20,$21,$22
		)`,
		definition.ID, definition.Name, definition.Description, definition.PackageID,
		definition.PromptVersion, definition.PromptTemplate, definition.Capability,
		inputSchema, outputSchema, string(tools), definition.Permission, definition.ResourceID,
		string(definition.DataClassification), definition.RequiresConfirmation,
		definition.MaxContextTokens, definition.TimeoutMillis, definition.MaxRetries,
		definition.QuotaPerMinute, definition.Fallback, definition.Enabled,
		definition.CreatedAt, definition.UpdatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, actionNameConstraint) {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create ai action: %w", err)
	}
	return nil
}

// GetActionByName 返回指定名称的 AI 动作，不存在时返回 nil。
func (r *Repository) GetActionByName(ctx context.Context, name string) (*domain.Definition, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, actionSelect+` WHERE name=$1`, name)
	definition, err := scanAction(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ai action by name: %w", err)
	}
	return definition, nil
}

// ListActions 按创建时间倒序返回 AI 动作。
func (r *Repository) ListActions(ctx context.Context, limit int) ([]domain.Definition, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, actionSelect+` ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list ai actions: %w", err)
	}
	defer rows.Close()

	var definitions []domain.Definition
	for rows.Next() {
		definition, err := scanAction(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ai action: %w", err)
		}
		definitions = append(definitions, *definition)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list ai actions: %w", err)
	}
	return definitions, nil
}

const actionSelect = `SELECT id, name, description, package_id, prompt_version, prompt_template, capability,
	input_schema, output_schema, tools, permission, resource_id, data_classification,
	requires_confirmation, max_context_tokens, timeout_millis, max_retries,
	quota_per_minute, fallback, enabled, created_at, updated_at
	FROM mw_ai_action`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAction(row rowScanner) (*domain.Definition, error) {
	var (
		definition                             domain.Definition
		packageID                              *string
		inputSchema, outputSchema, tools       []byte
		dataClassification, invocationFallback string
	)
	err := row.Scan(
		&definition.ID, &definition.Name, &definition.Description, &packageID,
		&definition.PromptVersion, &definition.PromptTemplate, &definition.Capability,
		&inputSchema, &outputSchema, &tools, &definition.Permission, &definition.ResourceID,
		&dataClassification, &definition.RequiresConfirmation,
		&definition.MaxContextTokens, &definition.TimeoutMillis, &definition.MaxRetries,
		&definition.QuotaPerMinute, &invocationFallback, &definition.Enabled,
		&definition.CreatedAt, &definition.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if packageID != nil {
		definition.PackageID = *packageID
	}
	definition.DataClassification = domain.DataClassification(dataClassification)
	definition.Fallback = invocationFallback
	if err := decodeObject(inputSchema, &definition.InputSchema); err != nil {
		return nil, fmt.Errorf("decode input schema: %w", err)
	}
	if err := decodeObject(outputSchema, &definition.OutputSchema); err != nil {
		return nil, fmt.Errorf("decode output schema: %w", err)
	}
	if len(tools) > 0 {
		if err := json.Unmarshal(tools, &definition.Tools); err != nil {
			return nil, fmt.Errorf("decode tools: %w", err)
		}
	}
	return &definition, nil
}

// CreateInvocation 持久化一次调用记录。
func (r *Repository) CreateInvocation(ctx context.Context, invocation *domain.Invocation) error {
	output, err := marshalNullableObject(invocation.Output)
	if err != nil {
		return fmt.Errorf("marshal output: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_ai_invocation (
			id, action_id, action_name, principal_id, idempotency_key, provider, model,
			prompt_version, input_hash, output, status, degraded, error,
			latency_millis, input_tokens, output_tokens, created_at
		) VALUES ($1::uuid,$2::uuid,$3,$4,nullif($5,''),$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		invocation.ID, invocation.ActionID, invocation.ActionName, invocation.PrincipalID,
		invocation.IdempotencyKey, invocation.Provider, invocation.Model,
		invocation.PromptVersion, invocation.InputHash, output, string(invocation.Status),
		invocation.Degraded, invocation.Error, invocation.LatencyMillis,
		invocation.InputTokens, invocation.OutputTokens, invocation.CreatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, invocationKeyConstraint) {
			return domain.ErrIdempotencyConflict
		}
		return fmt.Errorf("create ai invocation: %w", err)
	}
	return nil
}

// GetInvocationByID 返回指定 ID 的调用记录，不存在时返回 nil。
func (r *Repository) GetInvocationByID(ctx context.Context, id string) (*domain.Invocation, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, invocationSelect+` WHERE id=$1::uuid`, id)
	invocation, err := scanInvocation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ai invocation by id: %w", err)
	}
	return invocation, nil
}

// GetInvocationByKey 返回同一动作下幂等键对应的调用记录，不存在时返回 nil。
func (r *Repository) GetInvocationByKey(ctx context.Context, actionID, idempotencyKey string) (*domain.Invocation, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		invocationSelect+` WHERE action_id=$1::uuid AND idempotency_key=$2`,
		actionID, idempotencyKey,
	)
	invocation, err := scanInvocation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ai invocation by key: %w", err)
	}
	return invocation, nil
}

// CountInvocationsSince 统计动作在 since 之后的调用次数。
func (r *Repository) CountInvocationsSince(ctx context.Context, actionID string, since time.Time) (int, error) {
	var count int
	err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT count(*) FROM mw_ai_invocation WHERE action_id=$1::uuid AND created_at >= $2`,
		actionID, since,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count ai invocations: %w", err)
	}
	return count, nil
}

const invocationSelect = `SELECT id, action_id, action_name, principal_id, coalesce(idempotency_key, ''),
	provider, model, prompt_version, input_hash, output, status, degraded, error,
	latency_millis, input_tokens, output_tokens, created_at
	FROM mw_ai_invocation`

func scanInvocation(row rowScanner) (*domain.Invocation, error) {
	var (
		invocation domain.Invocation
		output     []byte
		status     string
	)
	err := row.Scan(
		&invocation.ID, &invocation.ActionID, &invocation.ActionName, &invocation.PrincipalID,
		&invocation.IdempotencyKey, &invocation.Provider, &invocation.Model,
		&invocation.PromptVersion, &invocation.InputHash, &output, &status,
		&invocation.Degraded, &invocation.Error, &invocation.LatencyMillis,
		&invocation.InputTokens, &invocation.OutputTokens, &invocation.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	invocation.Status = domain.InvocationStatus(status)
	if err := decodeObject(output, &invocation.Output); err != nil {
		return nil, fmt.Errorf("decode output: %w", err)
	}
	return &invocation, nil
}

func marshalObject(object map[string]any) ([]byte, error) {
	if object == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(object)
}

func marshalNullableObject(object map[string]any) ([]byte, error) {
	if object == nil {
		return nil, nil
	}
	return json.Marshal(object)
}

func decodeObject(raw []byte, target *map[string]any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, target)
}
