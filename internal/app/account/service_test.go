package account

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	domainaccount "github.com/huzibaile/metaweave/internal/domain/account"
	domain "github.com/huzibaile/metaweave/internal/domain/permission"
)

type memRepo struct {
	accounts map[string]*domainaccount.Account
	sessions map[string]*domainaccount.Session
}

func newMemRepo() *memRepo {
	return &memRepo{accounts: map[string]*domainaccount.Account{}, sessions: map[string]*domainaccount.Session{}}
}

func (m *memRepo) Create(_ context.Context, a *domainaccount.Account) error {
	for _, existing := range m.accounts {
		if strings.EqualFold(existing.Username, a.Username) {
			return ErrUsernameTaken
		}
	}
	copy := *a
	m.accounts[a.PrincipalID] = &copy
	return nil
}
func (m *memRepo) GetByUsername(_ context.Context, username string) (*domainaccount.Account, error) {
	for _, a := range m.accounts {
		if strings.EqualFold(a.Username, username) {
			copy := *a
			return &copy, nil
		}
	}
	return nil, nil
}
func (m *memRepo) GetByPrincipalID(_ context.Context, id string) (*domainaccount.Account, error) {
	a, ok := m.accounts[id]
	if !ok {
		return nil, nil
	}
	copy := *a
	return &copy, nil
}
func (m *memRepo) SetPasswordHash(_ context.Context, id, hash string, at time.Time) error {
	a, ok := m.accounts[id]
	if !ok {
		return ErrNotFound
	}
	a.PasswordHash, a.PasswordChangedAt, a.UpdatedAt = hash, at, at
	a.FailedAttempts, a.LockedUntil = 0, nil
	return nil
}
func (m *memRepo) RecordLoginFailure(_ context.Context, id string, failed int, lockedUntil *time.Time, at time.Time) error {
	a := m.accounts[id]
	a.FailedAttempts, a.LockedUntil, a.UpdatedAt = failed, lockedUntil, at
	return nil
}
func (m *memRepo) RecordLoginSuccess(_ context.Context, id string, at time.Time) error {
	a := m.accounts[id]
	a.FailedAttempts, a.LockedUntil, a.LastLoginAt, a.UpdatedAt = 0, nil, &at, at
	return nil
}
func (m *memRepo) SetDisabledAt(_ context.Context, id string, disabledAt *time.Time, at time.Time) error {
	a := m.accounts[id]
	a.DisabledAt, a.UpdatedAt = disabledAt, at
	return nil
}
func (m *memRepo) Unlock(_ context.Context, id string, at time.Time) error {
	a := m.accounts[id]
	a.FailedAttempts, a.LockedUntil, a.UpdatedAt = 0, nil, at
	return nil
}
func (m *memRepo) CreateSession(_ context.Context, s *domainaccount.Session) error {
	copy := *s
	m.sessions[s.ID] = &copy
	return nil
}
func (m *memRepo) RevokeSession(_ context.Context, id string, at time.Time) error {
	if s, ok := m.sessions[id]; ok && s.RevokedAt == nil {
		s.RevokedAt = &at
	}
	return nil
}
func (m *memRepo) RevokeAllSessions(_ context.Context, principalID string, at time.Time) (int64, error) {
	var n int64
	for _, s := range m.sessions {
		if s.PrincipalID == principalID && s.RevokedAt == nil {
			s.RevokedAt = &at
			n++
		}
	}
	return n, nil
}
func (m *memRepo) SessionValid(_ context.Context, sessionID, principalID string, now time.Time) (bool, error) {
	s, ok := m.sessions[sessionID]
	if !ok || s.PrincipalID != principalID || s.RevokedAt != nil || !now.Before(s.ExpiresAt) {
		return false, nil
	}
	a, ok := m.accounts[principalID]
	if !ok || a.DisabledAt != nil {
		return false, nil
	}
	return true, nil
}
func (m *memRepo) PrincipalUsable(_ context.Context, principalID string) (bool, error) {
	if a, ok := m.accounts[principalID]; ok {
		return a.DisabledAt == nil, nil
	}
	return true, nil
}

type memPrincipals struct{ created []domain.Principal }

func (m *memPrincipals) CreatePrincipal(_ context.Context, p domain.Principal) (*domain.Principal, error) {
	p.ID = uuid.NewString()
	m.created = append(m.created, p)
	copy := p
	return &copy, nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTestService(t *testing.T) (*Service, *memRepo, *clock) {
	t.Helper()
	repo := newMemRepo()
	clk := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	svc := NewService(repo, &memPrincipals{}, func(principalID, sessionID string, expiresAt time.Time) (string, error) {
		return "token:" + principalID + ":" + sessionID, nil
	}, WithNow(clk.now), WithLockPolicy(5, 15*time.Minute))
	return svc, repo, clk
}

func mustCreate(t *testing.T, svc *Service, username string) *domain.Principal {
	t.Helper()
	principal, err := svc.CreateAccount(context.Background(), username, "测试用户", "", "correct-horse-battery")
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	return principal
}

func TestPasswordHashAndVerify(t *testing.T) {
	first, err := hashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	second, err := hashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("each hash must use a fresh random salt")
	}
	if strings.Contains(first, "correct-horse-battery") {
		t.Fatal("hash must not contain the plaintext")
	}
	if !verifyPassword(first, "correct-horse-battery") {
		t.Fatal("correct password must verify")
	}
	if verifyPassword(first, "wrong-password") {
		t.Fatal("wrong password must not verify")
	}
	if verifyPassword("plain-text", "plain-text") {
		t.Fatal("malformed hash must never verify")
	}
}

