package release

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// DefaultChain 是默认环境晋级顺序：test → staging → prod，禁止跳级。
var DefaultChain = []string{"test", "staging", "prod"}

// knownEnvironments 是允许的环境名集合。
var knownEnvironments = map[string]bool{"test": true, "staging": true, "prod": true}

// ParseChain 解析逗号分隔的环境链；空字符串返回默认链。
// 可显式配置为 "prod" 等以允许直接提升，但默认绝不允许跳过前置环境。
func ParseChain(spec string) ([]string, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return append([]string(nil), DefaultChain...), nil
	}
	seen := make(map[string]bool)
	var chain []string
	for _, token := range strings.Split(spec, ",") {
		env := strings.TrimSpace(token)
		if !knownEnvironments[env] {
			return nil, fmt.Errorf("unknown environment %q in chain (allowed: test, staging, prod)", token)
		}
		if seen[env] {
			return nil, fmt.Errorf("duplicate environment %q in chain", env)
		}
		seen[env] = true
		chain = append(chain, env)
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("environment chain must not be empty")
	}
	return chain, nil
}

// validateEnvironment 校验环境名并返回它在晋级链中的位置。
func validateEnvironment(env string, chain []string) (int, error) {
	if !knownEnvironments[env] {
		return -1, fmt.Errorf("unknown environment %q (allowed: test, staging, prod)", env)
	}
	for i, name := range chain {
		if name == env {
			return i, nil
		}
	}
	return -1, fmt.Errorf("environment %q is not part of configured chain %s", env, strings.Join(chain, ","))
}

// normalizeOperator 要求操作者身份显式且非空。
func normalizeOperator(value string) (string, error) {
	operator := strings.TrimSpace(value)
	if operator == "" {
		return "", fmt.Errorf("operator is required (--operator or RELEASE_OPERATOR)")
	}
	return operator, nil
}

// nowUTC 返回当前时间；测试可注入固定时钟。
func nowUTC(now func() time.Time) time.Time {
	if now != nil {
		return now().UTC()
	}
	return time.Now().UTC()
}

// loadEnvironment 读取环境状态；文件不存在时返回空环境。
// 历史序号必须连续，当前版本和摘要必须与最后一条记录一致，防止手工破坏状态。
func (s *Store) loadEnvironment(env string) (*EnvironmentState, error) {
	state := &EnvironmentState{
		SchemaVersion: SchemaVersion,
		Environment:   env,
		History:       []PromotionRecord{},
	}
	raw, err := os.ReadFile(s.PromotionPath(env))
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read promotion state for %s: %w", env, err)
	}
	if err := json.Unmarshal(raw, state); err != nil {
		return nil, fmt.Errorf("parse promotion state for %s: %w", env, err)
	}
	if state.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("promotion state %s has unsupported schemaVersion %d", env, state.SchemaVersion)
	}
	if state.Environment != env {
		return nil, fmt.Errorf("promotion state file for %s declares environment %q", env, state.Environment)
	}
	if state.History == nil {
		state.History = []PromotionRecord{}
	}
	for i := range state.History {
		if state.History[i].Sequence != i+1 {
			return nil, fmt.Errorf("promotion state %s: history sequence is not contiguous at index %d", env, i)
		}
		if state.History[i].Action != ActionPromote && state.History[i].Action != ActionRollback {
			return nil, fmt.Errorf("promotion state %s: history entry %d has unknown action %q", env, i+1, state.History[i].Action)
		}
	}
	if len(state.History) == 0 {
		if state.CurrentVersion != "" || state.CurrentDigest != "" {
			return nil, fmt.Errorf("promotion state %s has a current version without history", env)
		}
		return state, nil
	}
	last := state.History[len(state.History)-1]
	if last.Version != state.CurrentVersion || last.ArtifactDigest != state.CurrentDigest {
		return nil, fmt.Errorf("promotion state %s: current version/digest does not match the last history entry", env)
	}
	return state, nil
}

// saveEnvironment 原子写入环境状态文件。
func (s *Store) saveEnvironment(state *EnvironmentState) error {
	data, err := marshalJSONIndent(state)
	if err != nil {
		return fmt.Errorf("encode promotion state for %s: %w", state.Environment, err)
	}
	if err := atomicWriteFile(s.PromotionPath(state.Environment), data, 0o644); err != nil {
		return fmt.Errorf("write promotion state for %s: %w", state.Environment, err)
	}
	return nil
}

