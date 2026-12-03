package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	sqlite "github.com/magalab/tracy/internal/storage/sqlite"
	tracestore "github.com/magalab/tracy/internal/storage/trace"
	domain "github.com/magalab/tracy/internal/trace"
)

func TestTraceSummaryAndFilters(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, t.TempDir()+"/traces.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	spans := []domain.Span{{WorkspaceID: "p", TraceID: "trace-ok", SpanID: "root", Name: "model-call", Kind: "model", StartTime: base, ReceivedAt: base, Duration: 2 * time.Millisecond, Status: "ok", InputTokens: 2, OutputTokens: 3}, {WorkspaceID: "p", TraceID: "trace-ok", SpanID: "child", ParentSpanID: "root", Name: "tool-call", Kind: "tool", StartTime: base.Add(time.Millisecond), ReceivedAt: base, Duration: time.Millisecond, Status: "ok", InputTokens: 1}, {WorkspaceID: "p", TraceID: "trace-error", SpanID: "error", Name: "failed", Kind: "tool", StartTime: base.Add(time.Hour), ReceivedAt: base, Duration: 5 * time.Millisecond, Status: "error", InputTokens: 20}}
	if err := store.Append(ctx, spans); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListTraces(ctx, domain.Query{WorkspaceID: "p", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].TraceID != "trace-error" || page.Items[0].SpanCount != 1 {
		t.Fatalf("page=%+v", page)
	}
	page, err = store.ListTraces(ctx, domain.Query{WorkspaceID: "p", Status: "error", MinTokens: 20, MinDuration: 4 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].TraceID != "trace-error" {
		t.Fatalf("filtered page=%+v", page)
	}
	page, err = store.ListTraces(ctx, domain.Query{WorkspaceID: "p", Kind: "model", StartTime: &base})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].TraceID != "trace-ok" {
		t.Fatalf("kind page=%+v", page)
	}
	spans[0].Status = "error"
	if err := store.Append(ctx, spans[:1]); err != nil {
		t.Fatal(err)
	}
	page, err = store.ListTraces(ctx, domain.Query{WorkspaceID: "p", TraceID: "trace-ok"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Status != "error" || page.Items[0].SpanCount != 2 {
		t.Fatalf("updated summary=%+v", page)
	}
	metrics, err := store.Metrics(ctx, domain.MetricsQuery{WorkspaceID: "p", StartTime: base.Add(-time.Minute), EndTime: base.Add(2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if metrics.RequestCount != 2 || metrics.ErrorCount != 2 || metrics.InputTokens != 23 || metrics.OutputTokens != 3 || metrics.ErrorRate != 1 {
		t.Fatalf("metrics=%+v", metrics)
	}
	if metrics.P50LatencyMS != 2 || metrics.P95LatencyMS != 5 || metrics.P99LatencyMS != 5 {
		t.Fatalf("latency metrics=%+v", metrics)
	}
	if len(metrics.UsageBreakdown) != 2 || metrics.UsageBreakdown[0].Key != "tool" {
		t.Fatalf("usage metrics=%+v", metrics.UsageBreakdown)
	}
	emptyPage, err := store.ListTraces(ctx, domain.Query{WorkspaceID: "empty-workspace"})
	if err != nil {
		t.Fatal(err)
	}
	if emptyPage.Items == nil {
		t.Fatal("empty trace page must encode items as [] rather than null")
	}
	emptyMetrics, err := store.Metrics(ctx, domain.MetricsQuery{WorkspaceID: "empty-workspace", StartTime: base, EndTime: base.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if emptyMetrics.UsageBreakdown == nil {
		t.Fatal("empty metrics must encode usage_breakdown as [] rather than null")
	}
}

func TestLogIDFilterWithoutDetailAndGetSpan(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, t.TempDir()+"/traces.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	spans := []domain.Span{
		{
			WorkspaceID: "ws-a", TraceID: "trace-1", SpanID: "span-1", LogID: "log-abc",
			Name: "chat", Kind: "llm", StartTime: base, ReceivedAt: base, Duration: 2 * time.Millisecond,
			Status: "ok", Input: "secret-input", Output: "secret-output", InputTokens: 5, OutputTokens: 7,
			Attributes: map[string]any{"model": "gpt"},
		},
		{
			WorkspaceID: "ws-a", TraceID: "trace-2", SpanID: "span-2", LogID: "log-other",
			Name: "tool", Kind: "tool", StartTime: base.Add(time.Minute), ReceivedAt: base, Duration: time.Millisecond,
			Status: "ok",
		},
		{
			WorkspaceID: "ws-b", TraceID: "trace-other-ws", SpanID: "span-3", LogID: "log-abc",
			Name: "chat", Kind: "llm", StartTime: base.Add(2 * time.Minute), ReceivedAt: base, Duration: time.Millisecond,
			Status: "ok",
		},
	}
	if err := store.Append(ctx, spans); err != nil {
		t.Fatal(err)
	}

	page, err := store.ListTraces(ctx, domain.Query{WorkspaceID: "ws-a", LogID: "log-abc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].TraceID != "trace-1" {
		t.Fatalf("log_id filter page=%+v", page)
	}

	if _, err := store.ListTraces(ctx, domain.Query{WorkspaceID: "ws-a", Cursor: "%%%bad%%%"}); !errors.Is(err, tracestore.ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor from ListTraces, got %v", err)
	}

	litePage, err := store.GetTracePage(ctx, "ws-a", "trace-1", tracestore.TracePageOptions{Limit: 10, WithoutDetail: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(litePage.Spans) != 1 {
		t.Fatalf("lite spans=%+v", litePage.Spans)
	}
	lite := litePage.Spans[0]
	if lite.LogID != "log-abc" || lite.Name != "chat" || lite.InputTokens != 5 || lite.OutputTokens != 7 {
		t.Fatalf("lite metadata lost: %+v", lite)
	}
	if lite.Input != "" || lite.Output != "" || len(lite.Attributes) != 0 {
		t.Fatalf("without_detail must omit payload fields: %+v", lite)
	}

	fullPage, err := store.GetTracePage(ctx, "ws-a", "trace-1", tracestore.TracePageOptions{Limit: 10, WithoutDetail: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(fullPage.Spans) != 1 || fullPage.Spans[0].Input != "secret-input" || fullPage.Spans[0].Output != "secret-output" || fullPage.Spans[0].Attributes["model"] != "gpt" {
		t.Fatalf("full page=%+v", fullPage)
	}

	if _, err := store.GetTracePage(ctx, "ws-a", "trace-1", tracestore.TracePageOptions{Cursor: "%%%bad%%%"}); !errors.Is(err, tracestore.ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor from GetTracePage, got %v", err)
	}

	span, err := store.GetSpan(ctx, "ws-a", "trace-1", "span-1")
	if err != nil {
		t.Fatal(err)
	}
	if span.LogID != "log-abc" || span.Input != "secret-input" || span.Output != "secret-output" || span.Attributes["model"] != "gpt" {
		t.Fatalf("get span=%+v", span)
	}
	if _, err := store.GetSpan(ctx, "ws-b", "trace-1", "span-1"); !errors.Is(err, tracestore.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-workspace GetSpan, got %v", err)
	}
	if _, err := store.GetSpan(ctx, "ws-a", "trace-1", "missing"); !errors.Is(err, tracestore.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing GetSpan, got %v", err)
	}
}

func TestMigrateLegacySpansBackfillsLogID(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, t.TempDir()+"/legacy.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `CREATE TABLE spans (workspace_id TEXT NOT NULL, trace_id TEXT NOT NULL, span_id TEXT NOT NULL, parent_span_id TEXT NOT NULL DEFAULT '', name TEXT NOT NULL, span_kind TEXT NOT NULL DEFAULT '', start_time INTEGER NOT NULL, received_at INTEGER NOT NULL, duration INTEGER NOT NULL, status TEXT NOT NULL DEFAULT '', status_message TEXT NOT NULL DEFAULT '', input TEXT NOT NULL DEFAULT '', output TEXT NOT NULL DEFAULT '', input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, attributes_json TEXT NOT NULL DEFAULT '{}', PRIMARY KEY(workspace_id,trace_id,span_id));`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO spans(workspace_id,trace_id,span_id,name,span_kind,start_time,received_at,duration,status,attributes_json) VALUES('ws','legacy-trace','legacy-span','chat','llm',1000000,1000000,5000,'ok','{"cozeloop.log_id":"legacy-log-42"}')`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(db)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Idempotent second call.
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListTraces(ctx, domain.Query{WorkspaceID: "ws", LogID: "legacy-log-42"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].TraceID != "legacy-trace" {
		t.Fatalf("legacy backfill failed: %+v", page)
	}
	span, err := store.GetSpan(ctx, "ws", "legacy-trace", "legacy-span")
	if err != nil {
		t.Fatal(err)
	}
	if span.LogID != "legacy-log-42" {
		t.Fatalf("expected backfilled log_id, got %q", span.LogID)
	}
}
