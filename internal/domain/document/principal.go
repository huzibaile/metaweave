package document

import "context"

type principalContextKey struct{}

// WithPrincipal 把已认证主体放入上下文，供字段级权限等
// 无显式 actor 参数的服务方法判定。
func WithPrincipal(ctx context.Context, principalID string) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principalID)
}

// PrincipalFromContext 返回上下文中的主体 ID。
func PrincipalFromContext(ctx context.Context) string {
	principal, _ := ctx.Value(principalContextKey{}).(string)
	return principal
}
