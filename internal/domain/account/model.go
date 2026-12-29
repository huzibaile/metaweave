// Package account 定义本地账号与登录会话领域模型（DEF-053）。
package account

import "time"

// Account 是一个本地账号。PrincipalID 对应 mw_principal.id。
type Account struct {
	PrincipalID       string
	Username          string
	PasswordHash      string
	FailedAttempts    int
	LockedUntil       *time.Time
	DisabledAt        *time.Time
	PasswordChangedAt time.Time
	LastLoginAt       *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Disabled 报告账号是否被管理员禁用。
func (a Account) Disabled() bool { return a.DisabledAt != nil }

// Locked 报告账号在 now 时刻是否处于登录失败锁定窗口内。
func (a Account) Locked(now time.Time) bool {
	return a.LockedUntil != nil && now.Before(*a.LockedUntil)
}

// Session 是一次登录会话；JWT 的 jti 即 Session.ID。
type Session struct {
	ID          string
	PrincipalID string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	RevokedAt   *time.Time
	UserAgent   string
}
