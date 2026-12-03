package otlp

import (
	"encoding/hex"
	"math"
	"testing"
	"time"

	collectorv1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestDecodeProtobufAndMap(t *testing.T) {
	traceID, _ := hex.DecodeString("5b8efff798038103d269b633813fc60c")
	rootSpanID, _ := hex.DecodeString("eee19b7ec3c1b174")
	childSpanID, _ := hex.DecodeString("eee19b7ec3c1b175")

	req := &collectorv1.ExportTraceServiceRequest{
		ResourceSpans: []*tracev1.ResourceSpans{
			{
				Resource: &resourcev1.Resource{
					Attributes: []*commonv1.KeyValue{
						{Key: "service.name", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "agent-svc"}}},
						{Key: "deployment.environment", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "prod"}}},
					},
				},
				ScopeSpans: []*tracev1.ScopeSpans{
					{
						Scope: &commonv1.InstrumentationScope{Name: "otel.genai", Version: "1.2.3"},
						Spans: []*tracev1.Span{
							{
								TraceId:           traceID,
								SpanId:            rootSpanID,
								Name:              "chat gpt-4o",
								Kind:              tracev1.Span_SPAN_KIND_CLIENT,
								StartTimeUnixNano: 1767225600_000_000_000,
								EndTimeUnixNano:   1767225600_250_000_000,
								Attributes: []*commonv1.KeyValue{
									{Key: "gen_ai.operation.name", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "chat"}}},
									{Key: "gen_ai.request.model", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "gpt-4o"}}},
									{Key: "gen_ai.usage.input_tokens", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_IntValue{IntValue: 120}}},
									{Key: "gen_ai.usage.output_tokens", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_IntValue{IntValue: 45}}},
									{Key: "gen_ai.prompt", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "hello"}}},
									{Key: "gen_ai.completion", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "world"}}},
									{Key: "cozeloop.log_id", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "log-otel-1"}}},
								},
								Status: &tracev1.Status{Code: tracev1.Status_STATUS_CODE_OK},
							},
							{
								TraceId:           traceID,
								SpanId:            childSpanID,
								ParentSpanId:      rootSpanID,
								Name:              "search_docs",
								Kind:              tracev1.Span_SPAN_KIND_INTERNAL,
								StartTimeUnixNano: 1767225600_050_000_000,
								EndTimeUnixNano:   1767225600_100_000_000,
								Attributes: []*commonv1.KeyValue{
									{Key: "gen_ai.operation.name", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "execute_tool"}}},
								},
								Status: &tracev1.Status{Code: tracev1.Status_STATUS_CODE_ERROR, Message: "timeout"},
							},
						},
					},
				},
			},
		},
	}

	raw, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeProtobuf(raw)
	if err != nil {
		t.Fatal(err)
	}
	received := time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC)
	spans, err := Map(decoded, "ws-1", received)
	if err != nil {
		t.Fatal(err)
	}
	if len(spans) != 2 {
		t.Fatalf("expected 2 spans, got %d", len(spans))
	}

	root := spans[0]
	if root.WorkspaceID != "ws-1" || root.TraceID != "5b8efff798038103d269b633813fc60c" || root.SpanID != "eee19b7ec3c1b174" || root.ParentSpanID != "" {
		t.Fatalf("unexpected root ids: %+v", root)
	}
	if root.Kind != "llm" || root.Status != "ok" || root.Duration != 250*time.Millisecond || root.LogID != "log-otel-1" {
		t.Fatalf("unexpected root fields: %+v", root)
	}
	if root.Input != "hello" || root.Output != "world" || root.InputTokens != 120 || root.OutputTokens != 45 {
		t.Fatalf("unexpected root llm fields: %+v", root)
	}
	if root.Attributes["service.name"] != "agent-svc" || root.Attributes["otel.scope.name"] != "otel.genai" || root.Attributes["otel.span.kind"] != "client" {
		t.Fatalf("unexpected root attrs: %+v", root.Attributes)
	}
	if _, duplicated := root.Attributes["gen_ai.prompt"]; duplicated {
		t.Fatalf("promoted prompt should not be duplicated in attributes: %+v", root.Attributes)
	}

	child := spans[1]
	if child.ParentSpanID != "eee19b7ec3c1b174" || child.Kind != "tool" || child.Status != "error" || child.StatusMessage != "timeout" {
		t.Fatalf("unexpected child span: %+v", child)
	}
}

