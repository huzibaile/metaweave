//go:build integration

package integration

import (
	"context"
	"testing"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func TestDocumentAggregate(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)

	ctx := context.Background()
	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "agg", Name: "Aggregate Test", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID,
		LogicalID: "invoice",
		Name:      "invoice",
		Kind:      domainmeta.ResourceKindEntity,
		Label:     "Invoice",
	}, "admin")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}
	for _, f := range []domainmeta.Field{
		{ResourceID: res.ID, LogicalID: "amount", Name: "amount", Label: "Amount", FieldType: domainmeta.FieldTypeDecimal},
		{ResourceID: res.ID, LogicalID: "category", Name: "category", Label: "Category", FieldType: domainmeta.FieldTypeString},
	} {
		if _, err := metaService.RegisterField(ctx, f, "admin"); err != nil {
			t.Fatalf("register field %s: %v", f.LogicalID, err)
		}
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish package: %v", err)
	}
	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("get table: %v", err)
	}

	seed := []struct {
		amount   float64
		category string
	}{{10, "a"}, {20, "a"}, {30, "b"}, {20, "b"}, {5, "c"}}
	var ids []string
	for _, item := range seed {
		rec, err := docService.Create(ctx, table, domaindoc.CreateInput{
			Data:  map[string]any{"amount": item.amount, "category": item.category},
			Actor: "admin",
		})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		ids = append(ids, rec.ID)
	}
	if err := docService.Delete(ctx, table, ids[4], "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	sum, err := docService.Aggregate(ctx, table, domaindoc.AggregateQuery{Agg: "sum", Field: "amount"})
	if err != nil {
		t.Fatalf("sum: %v", err)
	}
	if len(sum.Rows) != 1 || sum.Rows[0].Value != "80" {
		t.Fatalf("sum = %+v, want 80", sum.Rows)
	}

	count, err := docService.Aggregate(ctx, table, domaindoc.AggregateQuery{Agg: "count"})
	if count == nil {
		t.Fatalf("count result is nil, err=%v", err)
	}
	if err != nil || len(count.Rows) != 1 || count.Rows[0].Value != "4" {
		t.Fatalf("count = %+v err=%v, want 4", count.Rows, err)
	}

	grouped, err := docService.Aggregate(ctx, table, domaindoc.AggregateQuery{Agg: "sum", Field: "amount", GroupBy: "category"})
	if err != nil {
		t.Fatalf("grouped sum: %v", err)
	}
	got := map[string]domaindoc.NumericValue{}
	for _, row := range grouped.Rows {
		got[row.Group] = row.Value
	}
	if got["a"] != "30" || got["b"] != "50" || len(got) != 2 {
		t.Fatalf("grouped sum = %v, want a:30 b:50", got)
	}

	filtered, err := docService.Aggregate(ctx, table, domaindoc.AggregateQuery{
		Agg: "sum", Field: "amount", Filters: map[string]string{"category": "a"},
	})
	if err != nil || len(filtered.Rows) != 1 || filtered.Rows[0].Value != "30" {
		t.Fatalf("filtered sum = %+v err=%v, want 30", filtered.Rows, err)
	}

	avg, err := docService.Aggregate(ctx, table, domaindoc.AggregateQuery{Agg: "avg", Field: "amount"})
	if err != nil || len(avg.Rows) != 1 || avg.Rows[0].Value != "20" {
		t.Fatalf("avg = %+v err=%v, want 20", avg.Rows, err)
	}

	// 聚合结果不得经过 float64：高精度小数求和与均值保持完整尾数。
	const precise = "0.139506171583950617157"
	if _, err := docService.Create(ctx, table, domaindoc.CreateInput{
		Data: map[string]any{"amount": precise, "category": "precise"}, Actor: "admin",
	}); err != nil {
		t.Fatalf("create precise amount: %v", err)
	}
	preciseSum, err := docService.Aggregate(ctx, table, domaindoc.AggregateQuery{
		Agg: "sum", Field: "amount", Filters: map[string]string{"category": "precise"},
	})
	if err != nil || len(preciseSum.Rows) != 1 || preciseSum.Rows[0].Value != precise {
		t.Fatalf("precise sum = %+v err=%v, want %s", preciseSum, err, precise)
	}
	preciseAvg, err := docService.Aggregate(ctx, table, domaindoc.AggregateQuery{
		Agg: "avg", Field: "amount", Filters: map[string]string{"category": "precise"},
	})
	if err != nil || len(preciseAvg.Rows) != 1 || preciseAvg.Rows[0].Value != precise {
		t.Fatalf("precise avg = %+v err=%v, want %s", preciseAvg, err, precise)
	}

	invalid := []domaindoc.AggregateQuery{
		{Agg: "median", Field: "amount"},
		{Agg: "sum", Field: "missing"},
		{Agg: "sum", Field: "category"},
		{Agg: "sum", Field: "amount", Deleted: "bogus"},
	}
	for _, query := range invalid {
		if _, err := docService.Aggregate(ctx, table, query); err == nil {
			t.Fatalf("expected rejection for %+v", query)
		}
	}
}
