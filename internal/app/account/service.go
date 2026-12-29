// Package account 提供本地账号、口令登录与登录会话的应用服务（DEF-053）。
package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	domainaccount "github.com/huzibaile/metaweave/internal/domain/account"
	"github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/permission"
)

// 口令与会话策略（DEF-053）。
const (
	// MinPasswordLength 是口令最小长度（按字符计）。
	MinPasswordLength = 10
	// DefaultSessionTTL 是登录会话默认有效期。
	DefaultSessionTTL = 8 * time.Hour
	// DefaultMaxFailures 是连续失败锁定阈值。
	DefaultMaxFailures = 5
	// DefaultLockDuration 是失败锁定时长。
	DefaultLockDuration = 15 * time.Minute
)

// 常见错误。
var (
	ErrInvalidCredentials     = errors.New("account: invalid credentials")
	ErrLocked                 = errors.New("account: account is temporarily locked")
	ErrDisabled               = errors.New("account: account is disabled")
	ErrInvalidInput           = errors.New("account: invalid input")
	ErrInvalidUsername        = errors.New("account: invalid username")
	ErrWeakPassword           = errors.New("account: weak password")
	ErrNotFound               = errors.New("account: not found")
	ErrUsernameTaken          = errors.New("account: username already taken")
	ErrTokenIssuerUnavailable = errors.New("account: token issuer unavailable")
)

// Repository 是本地账号与登录会话的持久化接口。
type Repository interface {
	Create(ctx context.Context, a *domainaccount.Account) error
	GetByUsername(ctx context.Context, username string) (*domainaccount.Account, error)
	GetByPrincipalID(ctx context.Context, principalID string) (*domainaccount.Account, error)
	SetPasswordHash(ctx context.Context, principalID, hash string, at time.Time) error
	RecordLoginFailure(ctx context.Context, principalID string, failed int, lockedUntil *time.Time, at time.Time) error
	RecordLoginSuccess(ctx context.Context, principalID string, at time.Time) error
	SetDisabledAt(ctx context.Context, principalID string, disabledAt *time.Time, at time.Time) error
	Unlock(ctx context.Context, principalID string, at time.Time) error
	CreateSession(ctx context.Context, s *domainaccount.Session) error
	RevokeSession(ctx context.Context, sessionID string, at time.Time) error
	RevokeAllSessions(ctx context.Context, principalID string, at time.Time) (int64, error)
	SessionValid(ctx context.Context, sessionID, principalID string, now time.Time) (bool, error)
	PrincipalUsable(ctx context.Context, principalID string) (bool, error)
}

// PrincipalCreator 创建账号对应的主体；由权限服务实现。
type PrincipalCreator interface {
	CreatePrincipal(ctx context.Context, p domain.Principal) (*domain.Principal, error)
}

// TokenIssuer 为一次登录会话签发令牌（jti = sessionID）。
type TokenIssuer func(principalID, sessionID string, expiresAt time.Time) (string, error)

// AuditWriter 记录账号与登录审计。
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Option 定制 Service。
type Option func(*Service)

