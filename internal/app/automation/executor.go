package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	domainautomation "github.com/huzibaile/metaweave/internal/domain/automation"
)

type outcomeKind int

const (
	outcomeSucceeded outcomeKind = iota + 1
	outcomeFailed
	outcomeTimeout
	outcomeCanceled
	outcomeAborted
	outcomeLeaseLost
	outcomeStoreError
)

type execOutcome struct {
	kind     outcomeKind
	progress int
	result   json.RawMessage
	message  string
	err      error
}

// executeJob 在调用方已领取的租约下执行 DSL。它不直接把 running 改为终态；
// 终态迁移、重试与审计由 RunWorkerOnce 统一完成。父 ctx 被取消（进程退出）
// 时返回 outcomeAborted 且不结束 Job，让租约过期后由恢复流程重试。
func (s *Service) executeJob(ctx context.Context, job domainautomation.Job, opts WorkerOptions) execOutcome {
	if ctx.Err() != nil {
		return execOutcome{kind: outcomeAborted, err: ctx.Err()}
	}
	program, err := domainautomation.ParseDSL(job.DSL)
	if err != nil {
		return execOutcome{kind: outcomeFailed, message: "stored dsl is invalid: " + err.Error()}
	}
	if err := program.ValidateInputs(job.Input); err != nil {
		return execOutcome{kind: outcomeFailed, message: err.Error()}
	}
	timeoutMS := job.TimeoutMS
	if timeoutMS <= 0 || timeoutMS > domainautomation.MaxTimeoutMS {
		return execOutcome{kind: outcomeFailed, message: fmt.Sprintf("job timeout must be between 1 and %d ms", domainautomation.MaxTimeoutMS)}
	}
	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	defer cancel()

	variables := make(map[string]any, len(program.Steps))
	progress := 0
	steps := len(program.Steps)

	// currentFailure 把 ctx 状态映射为执行结果。用户取消通过 cancel_requested
	// 协作检测，不通过 cancel() 注入；父 ctx 取消视为执行器退出而非任务失败。
	ctxFailure := func(stepIndex int) (execOutcome, bool) {
		if ctx.Err() != nil {
			return execOutcome{kind: outcomeAborted, progress: progress, err: ctx.Err()}, true
		}
		if execCtx.Err() != nil {
			if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
				return execOutcome{
					kind:     outcomeTimeout,
					progress: progress,
					message:  fmt.Sprintf("timed out after %dms at step %d", timeoutMS, stepIndex+1),
					err:      context.DeadlineExceeded,
				}, true
			}
			return execOutcome{kind: outcomeAborted, progress: progress, err: execCtx.Err()}, true
		}
		return execOutcome{}, false
	}

	for i, step := range program.Steps {
		if failure, failed := ctxFailure(i); failed {
			return failure
		}
		switch step.Op {
		case domainautomation.OpSet:
			value, err := resolveOperand(step.Value, variables, job.Input)
			if err != nil {
				return deterministicFailure(progress, err)
			}
			variables[step.Var] = value
		case domainautomation.OpAdd, domainautomation.OpSub, domainautomation.OpMul, domainautomation.OpDiv:
			left, err := resolveOperand(step.Left, variables, job.Input)
			if err != nil {
				return deterministicFailure(progress, err)
			}
			right, err := resolveOperand(step.Right, variables, job.Input)
			if err != nil {
				return deterministicFailure(progress, err)
			}
			leftNumber, leftOK := left.(float64)
			rightNumber, rightOK := right.(float64)
			if !leftOK || !rightOK {
				return deterministicFailure(progress, fmt.Errorf("step %d %s requires numeric operands", i+1, step.Op))
			}
			var result float64
			switch step.Op {
			case domainautomation.OpAdd:
				result = leftNumber + rightNumber
			case domainautomation.OpSub:
				result = leftNumber - rightNumber
			case domainautomation.OpMul:
				result = leftNumber * rightNumber
			case domainautomation.OpDiv:
				if rightNumber == 0 {
					return deterministicFailure(progress, fmt.Errorf("step %d division by zero", i+1))
				}
				result = leftNumber / rightNumber
			}
			if math.IsNaN(result) || math.IsInf(result, 0) || math.Abs(result) > domainautomation.MaxAbsNumber {
				return deterministicFailure(progress, fmt.Errorf("step %d %s result is outside the supported numeric range (|n| <= %g)", i+1, step.Op, domainautomation.MaxAbsNumber))
			}
			if result == 0 {
				result = 0 // normalize -0
			}
			if step.Var != "" {
				variables[step.Var] = result
			}
		case domainautomation.OpConcat:
			left, err := resolveOperand(step.Left, variables, job.Input)
			if err != nil {
				return deterministicFailure(progress, err)
			}
			right, err := resolveOperand(step.Right, variables, job.Input)
			if err != nil {
				return deterministicFailure(progress, err)
			}
			leftString, leftOK := left.(string)
			rightString, rightOK := right.(string)
			if !leftOK || !rightOK {
				return deterministicFailure(progress, fmt.Errorf("step %d concat requires string operands", i+1))
			}
			if len(leftString)+len(rightString) > domainautomation.MaxStringBytes {
				return deterministicFailure(progress, fmt.Errorf("step %d concat result exceeds %d bytes", i+1, domainautomation.MaxStringBytes))
			}
			if step.Var != "" {
				variables[step.Var] = leftString + rightString
			}
		case domainautomation.OpAssert:
			left, err := resolveOperand(step.Left, variables, job.Input)
			if err != nil {
				return deterministicFailure(progress, err)
			}
			right, err := resolveOperand(step.Right, variables, job.Input)
			if err != nil {
				return deterministicFailure(progress, err)
			}
			wantEqual := true
			if step.Equals != nil {
				wantEqual = *step.Equals
			}
			if scalarsEqual(left, right) != wantEqual {
				return deterministicFailure(progress, fmt.Errorf("step %d assertion failed", i+1))
			}
		case domainautomation.OpWait:
			waitOutcome := s.waitStep(ctx, execCtx, job, opts, progress, step.WaitMS())
			if waitOutcome.kind != 0 {
				return waitOutcome
			}
		case domainautomation.OpFail:
			message := domainautomation.DefaultFailMessage
			if step.Value != nil {
				if text, ok := step.Value.LiteralString(); ok {
					message = text
				}
			}
			if message == "" {
				message = domainautomation.DefaultFailMessage
			}
			return deterministicFailure(progress, errors.New(message))
		default:
			// ParseDSL 已拒绝未知 op；这里只是纵深防御。
			return deterministicFailure(progress, fmt.Errorf("step %d uses unsupported op %q", i+1, step.Op))
		}

		progress = int(int64(i+1) * 100 / int64(steps))
		checkpoint := s.checkpoint(ctx, job, opts, progress)
		if checkpoint.kind != 0 {
			return checkpoint
		}
		// 进度也纳入审计轨迹；审计失败不改变任务执行结果，但会被报告。
		s.workerAudit(ctx, job, "automation.job.progress", auditEffectAllow, auditSeverityInfo,
			"automation job progress updated", map[string]any{
				"progress": progress,
				"step":     i + 1,
				"attempt":  job.Attempt,
			}, opts)
	}

	if failure, failed := ctxFailure(steps - 1); failed {
		return failure
	}
	encoded, err := json.Marshal(map[string]any{"variables": variables})
	if err != nil {
		return deterministicFailure(progress, fmt.Errorf("encode result: %v", err))
	}
	if len(encoded) > domainautomation.MaxResultBytes {
		return deterministicFailure(progress, fmt.Errorf("result exceeds %d bytes", domainautomation.MaxResultBytes))
	}
	return execOutcome{kind: outcomeSucceeded, progress: 100, result: encoded}
}

