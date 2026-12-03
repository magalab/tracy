package api

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/magalab/tracy/internal/ingest"
	"github.com/magalab/tracy/internal/storage/meta"
	sqlitestore "github.com/magalab/tracy/internal/storage/sqlite"
	tracesqlite "github.com/magalab/tracy/internal/storage/trace/sqlite"
	domain "github.com/magalab/tracy/internal/trace"
	collectorv1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOTLPIngestEndpointsAndValidation(t *testing.T) {
	ctx, metaStore := newTestMetaStore(t)
	now := time.Now().UTC()
	if err := metaStore.CreateWorkspaceRecord(ctx, meta.Workspace{ID: "default", Name: "Default", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := metaStore.CreateWorkspaceRecord(ctx, meta.Workspace{ID: "other", Name: "Other", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	apiToken := "tr_otlp_test_token"
	if err := metaStore.CreateAPIKey(ctx, meta.APIKey{
		ID: "key_otlp", WorkspaceID: "default", Name: "otlp", Role: "writer",
		TokenHash: meta.HashToken(apiToken),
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

	handler := NewServer(metaStore, writer, traceStore, slog.Default()).Routes()

	// 1. Standard POST /v1/traces with gzipped OTLP/JSON.
	jsonPayload := []byte(`{
	  "resourceSpans": [{
	    "resource": {"attributes": [{"key": "service.name", "value": {"stringValue": "otel-json-svc"}}]},
	    "scopeSpans": [{
	      "scope": {"name": "demo", "version": "1.0"},
	      "spans": [{
	        "traceId": "0102030405060708090a0b0c0d0e0f10",
	        "spanId": "0102030405060708",
	        "name": "llm-call",
	        "kind": "SPAN_KIND_CLIENT",
	        "startTimeUnixNano": "1767225600000000000",
	        "endTimeUnixNano": "1767225600100000000",
	        "attributes": [
	          {"key": "gen_ai.operation.name", "value": {"stringValue": "chat"}},
	          {"key": "gen_ai.usage.input_tokens", "value": {"intValue": "11"}},
	          {"key": "gen_ai.usage.output_tokens", "value": {"intValue": "22"}},
	          {"key": "gen_ai.prompt", "value": {"stringValue": "hi"}},
	          {"key": "gen_ai.completion", "value": {"stringValue": "hello"}}
	        ],
	        "status": {"code": "STATUS_CODE_OK"}
	      }]
	    }]
	  }]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(gzipBytes(t, jsonPayload)))
	req.Header.Set("Authorization", "Bearer "+apiToken)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Content-Encoding", "gzip")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("OTLP JSON status=%d ct=%q body=%s", res.Code, res.Header().Get("Content-Type"), res.Body.String())
	}

	// 2. CozeLoop-compatible POST /v1/loop/opentelemetry/v1/traces with OTLP/Protobuf + cozeloop-workspace-id header.
	protoTraceID, _ := hex.DecodeString("1112131415161718191a1b1c1d1e1f20")
	protoSpanID, _ := hex.DecodeString("1112131415161718")
	protoReq := &collectorv1.ExportTraceServiceRequest{
		ResourceSpans: []*tracev1.ResourceSpans{{
			Resource: &resourcev1.Resource{
				Attributes: []*commonv1.KeyValue{
					{Key: "service.name", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "cozeloop-otel"}}},
				},
			},
			ScopeSpans: []*tracev1.ScopeSpans{{
				Spans: []*tracev1.Span{{
					TraceId:           protoTraceID,
					SpanId:            protoSpanID,
					Name:              "coze-otel-span",
					Kind:              tracev1.Span_SPAN_KIND_INTERNAL,
					StartTimeUnixNano: 1767225660_000_000_000,
					EndTimeUnixNano:   1767225660_050_000_000,
					Attributes: []*commonv1.KeyValue{
						{Key: "cozeloop.span_type", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "tool"}}},
						{Key: "cozeloop.log_id", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "otel-coze-log"}}},
						{Key: "cozeloop.input", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: `{"q":"tracy"}`}}},
						{Key: "cozeloop.output", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: `{"ok":true}`}}},
					},
					Status: &tracev1.Status{Code: tracev1.Status_STATUS_CODE_OK},
				}},
			}},
		}},
	}
	protoBytes, err := proto.Marshal(protoReq)
	if err != nil {
		t.Fatal(err)
	}
	cozeOTLPReq := httptest.NewRequest(http.MethodPost, "/v1/loop/opentelemetry/v1/traces", bytes.NewReader(protoBytes))
	cozeOTLPReq.Header.Set("Authorization", "Bearer "+apiToken)
	cozeOTLPReq.Header.Set("cozeloop-workspace-id", "default")
	cozeOTLPReq.Header.Set("Content-Type", "application/x-protobuf")
	cozeOTLPRes := httptest.NewRecorder()
	handler.ServeHTTP(cozeOTLPRes, cozeOTLPReq)
	if cozeOTLPRes.Code != http.StatusOK || cozeOTLPRes.Header().Get("Content-Type") != "application/x-protobuf" {
		t.Fatalf("CozeLoop OTLP protobuf status=%d ct=%q body=%s", cozeOTLPRes.Code, cozeOTLPRes.Header().Get("Content-Type"), cozeOTLPRes.Body.String())
	}

	// 3. Empty OTLP batch returns 200 OK.
	emptyReq := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader([]byte(`{"resourceSpans":[]}`)))
	emptyReq.Header.Set("Authorization", "Bearer "+apiToken)
	emptyReq.Header.Set("Content-Type", "application/json")
	emptyRes := httptest.NewRecorder()
	handler.ServeHTTP(emptyRes, emptyReq)
	if emptyRes.Code != http.StatusOK {
		t.Fatalf("empty OTLP batch status=%d body=%s", emptyRes.Code, emptyRes.Body.String())
	}

	// 4. Error cases: unauthenticated, mismatched workspace header, unsupported media type, unsupported encoding, invalid payload.
	unauthRes := httptest.NewRecorder()
	handler.ServeHTTP(unauthRes, httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(jsonPayload)))
	if unauthRes.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d", unauthRes.Code)
	}

	mismatchReq := httptest.NewRequest(http.MethodPost, "/v1/loop/opentelemetry/v1/traces", bytes.NewReader(protoBytes))
	mismatchReq.Header.Set("Authorization", "Bearer "+apiToken)
	mismatchReq.Header.Set("cozeloop-workspace-id", "other")
	mismatchReq.Header.Set("Content-Type", "application/x-protobuf")
	mismatchRes := httptest.NewRecorder()
	handler.ServeHTTP(mismatchRes, mismatchReq)
	if mismatchRes.Code != http.StatusForbidden {
		t.Fatalf("workspace mismatch status=%d body=%s", mismatchRes.Code, mismatchRes.Body.String())
	}

	conflictReq := httptest.NewRequest(http.MethodPost, "/v1/loop/opentelemetry/v1/traces", bytes.NewReader(protoBytes))
	conflictReq.Header.Set("Authorization", "Bearer "+apiToken)
	conflictReq.Header.Set("X-Tracy-Workspace-ID", "default")
	conflictReq.Header.Set("cozeloop-workspace-id", "other")
	conflictReq.Header.Set("Content-Type", "application/x-protobuf")
	conflictRes := httptest.NewRecorder()
	handler.ServeHTTP(conflictRes, conflictReq)
	if conflictRes.Code != http.StatusBadRequest {
		t.Fatalf("workspace header conflict status=%d body=%s", conflictRes.Code, conflictRes.Body.String())
	}

	badCTReq := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader([]byte("plain")))
	badCTReq.Header.Set("Authorization", "Bearer "+apiToken)
	badCTReq.Header.Set("Content-Type", "text/plain")
	badCTRes := httptest.NewRecorder()
	handler.ServeHTTP(badCTRes, badCTReq)
	if badCTRes.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("bad content-type status=%d", badCTRes.Code)
	}

	badEncReq := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(jsonPayload))
	badEncReq.Header.Set("Authorization", "Bearer "+apiToken)
	badEncReq.Header.Set("Content-Type", "application/json")
	badEncReq.Header.Set("Content-Encoding", "br")
	badEncRes := httptest.NewRecorder()
	handler.ServeHTTP(badEncRes, badEncReq)
	if badEncRes.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("bad content-encoding status=%d", badEncRes.Code)
	}

	badJSONReq := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader([]byte("{invalid")))
	badJSONReq.Header.Set("Authorization", "Bearer "+apiToken)
	badJSONReq.Header.Set("Content-Type", "application/json")
	badJSONRes := httptest.NewRecorder()
	handler.ServeHTTP(badJSONRes, badJSONReq)
	if badJSONRes.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status=%d", badJSONRes.Code)
	}

	// 5. Verify both traces were persisted and queryable via Tracy APIs.
	deadline := time.Now().Add(2 * time.Second)
	for {
		getReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces/1112131415161718191a1b1c1d1e1f20", nil)
		getReq.Header.Set("Authorization", "Bearer "+apiToken)
		getRes := httptest.NewRecorder()
		handler.ServeHTTP(getRes, getReq)
		if getRes.Code == http.StatusOK {
			var resp struct {
				Spans []domain.Span `json:"spans"`
			}
			if err := json.Unmarshal(getRes.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if len(resp.Spans) != 1 || resp.Spans[0].Kind != "tool" || resp.Spans[0].LogID != "otel-coze-log" || resp.Spans[0].Input != `{"q":"tracy"}` {
				t.Fatalf("unexpected persisted protobuf span: %+v", resp.Spans)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for OTLP spans to flush")
		}
		time.Sleep(15 * time.Millisecond)
	}

	jsonTraceReq := httptest.NewRequest(http.MethodGet, "/api/v1/traces/0102030405060708090a0b0c0d0e0f10", nil)
	jsonTraceReq.Header.Set("Authorization", "Bearer "+apiToken)
	jsonTraceRes := httptest.NewRecorder()
	handler.ServeHTTP(jsonTraceRes, jsonTraceReq)
	if jsonTraceRes.Code != http.StatusOK {
		t.Fatalf("get JSON OTLP trace status=%d body=%s", jsonTraceRes.Code, jsonTraceRes.Body.String())
	}
	var jsonTraceResp struct {
		Spans []domain.Span `json:"spans"`
	}
	if err := json.Unmarshal(jsonTraceRes.Body.Bytes(), &jsonTraceResp); err != nil {
		t.Fatal(err)
	}
	if len(jsonTraceResp.Spans) != 1 || jsonTraceResp.Spans[0].Kind != "llm" || jsonTraceResp.Spans[0].InputTokens != 11 || jsonTraceResp.Spans[0].OutputTokens != 22 || jsonTraceResp.Spans[0].Input != "hi" || jsonTraceResp.Spans[0].Output != "hello" {
		t.Fatalf("unexpected persisted JSON span: %+v", jsonTraceResp.Spans)
	}
}

func TestOTLPQueueFullAndPayloadTooLarge(t *testing.T) {
	ctx, metaStore := newTestMetaStore(t)
	now := time.Now().UTC()
	if err := metaStore.CreateWorkspaceRecord(ctx, meta.Workspace{ID: "default", Name: "Default", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	apiToken := "tr_otlp_limits_token"
	if err := metaStore.CreateAPIKey(ctx, meta.APIKey{
		ID: "key_otlp_limits", WorkspaceID: "default", Name: "otlp-limits", Role: "writer",
		TokenHash: meta.HashToken(apiToken),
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
	// Tiny queue byte budget (10 bytes) forces ingest.ErrFull -> 429.
	writer := ingest.NewWriterWithBytes(traceStore, 16, time.Hour, 1, 10)
	t.Cleanup(func() { _ = writer.Close(ctx) })

	handler := NewServer(metaStore, writer, traceStore, slog.Default()).Routes()

	validJSON := []byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"q","startTimeUnixNano":"1767225600000000000","endTimeUnixNano":"1767225600100000000"}]}]}]}`)
	fullReq := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(validJSON))
	fullReq.Header.Set("Authorization", "Bearer "+apiToken)
	fullReq.Header.Set("Content-Type", "application/json")
	fullRes := httptest.NewRecorder()
	handler.ServeHTTP(fullRes, fullReq)
	if fullRes.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on full queue, got %d body=%s", fullRes.Code, fullRes.Body.String())
	}

	// Gzipped body exceeding decompressed limit (>16 MiB) returns 413.
	huge := []byte(strings.Repeat("a", maxOTLPDecompressedBytes+1024))
	bombReq := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(gzipBytes(t, huge)))
	bombReq.Header.Set("Authorization", "Bearer "+apiToken)
	bombReq.Header.Set("Content-Type", "application/json")
	bombReq.Header.Set("Content-Encoding", "gzip")
	bombRes := httptest.NewRecorder()
	handler.ServeHTTP(bombRes, bombReq)
	if bombRes.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized gzip body, got %d body=%s", bombRes.Code, bombRes.Body.String())
	}
}