func TestLoginSessionLifecycle(t *testing.T) {
	svc, repo, clk := newTestService(t)
	principal := mustCreate(t, svc, "Alice")
	result, err := svc.Login(context.Background(), "  ALICE ", "correct-horse-battery", "test-agent")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.PrincipalID != principal.ID || result.Username != "alice" {
		t.Fatalf("unexpected login result: %+v", result)
	}
	parts := strings.Split(result.Token, ":")
	sessionID := parts[2]
	if sessionID == "" {
		t.Fatal("login token must carry a session id")
	}
	if len(repo.sessions) != 1 {
		t.Fatalf("want 1 session, got %d", len(repo.sessions))
	}
	ok, err := svc.VerifyPrincipal(context.Background(), principal.ID, sessionID)
	if err != nil || !ok {
		t.Fatalf("session should be valid: ok=%v err=%v", ok, err)
	}
	// 无 jti 的预签发令牌保持兼容。
	ok, _ = svc.VerifyPrincipal(context.Background(), principal.ID, "")
	if !ok {
		t.Fatal("pre-issued token without jti must remain valid")
	}
	if err := svc.Logout(context.Background(), sessionID); err != nil {
		t.Fatal(err)
	}
	ok, _ = svc.VerifyPrincipal(context.Background(), principal.ID, sessionID)
	if ok {
		t.Fatal("session must be invalid after logout")
	}
	// 过期会话失效。
	second, err := svc.Login(context.Background(), "alice", "correct-horse-battery", "")
	if err != nil {
		t.Fatal(err)
	}
	clk.t = clk.t.Add(DefaultSessionTTL + time.Second)
	ok, _ = svc.VerifyPrincipal(context.Background(), principal.ID, strings.Split(second.Token, ":")[2])
	if ok {
		t.Fatal("session must expire after TTL")
	}
}

func TestLoginLockoutAndRecovery(t *testing.T) {
	svc, _, clk := newTestService(t)
	mustCreate(t, svc, "bob")
	for i := 0; i < 4; i++ {
		_, err := svc.Login(context.Background(), "bob", "wrong-password", "")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: want ErrInvalidCredentials, got %v", i+1, err)
		}
	}
	// 第 5 次失败触发锁定，返回 ErrLocked。
	if _, err := svc.Login(context.Background(), "bob", "wrong-password", ""); !errors.Is(err, ErrLocked) {
		t.Fatalf("5th failure should lock the account, got %v", err)
	}
	if _, err := svc.Login(context.Background(), "bob", "correct-horse-battery", ""); !errors.Is(err, ErrLocked) {
		t.Fatalf("want ErrLocked during lock window, got %v", err)
	}
	clk.t = clk.t.Add(15*time.Minute + time.Second)
	if _, err := svc.Login(context.Background(), "bob", "correct-horse-battery", ""); err != nil {
		t.Fatalf("login after lock expiry: %v", err)
	}
}

func TestSetPasswordAndDisableRevokeSessions(t *testing.T) {
	svc, _, _ := newTestService(t)
	principal := mustCreate(t, svc, "carol")
	login, err := svc.Login(context.Background(), "carol", "correct-horse-battery", "")
	if err != nil {
		t.Fatal(err)
	}
	sessionID := strings.Split(login.Token, ":")[2]
	if err := svc.SetPassword(context.Background(), "carol", "new-strong-passphrase"); err != nil {
		t.Fatal(err)
	}
	ok, _ := svc.VerifyPrincipal(context.Background(), principal.ID, sessionID)
	if ok {
		t.Fatal("password change must revoke all sessions")
	}
	if _, err := svc.Login(context.Background(), "carol", "correct-horse-battery", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password must be rejected, got %v", err)
	}
	login, err = svc.Login(context.Background(), "carol", "new-strong-passphrase", "")
	if err != nil {
		t.Fatal(err)
	}
	sessionID = strings.Split(login.Token, ":")[2]
	if err := svc.SetDisabled(context.Background(), "carol", true); err != nil {
		t.Fatal(err)
	}
	ok, _ = svc.VerifyPrincipal(context.Background(), principal.ID, sessionID)
	if ok {
		t.Fatal("disabling must revoke sessions")
	}
	ok, _ = svc.VerifyPrincipal(context.Background(), principal.ID, "")
	if ok {
		t.Fatal("disabling must invalidate pre-issued tokens for that principal")
	}
	if _, err := svc.Login(context.Background(), "carol", "new-strong-passphrase", ""); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled account must not log in, got %v", err)
	}
	if err := svc.SetDisabled(context.Background(), "carol", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Login(context.Background(), "carol", "new-strong-passphrase", ""); err != nil {
		t.Fatalf("enabled account should log in again: %v", err)
	}
}

func TestCreateAccountValidation(t *testing.T) {
	svc, _, _ := newTestService(t)
	if _, err := svc.CreateAccount(context.Background(), "x", "", "", "correct-horse-battery"); !errors.Is(err, ErrInvalidUsername) {
		t.Fatalf("want ErrInvalidUsername, got %v", err)
	}
	if _, err := svc.CreateAccount(context.Background(), "dave", "", "", "short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("want ErrWeakPassword, got %v", err)
	}
	mustCreate(t, svc, "Dave")
	if _, err := svc.CreateAccount(context.Background(), "DAVE", "", "", "correct-horse-battery"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("username is case-insensitive unique: %v", err)
	}
}