// WithNow 替换时钟（测试用）。
func WithNow(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithSessionTTL 设置登录会话有效期。
func WithSessionTTL(ttl time.Duration) Option { return func(s *Service) { s.sessionTTL = ttl } }

// WithLockPolicy 设置失败阈值与锁定时长。
func WithLockPolicy(maxFailures int, duration time.Duration) Option {
	return func(s *Service) {
		if maxFailures > 0 {
			s.maxFailures = maxFailures
		}
		if duration > 0 {
			s.lockDuration = duration
		}
	}
}

// WithAudit 设置审计写入器。
func WithAudit(w AuditWriter) Option { return func(s *Service) { s.audit = w } }

// Service 编排本地账号、口令登录与会话。
type Service struct {
	repo         Repository
	principals   PrincipalCreator
	issueToken   TokenIssuer
	now          func() time.Time
	sessionTTL   time.Duration
	maxFailures  int
	lockDuration time.Duration
	audit        AuditWriter
}

// NewService 创建本地账号服务。
func NewService(repo Repository, principals PrincipalCreator, issueToken TokenIssuer, opts ...Option) *Service {
	s := &Service{
		repo:         repo,
		principals:   principals,
		issueToken:   issueToken,
		now:          time.Now,
		sessionTTL:   DefaultSessionTTL,
		maxFailures:  DefaultMaxFailures,
		lockDuration: DefaultLockDuration,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// LoginResult 是一次口令登录的结果。
type LoginResult struct {
	Token       string    `json:"token"`
	ExpiresAt   time.Time `json:"expiresAt"`
	PrincipalID string    `json:"principalId"`
	Username    string    `json:"username"`
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,63}$`)

// NormalizeUsername 归一化用户名：去空白、转小写。
func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// ValidatePassword 校验口令策略（10～256 字符）。
func ValidatePassword(password string) error {
	if len([]rune(password)) < MinPasswordLength {
		return fmt.Errorf("%w: 口令至少 %d 个字符", ErrWeakPassword, MinPasswordLength)
	}
	if len(password) > 256 {
		return fmt.Errorf("%w: 口令最多 256 个字符", ErrWeakPassword)
	}
	return nil
}

// CreateAccount 创建本地账号及其对应主体（user）。
func (s *Service) CreateAccount(ctx context.Context, username, name, email, password string) (*domain.Principal, error) {
	username = NormalizeUsername(username)
	if !usernamePattern.MatchString(username) {
		return nil, fmt.Errorf("%w: 用户名为 3-64 位小写字母、数字或 . _ -，且以字母或数字开头", ErrInvalidUsername)
	}
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	existing, err := s.repo.GetByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, ErrUsernameTaken
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if strings.TrimSpace(name) == "" {
		name = username
	}
	principal, err := s.principals.CreatePrincipal(ctx, domain.Principal{
		Kind:   domain.PrincipalKindUser,
		Name:   strings.TrimSpace(name),
		Email:  strings.TrimSpace(email),
		Active: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create account principal: %w", err)
	}
	acct := &domainaccount.Account{
		PrincipalID:       principal.ID,
		Username:          username,
		PasswordHash:      hash,
		PasswordChangedAt: now,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := s.repo.Create(ctx, acct); err != nil {
		return nil, err
	}
	s.auditWrite(ctx, "system", "auth.account.create", principal.ID, map[string]any{"username": username})
	return principal, nil
}

func (s *Service) accountByUsername(ctx context.Context, username string) (*domainaccount.Account, error) {
	acct, err := s.repo.GetByUsername(ctx, NormalizeUsername(username))
	if err != nil {
		return nil, err
	}
	if acct == nil {
		return nil, ErrNotFound
	}
	return acct, nil
}

// SetPassword 更新口令并吊销该账号的全部登录会话。
func (s *Service) SetPassword(ctx context.Context, username, password string) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	acct, err := s.accountByUsername(ctx, username)
	if err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	now := s.now()
	if err := s.repo.SetPasswordHash(ctx, acct.PrincipalID, hash, now); err != nil {
		return err
	}
	if _, err := s.repo.RevokeAllSessions(ctx, acct.PrincipalID, now); err != nil {
		return err
	}
	s.auditWrite(ctx, "system", "auth.account.password_change", acct.PrincipalID, map[string]any{"username": acct.Username})
	return nil
}

// SetDisabled 禁用或启用账号；禁用时吊销全部登录会话。
func (s *Service) SetDisabled(ctx context.Context, username string, disabled bool) error {
	acct, err := s.accountByUsername(ctx, username)
	if err != nil {
		return err
	}
	now := s.now()
	var disabledAt *time.Time
	if disabled {
		disabledAt = &now
	}
	if err := s.repo.SetDisabledAt(ctx, acct.PrincipalID, disabledAt, now); err != nil {
		return err
	}
	if disabled {
		if _, err := s.repo.RevokeAllSessions(ctx, acct.PrincipalID, now); err != nil {
			return err
		}
	}
	action := "auth.account.enable"
	if disabled {
		action = "auth.account.disable"
	}
	s.auditWrite(ctx, "system", action, acct.PrincipalID, map[string]any{"username": acct.Username})
	return nil
}

// Unlock 清除失败计数与锁定窗口。
func (s *Service) Unlock(ctx context.Context, username string) error {
	acct, err := s.accountByUsername(ctx, username)
	if err != nil {
		return err
	}
	if err := s.repo.Unlock(ctx, acct.PrincipalID, s.now()); err != nil {
		return err
	}
	s.auditWrite(ctx, "system", "auth.account.unlock", acct.PrincipalID, map[string]any{"username": acct.Username})
	return nil
}

// RevokeSessions 吊销账号的全部登录会话，返回吊销数量。
func (s *Service) RevokeSessions(ctx context.Context, username string) (int64, error) {
	acct, err := s.accountByUsername(ctx, username)
	if err != nil {
		return 0, err
	}
	n, err := s.repo.RevokeAllSessions(ctx, acct.PrincipalID, s.now())
	if err != nil {
		return 0, err
	}
	s.auditWrite(ctx, "system", "auth.account.revoke_sessions", acct.PrincipalID, map[string]any{"username": acct.Username, "revoked": n})
	return n, nil
}

// Login 校验口令并创建登录会话，返回带 jti 的会话令牌。
// 失败尝试计入锁定阈值；成功时清空计数并写入最后登录时间。
func (s *Service) Login(ctx context.Context, username, password, userAgent string) (*LoginResult, error) {
	normalized := NormalizeUsername(username)
	if normalized == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	acct, err := s.repo.GetByUsername(ctx, normalized)
	if err != nil {
		return nil, err
	}
	if acct == nil {
		// 等时校验，降低用户名枚举的时序差异。
		_ = verifyPassword(dummyHash(), password)
		s.auditWrite(ctx, "anonymous", "auth.login.failure", "", map[string]any{"username": normalized, "reason": "unknown_user"})
		return nil, ErrInvalidCredentials
	}
	if acct.Disabled() {
		s.auditWrite(ctx, "anonymous", "auth.login.failure", acct.PrincipalID, map[string]any{"username": normalized, "reason": "disabled"})
		return nil, ErrDisabled
	}
	now := s.now()
	if acct.Locked(now) {
		s.auditWrite(ctx, "anonymous", "auth.login.failure", acct.PrincipalID, map[string]any{"username": normalized, "reason": "locked"})
		return nil, ErrLocked
	}
	if !verifyPassword(acct.PasswordHash, password) {
		failed := acct.FailedAttempts + 1
		var lockedUntil *time.Time
		if failed >= s.maxFailures {
			until := now.Add(s.lockDuration)
			lockedUntil = &until
			failed = 0
		}
		if err := s.repo.RecordLoginFailure(ctx, acct.PrincipalID, failed, lockedUntil, now); err != nil {
			return nil, err
		}
		s.auditWrite(ctx, "anonymous", "auth.login.failure", acct.PrincipalID, map[string]any{"username": normalized, "reason": "bad_password"})
		if lockedUntil != nil {
			return nil, ErrLocked
		}
		return nil, ErrInvalidCredentials
	}
	if s.issueToken == nil {
		return nil, ErrTokenIssuerUnavailable
	}
	if err := s.repo.RecordLoginSuccess(ctx, acct.PrincipalID, now); err != nil {
		return nil, err
	}
	sessionID := uuid.NewString()
	expiresAt := now.Add(s.sessionTTL)
	session := &domainaccount.Session{
		ID:          sessionID,
		PrincipalID: acct.PrincipalID,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
		UserAgent:   truncate(userAgent, 512),
	}
	if err := s.repo.CreateSession(ctx, session); err != nil {
		return nil, err
	}
	token, err := s.issueToken(acct.PrincipalID, sessionID, expiresAt)
	if err != nil {
		return nil, fmt.Errorf("issue session token: %w", err)
	}
	s.auditWrite(ctx, acct.PrincipalID, "auth.login.success", acct.PrincipalID, map[string]any{
		"username": acct.Username, "sessionId": sessionID, "expiresAt": expiresAt.UTC().Format(time.RFC3339),
	})
	return &LoginResult{Token: token, ExpiresAt: expiresAt, PrincipalID: acct.PrincipalID, Username: acct.Username}, nil
}

// Logout 吊销一个登录会话。
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	return s.repo.RevokeSession(ctx, sessionID, s.now())
}

// VerifyPrincipal 供认证器校验：带 jti 的令牌要求会话仍有效；无 jti 的预签发令牌
// 保持向后兼容（仅要求主体/本地账号未被禁用）。
func (s *Service) VerifyPrincipal(ctx context.Context, principalID, sessionID string) (bool, error) {
	if sessionID != "" {
		return s.repo.SessionValid(ctx, sessionID, principalID, s.now())
	}
	return s.repo.PrincipalUsable(ctx, principalID)
}

func truncate(value string, max int) string {
	r := []rune(value)
	if len(r) <= max {
		return value
	}
	return string(r[:max])
}

func (s *Service) auditWrite(ctx context.Context, principalID, action, resourceID string, after map[string]any) {
	if s.audit == nil {
		return
	}
	record := audit.Record{
		ID:           uuid.NewString(),
		Timestamp:    s.now().UTC(),
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: "mw_local_account",
		ResourceID:   resourceID,
		Effect:       audit.EffectAllow,
		After:        after,
		Message:      "本地账号与登录",
	}
	if err := s.audit.Write(ctx, record); err != nil {
		slog.Error("account audit write failed", "action", action, "error", err)
	}
}
