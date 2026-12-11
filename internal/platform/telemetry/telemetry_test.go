package telemetry

import (
	"context"
	"testing"
)

// TestSetupNoop 验证未配置端点时保持可用且关闭函数安全。
func TestSetupNoop(t *testing.T) {
	shutdown, err := Setup(context.Background(), "", "test", true)
	if err != nil {
		t.Fatalf("Setup(noop) error = %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("noop shutdown error = %v", err)
	}
}

// TestSetupInvalidEndpoint 验证端点格式校验。
func TestSetupInvalidEndpoint(t *testing.T) {
	if _, err := Setup(context.Background(), "localhost", "test", true); err == nil {
		t.Fatal("Setup(invalid endpoint) error = nil, want error")
	}
}
