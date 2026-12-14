package audit

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

type failingRepo struct{}

func (failingRepo) Create(context.Context, *audit.Record) error { return errors.New("audit down") }

func TestWriteFailureCountsMetric(t *testing.T) {
	reg := metrics.NewRegistry()
	svc := NewService(failingRepo{}, WithMetrics(reg))
	err := svc.Write(context.Background(), audit.Record{Action: "document.create", ResourceKind: audit.ResourceKindDocument})
	if err == nil {
		t.Fatal("expected audit error")
	}
	var buf bytes.Buffer
	if err := reg.Write(&buf); err != nil {
		t.Fatalf("render metrics: %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("metaweave_audit_write_failures_total")) {
		t.Fatalf("expected audit failure metric, got:\n%s", buf.String())
	}
}