// loadYanked 读取 yank 记录；文件不存在时返回空集合。
func (s *Store) loadYanked() (*YankedState, error) {
	state := &YankedState{SchemaVersion: SchemaVersion, Yanked: []YankRecord{}}
	raw, err := os.ReadFile(s.YankedPath())
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read yank state: %w", err)
	}
	if err := json.Unmarshal(raw, state); err != nil {
		return nil, fmt.Errorf("parse yank state: %w", err)
	}
	if state.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("yank state has unsupported schemaVersion %d", state.SchemaVersion)
	}
	if state.Yanked == nil {
		state.Yanked = []YankRecord{}
	}
	return state, nil
}

// isYanked 判断版本是否已被撤回。
func isYanked(state *YankedState, version string) bool {
	for _, item := range state.Yanked {
		if item.Version == version {
			return true
		}
	}
	return false
}

// promotionGate 实现提升/回退目标环境的门禁：
// test 仅用于开发验证，允许 skipped 扫描和 dirty 构建；staging/prod 要求扫描 passed 且构建洁净。
func promotionGate(m *Manifest, env string) error {
	switch env {
	case "test":
		if m.Scan.Status != ScanStatusPassed && m.Scan.Status != ScanStatusSkipped {
			return fmt.Errorf("cannot promote to test: unsupported scan.status %q", m.Scan.Status)
		}
		return nil
	case "staging", "prod":
		if m.Scan.Status != ScanStatusPassed {
			return fmt.Errorf("cannot promote to %s: scan.status must be passed, got %q (dev-only skipped scans cannot reach %s)", env, m.Scan.Status, env)
		}
		if m.Dirty {
			return fmt.Errorf("cannot promote to %s: artifact was built from a dirty tree (dirty=true)", env)
		}
		return nil
	default:
		return fmt.Errorf("unknown environment %q", env)
	}
}

// PromoteOptions 控制一次环境提升。
type PromoteOptions struct {
	Store    *Store
	Env      string
	Version  string
	Operator string
	Reason   string
	Chain    []string
	Trust    VerifyOptions
	Now      func() time.Time
}

// PromoteResult 是提升或回退的结果；Changed=false 表示幂等无操作。
type PromoteResult struct {
	Environment     string
	Version         string
	PreviousVersion string
	ArtifactDigest  string
	SignatureKeyID  string
	ScanStatus      string
	Changed         bool
	Record          *PromotionRecord
}