func deterministicFailure(progress int, err error) execOutcome {
	return execOutcome{kind: outcomeFailed, progress: progress, message: err.Error(), err: err}
}

// checkpoint 把当前进度写入 Job 并读取 cancel_requested。它也是取消检查点。
func (s *Service) checkpoint(ctx context.Context, job domainautomation.Job, opts WorkerOptions, progress int) execOutcome {
	latest, err := s.store.HeartbeatJob(ctx, job.ID, opts.WorkerID, job.Attempt, progress, s.now())
	if err != nil {
		if ctx.Err() != nil {
			return execOutcome{kind: outcomeAborted, progress: progress, err: ctx.Err()}
		}
		if errors.Is(err, domainautomation.ErrLeaseLost) {
			return execOutcome{kind: outcomeLeaseLost, progress: progress, err: err}
		}
		return execOutcome{kind: outcomeStoreError, progress: progress, err: err}
	}
	if latest.CancelRequested {
		return execOutcome{kind: outcomeCanceled, progress: progress, message: "canceled by request"}
	}
	return execOutcome{}
}

// waitStep 执行 wait，按 CancelPollInterval 检查取消与进度。返回 kind==0 表示
// 等待完成；其余返回值与 executeJob 的 outcomeKind 对齐。
func (s *Service) waitStep(parent context.Context, execCtx context.Context, job domainautomation.Job, opts WorkerOptions, progress int, waitMS int64) execOutcome {
	if check := s.checkpoint(parent, job, opts, progress); check.kind != 0 {
		return check
	}
	if waitMS <= 0 {
		return execOutcome{}
	}
	timer := time.NewTimer(time.Duration(waitMS) * time.Millisecond)
	defer timer.Stop()
	interval := opts.CancelPollInterval
	if interval <= 0 {
		interval = defaultCancelPollInterval
	}
	if interval > time.Duration(waitMS)*time.Millisecond {
		interval = time.Duration(waitMS) * time.Millisecond
	}
	if interval <= 0 {
		interval = time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-parent.Done():
			return execOutcome{kind: outcomeAborted, progress: progress, err: parent.Err()}
		case <-execCtx.Done():
			if parent.Err() != nil {
				return execOutcome{kind: outcomeAborted, progress: progress, err: parent.Err()}
			}
			if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
				stepTimeout := job.TimeoutMS
				return execOutcome{
					kind:     outcomeTimeout,
					progress: progress,
					message:  fmt.Sprintf("timed out after %dms during wait", stepTimeout),
					err:      context.DeadlineExceeded,
				}
			}
			return execOutcome{kind: outcomeAborted, progress: progress, err: execCtx.Err()}
		case <-timer.C:
			return execOutcome{}
		case <-ticker.C:
			if check := s.checkpoint(parent, job, opts, progress); check.kind != 0 {
				return check
			}
		}
	}
}

func resolveOperand(operand *domainautomation.Operand, variables map[string]any, inputs map[string]domainautomation.InputValue) (any, error) {
	if operand == nil {
		return nil, errors.New("missing operand")
	}
	if value, ok := operand.LiteralString(); ok {
		return value, nil
	}
	if value, ok := operand.LiteralNumber(); ok {
		return value, nil
	}
	if value, ok := operand.LiteralBool(); ok {
		return value, nil
	}
	if name, ok := operand.VarName(); ok {
		value, exists := variables[name]
		if !exists {
			return nil, fmt.Errorf("undefined variable %q", name)
		}
		return value, nil
	}
	if name, ok := operand.InputName(); ok {
		value, exists := inputs[name]
		if !exists {
			return nil, fmt.Errorf("missing input %q", name)
		}
		return value, nil
	}
	return nil, errors.New("unsupported operand")
}

func scalarsEqual(left, right any) bool {
	switch leftValue := left.(type) {
	case string:
		rightValue, ok := right.(string)
		return ok && leftValue == rightValue
	case float64:
		rightValue, ok := right.(float64)
		return ok && leftValue == rightValue
	case bool:
		rightValue, ok := right.(bool)
		return ok && leftValue == rightValue
	default:
		return false
	}
}