func TestDecodeJSONAndMap(t *testing.T) {
	payload := `{
	  "resourceSpans": [
	    {
	      "resource": {
	        "attributes": [
	          {"key": "service.name", "value": {"stringValue": "py-agent"}}
	        ]
	      },
	      "scopeSpans": [
	        {
	          "scope": {"name": "openinference", "version": "0.1.0"},
	          "spans": [
	            {
	              "traceId": "5B8EFFF798038103D269B633813FC60C",
	              "spanId": "EEE19B7EC3C1B174",
	              "name": "agent.run",
	              "kind": "SPAN_KIND_SERVER",
	              "startTimeUnixNano": "1767225600000000000",
	              "endTimeUnixNano": 1767225600500000000,
	              "attributes": [
	                {"key": "openinference.span.kind", "value": {"stringValue": "AGENT"}},
	                {"key": "llm.token_count.prompt", "value": {"intValue": "10"}},
	                {"key": "llm.token_count.completion", "value": {"intValue": 20}},
	                {"key": "input.value", "value": {"stringValue": "ask question"}},
	                {"key": "output.value", "value": {"stringValue": "final answer"}},
	                {"key": "tags", "value": {"arrayValue": {"values": [{"stringValue": "a"}, {"boolValue": true}]}}},
	                {"key": "meta", "value": {"kvlistValue": {"values": [{"key": "score", "value": {"doubleValue": 0.95}}]}}},
	                {"key": "raw_bytes", "value": {"bytesValue": "aGVsbG8="}}
	              ],
	              "status": {"code": "STATUS_CODE_ERROR", "message": "boom"}
	            },
	            {
	              "traceId": "5b8efff798038103d269b633813fc60c",
	              "spanId": "eee19b7ec3c1b179",
	              "parentSpanId": "eee19b7ec3c1b174",
	              "name": "event-fallback",
	              "kind": 3,
	              "startTimeUnixNano": "1767225600100000000",
	              "endTimeUnixNano": "1767225600200000000",
	              "events": [
	                {"name": "gen_ai.content.prompt", "attributes": [{"key": "gen_ai.prompt", "value": {"stringValue": "ev-in"}}]},
	                {"name": "gen_ai.content.completion", "attributes": [{"key": "gen_ai.completion", "value": {"stringValue": "ev-out"}}]}
	              ],
	              "status": {"code": 0}
	            }
	          ]
	        }
	      ]
	    }
	  ]
	}`

	decoded, err := DecodeJSON([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	spans, err := Map(decoded, "ws-json", time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(spans) != 2 {
		t.Fatalf("expected 2 spans, got %d", len(spans))
	}
	s0 := spans[0]
	if s0.TraceID != "5b8efff798038103d269b633813fc60c" || s0.SpanID != "eee19b7ec3c1b174" {
		t.Fatalf("expected lowercase hex ids, got %+v", s0)
	}
	if s0.Kind != "agent" || s0.Status != "error" || s0.StatusMessage != "boom" || s0.Duration != 500*time.Millisecond {
		t.Fatalf("unexpected span 0: %+v", s0)
	}
	if s0.Input != "ask question" || s0.Output != "final answer" || s0.InputTokens != 10 || s0.OutputTokens != 20 {
		t.Fatalf("unexpected span 0 llm fields: %+v", s0)
	}
	if s0.Attributes["service.name"] != "py-agent" || s0.Attributes["raw_bytes"] != "aGVsbG8=" {
		t.Fatalf("unexpected span 0 attrs: %+v", s0.Attributes)
	}

	s1 := spans[1]
	if s1.Kind != "client" || s1.Status != "" || s1.Input != "ev-in" || s1.Output != "ev-out" {
		t.Fatalf("unexpected span 1: %+v", s1)
	}
}

func TestMapValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{
			name: "zero trace id",
			json: `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"00000000000000000000000000000000","spanId":"1111111111111111","name":"x","startTimeUnixNano":"1000"}]}]}]}`,
		},
		{
			name: "short span id",
			json: `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"1234","name":"x","startTimeUnixNano":"1000"}]}]}]}`,
		},
		{
			name: "end before start",
			json: `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"1111111111111111","name":"x","startTimeUnixNano":"2000","endTimeUnixNano":"1000"}]}]}]}`,
		},
		{
			name: "missing name",
			json: `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"1111111111111111","startTimeUnixNano":"1000"}]}]}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decoded, err := DecodeJSON([]byte(tc.json))
			if err != nil {
				t.Fatalf("decode failed: %v", err)
			}
			if _, err := Map(decoded, "ws", time.Now()); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestNaNAndInfDoubleValuesValidateCleanly(t *testing.T) {
	traceID, _ := hex.DecodeString("5b8efff798038103d269b633813fc60c")
	spanID, _ := hex.DecodeString("eee19b7ec3c1b174")
	req := &collectorv1.ExportTraceServiceRequest{
		ResourceSpans: []*tracev1.ResourceSpans{{
			ScopeSpans: []*tracev1.ScopeSpans{{
				Spans: []*tracev1.Span{{
					TraceId:           traceID,
					SpanId:            spanID,
					Name:              "nan-span",
					StartTimeUnixNano: 1767225600_000_000_000,
					EndTimeUnixNano:   1767225600_001_000_000,
					Attributes: []*commonv1.KeyValue{
						{Key: "score_nan", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_DoubleValue{DoubleValue: math.NaN()}}},
						{Key: "score_inf", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_DoubleValue{DoubleValue: math.Inf(1)}}},
					},
				}},
			}},
		}},
	}
	raw, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	spans, err := MapProtobuf(raw, "ws", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	if err := spans[0].Validate(); err != nil {
		t.Fatalf("expected span with NaN/Inf double attrs to validate cleanly, got %v", err)
	}
	if spans[0].Attributes["score_nan"] != "NaN" || spans[0].Attributes["score_inf"] != "+Inf" {
		t.Fatalf("unexpected converted values: %+v", spans[0].Attributes)
	}
}