// Promote 在仓库锁内校验制品签名、扫描门禁、yank 状态和前置环境，然后原子写入环境记录。
// 相同版本已在目标环境且制品摘要一致时幂等返回 Changed=false；不覆盖不可变制品。
func Promote(opts PromoteOptions) (*PromoteResult, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("release store is required")
	}
	chain := opts.Chain
	if len(chain) == 0 {
		chain = DefaultChain
	}
	envIndex, err := validateEnvironment(opts.Env, chain)
	if err != nil {
		return nil, err
	}
	operator, err := normalizeOperator(opts.Operator)
	if err != nil {
		return nil, err
	}
	version, err := NormalizeVersion(opts.Version)
	if err != nil {
		return nil, err
	}
	unlock, err := opts.Store.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	artifactDir := opts.Store.ArtifactDir(version)
	if info, err := os.Stat(artifactDir); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("artifact version %s not found in store %s", version, opts.Store.Dir)
		}
		return nil, fmt.Errorf("stat artifact version %s: %w", version, err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("artifact version %s path is not a directory", version)
	}
	verified, err := VerifyArtifact(artifactDir, opts.Trust)
	if err != nil {
		return nil, fmt.Errorf("verify version %s: %w", version, err)
	}
	manifest := &verified.Manifest
	if err := promotionGate(manifest, opts.Env); err != nil {
		return nil, err
	}
	yanked, err := opts.Store.loadYanked()
	if err != nil {
		return nil, err
	}
	if isYanked(yanked, version) {
		return nil, fmt.Errorf("version %s is yanked and cannot be promoted", version)
	}
	state, err := opts.Store.loadEnvironment(opts.Env)
	if err != nil {
		return nil, err
	}
	if state.CurrentVersion != "" && state.CurrentVersion == version {
		if state.CurrentDigest != verified.Digest {
			return nil, fmt.Errorf("environment %s already records version %s with a different artifact digest; refusing", opts.Env, version)
		}
		return &PromoteResult{
			Environment:     opts.Env,
			Version:         version,
			PreviousVersion: version,
			ArtifactDigest:  verified.Digest,
			SignatureKeyID:  verified.KeyID,
			ScanStatus:      manifest.Scan.Status,
			Changed:         false,
		}, nil
	}
	if envIndex > 0 {
		predecessorEnv := chain[envIndex-1]
		predecessor, err := opts.Store.loadEnvironment(predecessorEnv)
		if err != nil {
			return nil, err
		}
		if predecessor.CurrentVersion != version {
			return nil, fmt.Errorf("cannot promote %s to %s: predecessor environment %s is at %q, expected %s (environment skipping is forbidden by chain %s)", version, opts.Env, predecessorEnv, predecessor.CurrentVersion, version, strings.Join(chain, " -> "))
		}
		if predecessor.CurrentDigest != verified.Digest {
			return nil, fmt.Errorf("cannot promote %s to %s: predecessor environment %s records a different artifact digest", version, opts.Env, predecessorEnv)
		}
	}
	at := nowUTC(opts.Now).Format(time.RFC3339)
	record := PromotionRecord{
		Sequence:        len(state.History) + 1,
		Action:          ActionPromote,
		Version:         version,
		PreviousVersion: state.CurrentVersion,
		ArtifactDigest:  verified.Digest,
		SignatureKeyID:  verified.KeyID,
		ScanStatus:      manifest.Scan.Status,
		Operator:        operator,
		At:              at,
		Reason:          strings.TrimSpace(opts.Reason),
	}
	previous := state.CurrentVersion
	state.History = append(state.History, record)
	state.CurrentVersion = version
	state.CurrentDigest = verified.Digest
	state.UpdatedAt = at
	if err := opts.Store.saveEnvironment(state); err != nil {
		return nil, err
	}
	return &PromoteResult{
		Environment:     opts.Env,
		Version:         version,
		PreviousVersion: previous,
		ArtifactDigest:  verified.Digest,
		SignatureKeyID:  verified.KeyID,
		ScanStatus:      manifest.Scan.Status,
		Changed:         true,
		Record:          &record,
	}, nil
}

// RollbackOptions 控制一次环境回退。
type RollbackOptions struct {
	Store     *Store
	Env       string
	ToVersion string
	Operator  string
	Reason    string
	Chain     []string
	Trust     VerifyOptions
	Now       func() time.Time
}

// Rollback 将环境回退到曾经成功提升到该环境的版本。
// 目标必须存在于仓库、签名有效、未被 yank、通过当前门禁，并记录当前版本、操作者与原因。
func Rollback(opts RollbackOptions) (*PromoteResult, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("release store is required")
	}
	chain := opts.Chain
	if len(chain) == 0 {
		chain = DefaultChain
	}
	if _, err := validateEnvironment(opts.Env, chain); err != nil {
		return nil, err
	}
	operator, err := normalizeOperator(opts.Operator)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(opts.Reason)
	if reason == "" {
		return nil, fmt.Errorf("rollback requires a non-empty reason")
	}
	version, err := NormalizeVersion(opts.ToVersion)
	if err != nil {
		return nil, err
	}
	unlock, err := opts.Store.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	state, err := opts.Store.loadEnvironment(opts.Env)
	if err != nil {
		return nil, err
	}
	if state.CurrentVersion == "" {
		return nil, fmt.Errorf("environment %s has no current version; nothing to roll back", opts.Env)
	}
	artifactDir := opts.Store.ArtifactDir(version)
	if info, err := os.Stat(artifactDir); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("artifact version %s not found in store %s", version, opts.Store.Dir)
		}
		return nil, fmt.Errorf("stat artifact version %s: %w", version, err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("artifact version %s path is not a directory", version)
	}
	yanked, err := opts.Store.loadYanked()
	if err != nil {
		return nil, err
	}
	if isYanked(yanked, version) {
		return nil, fmt.Errorf("version %s is yanked and cannot be a rollback target", version)
	}
	verified, err := VerifyArtifact(artifactDir, opts.Trust)
	if err != nil {
		return nil, fmt.Errorf("verify version %s: %w", version, err)
	}
	manifest := &verified.Manifest
	if err := promotionGate(manifest, opts.Env); err != nil {
		return nil, err
	}
	previouslyPromoted := false
	for _, item := range state.History {
		if item.Version == version && item.Action == ActionPromote {
			previouslyPromoted = true
			break
		}
	}
	if !previouslyPromoted {
		return nil, fmt.Errorf("version %s was never promoted to %s; rollback only returns to a version previously deployed in that environment", version, opts.Env)
	}
	if state.CurrentVersion == version {
		return &PromoteResult{
			Environment:     opts.Env,
			Version:         version,
			PreviousVersion: version,
			ArtifactDigest:  verified.Digest,
			SignatureKeyID:  verified.KeyID,
			ScanStatus:      manifest.Scan.Status,
			Changed:         false,
		}, nil
	}
	at := nowUTC(opts.Now).Format(time.RFC3339)
	record := PromotionRecord{
		Sequence:        len(state.History) + 1,
		Action:          ActionRollback,
		Version:         version,
		PreviousVersion: state.CurrentVersion,
		ArtifactDigest:  verified.Digest,
		SignatureKeyID:  verified.KeyID,
		ScanStatus:      manifest.Scan.Status,
		Operator:        operator,
		At:              at,
		Reason:          reason,
	}
	previous := state.CurrentVersion
	state.History = append(state.History, record)
	state.CurrentVersion = version
	state.CurrentDigest = verified.Digest
	state.UpdatedAt = at
	if err := opts.Store.saveEnvironment(state); err != nil {
		return nil, err
	}
	return &PromoteResult{
		Environment:     opts.Env,
		Version:         version,
		PreviousVersion: previous,
		ArtifactDigest:  verified.Digest,
		SignatureKeyID:  verified.KeyID,
		ScanStatus:      manifest.Scan.Status,
		Changed:         true,
		Record:          &record,
	}, nil
}

