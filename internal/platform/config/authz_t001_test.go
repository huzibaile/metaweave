package config

import (
	"strings"
	"testing"
)

func TestT001DMSEnforcePermissionsDefaultsAndProductionGuard(t *testing.T) {
	base := map[string]string{"METAWEAVE_DATABASE_URL": validDatabaseURL}

	cfg, err := load(environment(base))
	if err != nil {
		t.Fatalf("默认配置加载失败: %v", err)
	}
	if !cfg.DMSEnforcePermissions {
		t.Fatal("METAWEAVE_DMS_ENFORCE_PERMISSIONS 未设置时默认应为 true")
	}

	cfg, err = load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":            validDatabaseURL,
		"METAWEAVE_ENV":                     "development",
		"METAWEAVE_DMS_ENFORCE_PERMISSIONS": "false",
	}))
	if err != nil || cfg.DMSEnforcePermissions {
		t.Fatalf("非生产显式 false 应允许关闭，实际 cfg=%+v err=%v", cfg, err)
	}

	for _, env := range []string{"production", "PRODUCTION"} {
		_, err := load(environment(map[string]string{
			"METAWEAVE_DATABASE_URL":            validDatabaseURL,
			"METAWEAVE_ENV":                     env,
			"METAWEAVE_DMS_ENFORCE_PERMISSIONS": "false",
		}))
		if err == nil {
			t.Fatalf("生产环境（%s）DMS_ENFORCE_PERMISSIONS=false 必须拒绝启动", env)
		}
	}
}

func TestT001ProductionAuthModeGuard(t *testing.T) {
	_, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL": validDatabaseURL,
		"METAWEAVE_ENV":          "production",
		"METAWEAVE_AUTH_MODE":    "header",
	}))
	if err == nil {
		t.Fatal("生产 header 模式配置加载必须失败")
	}

	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":    validDatabaseURL,
		"METAWEAVE_ENV":             "production",
		"METAWEAVE_AUTH_MODE":       "jwt",
		"METAWEAVE_AUTH_JWT_SECRET": strings.Repeat("k", 32),
		"METAWEAVE_AUTH_JWT_ISSUER": "metaweave",
	}))
	if err != nil || cfg.AuthMode != "jwt" {
		t.Fatalf("生产合法 JWT 配置应通过加载，实际 err=%v", err)
	}
}
