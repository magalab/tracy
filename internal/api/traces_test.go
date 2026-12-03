package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/magalab/tracy/internal/ingest"
	"github.com/magalab/tracy/internal/storage/meta"
	sqlitestore "github.com/magalab/tracy/internal/storage/sqlite"
	tracesqlite "github.com/magalab/tracy/internal/storage/trace/sqlite"
	domain "github.com/magalab/tracy/internal/trace"
)

func TestTraceLogIDWithoutDetailCursorAndGetSpan(t *testing.T) {
	ctx, metaStore := newTestMetaStore(t)
	now := time.Now().UTC()
	if err := metaStore.CreateWorkspaceRecord(ctx, meta.Workspace{ID: "default", Name: "Default", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	otherWorkspace := meta.Workspace{ID: "other-ws", Name: "Other", CreatedAt: now, UpdatedAt: now}
	if err := metaStore.CreateWorkspaceRecord(ctx, otherWorkspace); err != nil {
		t.Fatal(err)
	}
	defaultToken := "tr_default_trace_test_token"
	if err := metaStore.CreateAPIKey(ctx, meta.APIKey{
		ID: "key_default", WorkspaceID: "default", Name: "default-key", Role: "writer",
		TokenHash: meta.HashToken(defaultToken),
	}); err != nil {
		t.Fatal(err)
	}
	otherToken := "tr_other_trace_test_token"
	if err := metaStore.CreateAPIKey(ctx, meta.APIKey{
		ID: "key_other", WorkspaceID: otherWorkspace.ID, Name: "other-key", Role: "writer",
		TokenHash: meta.HashToken(otherToken),
	}); err != nil {
		t.Fatal(err)
	}

	traceDB, err := sqlitestore.Open(ctx, t.TempDir()+"/traces.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = traceDB.Close() })
	traceStore := tracesqlite.NewStore(traceDB)
	if err := traceStore.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	writer := ingest.NewWriter(traceStore, 16, 10*time.Millisecond, 64)
	t.Cleanup(func() { _ = writer.Close(ctx) })

	server := NewServer(metaStore, writer, traceStore, slog.Default())
	handler := server.Routes()

	nativePayload := map[string]any{
		"spans": []any{
			map[string]any{
				"trace_id":      "trace-native",
				"span_id":       "span-1",
				"log_id":        "log-native-1",
				"name":          "chat",
				"kind":          "llm",
				"start_time":    "2026-01-01T00:00:00Z",
				"duration":      1500000,
				"status":        "ok",
				"input":         "large prompt",
				"output":        "large completion",
				"input_tokens":  12,
				"output_tokens": 34,
				"attributes":    map[string]any{"model": "test-model"},
			},
		},
	}
	raw, _ := json.Marshal(nativePayload)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+defaultToken)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusAccepted {
		t.Fatalf("native ingest status=%d body=%s", res.Code, res.Body.String())
	}

	cozePayload := map[string]any{
		"spans": []any{
			map[string]any{
				"started_at_micros": 1767225660000000,
				"duration_micros":   500,
				"log_id":            "log-coze-1",
				"trace_id":          "trace-coze",
				"span_id":           "span-coze",
				"span_name":         "compat-chat",
				"span_type":         "model",
				"input":             "coze-in",
				"output":            "coze-out",
			},
		},
	}
	cozeRaw, _ := json.Marshal(cozePayload)
	cozeReq := httptest.NewRequest(http.MethodPost, "/v1/loop/traces/ingest", bytes.NewReader(cozeRaw))
	cozeReq.Header.Set("Authorization", "Bearer "+defaultToken)
	cozeReq.Header.Set("Content-Type", "application/json")
	cozeRes := httptest.NewRecorder()
	handler.ServeHTTP(cozeRes, cozeReq)
	if cozeRes.Code != http.StatusOK {
		t.Fatalf("coze ingest status=%d body=%s", cozeRes.Code, cozeRes.Body.String())
	}

	// Wait until both traces are flushed.
	deadline := time.Now().Add(2 * time.Second)
	for {
		listReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces?log_id=log-coze-1", nil)
		listReq.Header.Set("Authorization", "Bearer "+defaultToken)
		listRes := httptest.NewRecorder()
		handler.ServeHTTP(listRes, listReq)
		if listRes.Code == http.StatusOK {
			var page domain.Page
			if err := json.Unmarshal(listRes.Body.Bytes(), &page); err == nil && len(page.Items) == 1 {
				if page.Items[0].TraceID != "trace-coze" {
					t.Fatalf("unexpected trace for log-coze-1: %+v", page)
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for spans to flush")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Filter by native log_id.
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces?log_id=log-native-1", nil)
	listReq.Header.Set("Authorization", "Bearer "+defaultToken)
	listRes := httptest.NewRecorder()
	handler.ServeHTTP(listRes, listReq)
	if listRes.Code != http.StatusOK {
		t.Fatalf("list by log_id status=%d body=%s", listRes.Code, listRes.Body.String())
	}
	var nativePage domain.Page
	if err := json.Unmarshal(listRes.Body.Bytes(), &nativePage); err != nil {
		t.Fatal(err)
	}
	if len(nativePage.Items) != 1 || nativePage.Items[0].TraceID != "trace-native" {
		t.Fatalf("expected trace-native, got %+v", nativePage)
	}

	// Workspace isolation for log_id filter.
	otherListReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces?log_id=log-native-1", nil)
	otherListReq.Header.Set("Authorization", "Bearer "+otherToken)
	otherListRes := httptest.NewRecorder()
	handler.ServeHTTP(otherListRes, otherListReq)
	if otherListRes.Code != http.StatusOK {
		t.Fatalf("other workspace list status=%d body=%s", otherListRes.Code, otherListRes.Body.String())
	}
	var otherPage domain.Page
	if err := json.Unmarshal(otherListRes.Body.Bytes(), &otherPage); err != nil {
		t.Fatal(err)
	}
	if len(otherPage.Items) != 0 {
		t.Fatalf("cross-workspace log_id leak: %+v", otherPage)
	}

	// Invalid cursor on listTraces returns 400 invalid_cursor.
	badListCursor := httptest.NewRequest(http.MethodGet, "/api/v1/traces?cursor=not-a-valid-cursor", nil)
	badListCursor.Header.Set("Authorization", "Bearer "+defaultToken)
	badListCursorRes := httptest.NewRecorder()
	handler.ServeHTTP(badListCursorRes, badListCursor)
	if badListCursorRes.Code != http.StatusBadRequest {
		t.Fatalf("bad list cursor status=%d body=%s", badListCursorRes.Code, badListCursorRes.Body.String())
	}
	var errBody map[string]map[string]string
	if err := json.Unmarshal(badListCursorRes.Body.Bytes(), &errBody); err != nil || errBody["error"]["code"] != "invalid_cursor" {
		t.Fatalf("unexpected bad list cursor body=%s", badListCursorRes.Body.String())
	}

	// Invalid cursor on getTrace returns 400 invalid_cursor (not 500).
	badTraceCursor := httptest.NewRequest(http.MethodGet, "/api/v1/traces/trace-native?cursor=not-a-valid-cursor", nil)
	badTraceCursor.Header.Set("Authorization", "Bearer "+defaultToken)
	badTraceCursorRes := httptest.NewRecorder()
	handler.ServeHTTP(badTraceCursorRes, badTraceCursor)
	if badTraceCursorRes.Code != http.StatusBadRequest {
		t.Fatalf("bad trace cursor status=%d body=%s", badTraceCursorRes.Code, badTraceCursorRes.Body.String())
	}
	errBody = nil
	if err := json.Unmarshal(badTraceCursorRes.Body.Bytes(), &errBody); err != nil || errBody["error"]["code"] != "invalid_cursor" {
		t.Fatalf("unexpected bad trace cursor body=%s", badTraceCursorRes.Body.String())
	}

	// Invalid without_detail returns 400.
	badDetail := httptest.NewRequest(http.MethodGet, "/api/v1/traces/trace-native?without_detail=notabool", nil)
	badDetail.Header.Set("Authorization", "Bearer "+defaultToken)
	badDetailRes := httptest.NewRecorder()
	handler.ServeHTTP(badDetailRes, badDetail)
	if badDetailRes.Code != http.StatusBadRequest {
		t.Fatalf("bad without_detail status=%d body=%s", badDetailRes.Code, badDetailRes.Body.String())
	}

	// without_detail=true omits input, output, attributes while preserving metadata.
	liteReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces/trace-native?without_detail=true", nil)
	liteReq.Header.Set("Authorization", "Bearer "+defaultToken)
	liteRes := httptest.NewRecorder()
	handler.ServeHTTP(liteRes, liteReq)
	if liteRes.Code != http.StatusOK {
		t.Fatalf("without_detail status=%d body=%s", liteRes.Code, liteRes.Body.String())
	}
	var traceResp struct {
		TraceID   string        `json:"trace_id"`
		SpanCount int           `json:"span_count"`
		Spans     []domain.Span `json:"spans"`
	}
	if err := json.Unmarshal(liteRes.Body.Bytes(), &traceResp); err != nil {
		t.Fatal(err)
	}
	if len(traceResp.Spans) != 1 || traceResp.SpanCount != 1 {
		t.Fatalf("unexpected lite trace response: %+v", traceResp)
	}
	liteSpan := traceResp.Spans[0]
	if liteSpan.LogID != "log-native-1" || liteSpan.InputTokens != 12 || liteSpan.OutputTokens != 34 {
		t.Fatalf("lite span metadata mismatch: %+v", liteSpan)
	}
	if liteSpan.Input != "" || liteSpan.Output != "" || len(liteSpan.Attributes) != 0 {
		t.Fatalf("without_detail=true must omit payload fields: %+v", liteSpan)
	}

	// GET /api/v1/traces/{traceID}/spans/{spanID} returns full span details.
	spanReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces/trace-native/spans/span-1", nil)
	spanReq.Header.Set("Authorization", "Bearer "+defaultToken)
	spanRes := httptest.NewRecorder()
	handler.ServeHTTP(spanRes, spanReq)
	if spanRes.Code != http.StatusOK {
		t.Fatalf("get span status=%d body=%s", spanRes.Code, spanRes.Body.String())
	}
	var fullSpan domain.Span
	if err := json.Unmarshal(spanRes.Body.Bytes(), &fullSpan); err != nil {
		t.Fatal(err)
	}
	if fullSpan.LogID != "log-native-1" || fullSpan.Input != "large prompt" || fullSpan.Output != "large completion" || fullSpan.Attributes["model"] != "test-model" {
		t.Fatalf("unexpected full span: %+v", fullSpan)
	}

	// Unauthenticated getSpan returns 401.
	unauthSpan := httptest.NewRecorder()
	handler.ServeHTTP(unauthSpan, httptest.NewRequest(http.MethodGet, "/api/v1/traces/trace-native/spans/span-1", nil))
	if unauthSpan.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated get span status=%d", unauthSpan.Code)
	}

	// Cross-workspace getSpan returns 404.
	crossSpanReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces/trace-native/spans/span-1", nil)
	crossSpanReq.Header.Set("Authorization", "Bearer "+otherToken)
	crossSpanRes := httptest.NewRecorder()
	handler.ServeHTTP(crossSpanRes, crossSpanReq)
	if crossSpanRes.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace get span status=%d body=%s", crossSpanRes.Code, crossSpanRes.Body.String())
	}

	// Missing span returns 404.
	missingSpanReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces/trace-native/spans/no-such-span", nil)
	missingSpanReq.Header.Set("Authorization", "Bearer "+defaultToken)
	missingSpanRes := httptest.NewRecorder()
	handler.ServeHTTP(missingSpanRes, missingSpanReq)
	if missingSpanRes.Code != http.StatusNotFound {
		t.Fatalf("missing get span status=%d body=%s", missingSpanRes.Code, missingSpanRes.Body.String())
	}
}