// YankOptions 控制一次版本撤回。
type YankOptions struct {
	Store    *Store
	Version  string
	Operator string
	Reason   string
	Now      func() time.Time
}

// Yank 把版本加入永久撤回列表；若任何环境当前正在使用该版本则拒绝。
// 撤回后该版本不能继续提升，也不能作为回退目标。
func Yank(opts YankOptions) error {
	if opts.Store == nil {
		return fmt.Errorf("release store is required")
	}
	version, err := NormalizeVersion(opts.Version)
	if err != nil {
		return err
	}
	operator, err := normalizeOperator(opts.Operator)
	if err != nil {
		return err
	}
	reason := strings.TrimSpace(opts.Reason)
	if reason == "" {
		return fmt.Errorf("yank requires a non-empty reason")
	}
	unlock, err := opts.Store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	yanked, err := opts.Store.loadYanked()
	if err != nil {
		return err
	}
	if isYanked(yanked, version) {
		return fmt.Errorf("version %s is already yanked", version)
	}
	for _, env := range DefaultChain {
		state, err := opts.Store.loadEnvironment(env)
		if err != nil {
			return err
		}
		if state.CurrentVersion == version {
			return fmt.Errorf("cannot yank version %s: it is currently promoted in environment %s; roll back or promote another version first", version, env)
		}
	}
	record := YankRecord{
		Version:  version,
		Reason:   reason,
		Operator: operator,
		At:       nowUTC(opts.Now).Format(time.RFC3339),
	}
	yanked.Yanked = append(yanked.Yanked, record)
	data, err := marshalJSONIndent(yanked)
	if err != nil {
		return fmt.Errorf("encode yank state: %w", err)
	}
	if err := atomicWriteFile(opts.Store.YankedPath(), data, 0o644); err != nil {
		return fmt.Errorf("write yank state: %w", err)
	}
	return nil
}

// Status 汇总指定环境链的当前版本、历史和 yank 列表；缺失的状态按空环境输出。
func Status(store *Store, chain []string) (*StatusReport, error) {
	if store == nil {
		return nil, fmt.Errorf("release store is required")
	}
	if len(chain) == 0 {
		chain = DefaultChain
	}
	report := &StatusReport{SchemaVersion: SchemaVersion, Environments: []EnvironmentState{}, Yanked: []YankRecord{}}
	for _, env := range chain {
		if !knownEnvironments[env] {
			return nil, fmt.Errorf("unknown environment %q (allowed: test, staging, prod)", env)
		}
		state, err := store.loadEnvironment(env)
		if err != nil {
			return nil, err
		}
		report.Environments = append(report.Environments, *state)
	}
	yanked, err := store.loadYanked()
	if err != nil {
		return nil, err
	}
	report.Yanked = yanked.Yanked
	return report, nil
}
