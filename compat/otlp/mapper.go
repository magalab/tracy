package otlp

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	domain "github.com/magalab/tracy/internal/trace"
	collectorv1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
)

var (
	inputAttrKeys = []string{
		"cozeloop.input",
		"input.value",
		"gen_ai.input.messages",
		"gen_ai.prompt",
		"traceloop.entity.input",
		"llm.prompts",
	}
	outputAttrKeys = []string{
		"cozeloop.output",
		"output.value",
		"gen_ai.output.messages",
		"gen_ai.completion",
		"traceloop.entity.output",
		"llm.completions",
	}
	inputTokenKeys = []string{
		"gen_ai.usage.input_tokens",
		"gen_ai.usage.prompt_tokens",
		"llm.usage.prompt_tokens",
		"llm.token_count.prompt",
		"cozeloop.input_tokens",
	}
	outputTokenKeys = []string{
		"gen_ai.usage.output_tokens",
		"gen_ai.usage.completion_tokens",
		"llm.usage.completion_tokens",
		"llm.token_count.completion",
		"cozeloop.output_tokens",
	}
)

// Map converts an OTLP ExportTraceServiceRequest into Tracy domain spans.
func Map(req *collectorv1.ExportTraceServiceRequest, workspaceID string, receivedAt time.Time) ([]domain.Span, error) {
	if req == nil {
		return nil, nil
	}
	receivedUTC := receivedAt.UTC()
	var result []domain.Span

	for _, rs := range req.GetResourceSpans() {
		resourceAttrs := keyValuesToMap(rs.GetResource().GetAttributes())
		for _, ss := range rs.GetScopeSpans() {
			scope := ss.GetScope()
			scopeName := scope.GetName()
			scopeVersion := scope.GetVersion()
			for _, sp := range ss.GetSpans() {
				mapped, err := mapSpan(sp, workspaceID, receivedUTC, resourceAttrs, scopeName, scopeVersion)
				if err != nil {
					return nil, err
				}
				result = append(result, mapped)
			}
		}
	}
	return result, nil
}

func mapSpan(sp *tracev1.Span, workspaceID string, receivedAt time.Time, resourceAttrs map[string]any, scopeName, scopeVersion string) (domain.Span, error) {
	traceIDBytes := sp.GetTraceId()
	if len(traceIDBytes) != 16 || isAllZero(traceIDBytes) {
		return domain.Span{}, fmt.Errorf("trace_id must be a non-zero 16-byte identifier")
	}
	spanIDBytes := sp.GetSpanId()
	if len(spanIDBytes) != 8 || isAllZero(spanIDBytes) {
		return domain.Span{}, fmt.Errorf("span_id must be a non-zero 8-byte identifier")
	}
	var parentSpanID string
	if parentBytes := sp.GetParentSpanId(); len(parentBytes) > 0 {
		if len(parentBytes) != 8 {
			return domain.Span{}, fmt.Errorf("parent_span_id must be an 8-byte identifier")
		}
		if !isAllZero(parentBytes) {
			parentSpanID = hex.EncodeToString(parentBytes)
		}
	}
	if sp.GetName() == "" {
		return domain.Span{}, fmt.Errorf("span name is required")
	}
	startNano := sp.GetStartTimeUnixNano()
	if startNano == 0 || startNano > math.MaxInt64 {
		return domain.Span{}, fmt.Errorf("invalid start_time_unix_nano")
	}
	endNano := sp.GetEndTimeUnixNano()
	var duration time.Duration
	if endNano != 0 {
		if endNano < startNano {
			return domain.Span{}, fmt.Errorf("end_time_unix_nano must be greater than or equal to start_time_unix_nano")
		}
		diff := endNano - startNano
		if diff > math.MaxInt64 {
			return domain.Span{}, fmt.Errorf("span duration overflows int64")
		}
		duration = time.Duration(diff)
	}

	attrs := keyValuesToMap(sp.GetAttributes())
	if attrs == nil {
		attrs = make(map[string]any)
	}

	input, inputKey := extractPayload(attrs, inputAttrKeys)
	if inputKey != "" {
		delete(attrs, inputKey)
	}
	output, outputKey := extractPayload(attrs, outputAttrKeys)
	if outputKey != "" {
		delete(attrs, outputKey)
	}
	if input == "" || output == "" {
		evInput, evOutput := extractPayloadsFromEvents(sp.GetEvents())
		if input == "" {
			input = evInput
		}
		if output == "" {
			output = evOutput
		}
	}

	inputTokens := extractNonNegativeInt64(attrs, inputTokenKeys)
	outputTokens := extractNonNegativeInt64(attrs, outputTokenKeys)
	logID := extractFirstString(attrs, "cozeloop.log_id", "log_id")
	kind := resolveSpanKind(attrs, sp.GetKind())
	status, statusMsg := resolveStatus(sp.GetStatus())

	// Attach key OpenTelemetry metadata without exceeding Tracy's attribute count cap.
	addIfRoom := func(k string, v any) {
		if v == nil || k == "" {
			return
		}
		if _, exists := attrs[k]; exists {
			return
		}
		if len(attrs) < domain.MaxAttributesCount {
			attrs[k] = v
		}
	}
	if serviceName, ok := resourceAttrs["service.name"]; ok {
		addIfRoom("service.name", serviceName)
	}
	if scopeName != "" {
		addIfRoom("otel.scope.name", scopeName)
	}
	if scopeVersion != "" {
		addIfRoom("otel.scope.version", scopeVersion)
	}
	if otelKind := otelSpanKindName(sp.GetKind()); otelKind != "" {
		addIfRoom("otel.span.kind", otelKind)
	}
	if len(resourceAttrs) > 0 {
		keys := make([]string, 0, len(resourceAttrs))
		for k := range resourceAttrs {
			if k == "service.name" {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			addIfRoom(k, resourceAttrs[k])
		}
	}
	if len(attrs) == 0 {
		attrs = nil
	}

	return domain.Span{
		WorkspaceID:   workspaceID,
		TraceID:       hex.EncodeToString(traceIDBytes),
		SpanID:        hex.EncodeToString(spanIDBytes),
		ParentSpanID:  parentSpanID,
		LogID:         logID,
		Name:          sp.GetName(),
		Kind:          kind,
		StartTime:     time.Unix(0, int64(startNano)).UTC(),
		ReceivedAt:    receivedAt,
		Duration:      duration,
		Status:        status,
		StatusMessage: statusMsg,
		Input:         input,
		Output:        output,
		InputTokens:   inputTokens,
		OutputTokens:  outputTokens,
		Attributes:    attrs,
	}, nil
}

func isAllZero(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}

func keyValuesToMap(kvs []*commonv1.KeyValue) map[string]any {
	if len(kvs) == 0 {
		return nil
	}
	out := make(map[string]any, len(kvs))
	for _, kv := range kvs {
		if kv == nil || kv.GetKey() == "" {
			continue
		}
		out[kv.GetKey()] = anyValueToGo(kv.GetValue())
	}
	return out
}

func anyValueToGo(v *commonv1.AnyValue) any {
	if v == nil || v.Value == nil {
		return nil
	}
	switch val := v.Value.(type) {
	case *commonv1.AnyValue_StringValue:
		return val.StringValue
	case *commonv1.AnyValue_BoolValue:
		return val.BoolValue
	case *commonv1.AnyValue_IntValue:
		return val.IntValue
	case *commonv1.AnyValue_DoubleValue:
		if math.IsNaN(val.DoubleValue) || math.IsInf(val.DoubleValue, 0) {
			return strconv.FormatFloat(val.DoubleValue, 'g', -1, 64)
		}
		return val.DoubleValue
	case *commonv1.AnyValue_BytesValue:
		return base64.StdEncoding.EncodeToString(val.BytesValue)
	case *commonv1.AnyValue_ArrayValue:
		elems := val.ArrayValue.GetValues()
		out := make([]any, 0, len(elems))
		for _, elem := range elems {
			out = append(out, anyValueToGo(elem))
		}
		return out
	case *commonv1.AnyValue_KvlistValue:
		return keyValuesToMap(val.KvlistValue.GetValues())
	default:
		return nil
	}
}

func extractPayload(attrs map[string]any, keys []string) (string, string) {
	for _, key := range keys {
		raw, ok := attrs[key]
		if !ok || raw == nil {
			continue
		}
		if s := valueToPayloadString(raw); s != "" {
			return s, key
		}
	}
	return "", ""
}

func extractPayloadsFromEvents(events []*tracev1.Span_Event) (string, string) {
	var input, output string
	for _, ev := range events {
		if ev == nil {
			continue
		}
		evAttrs := keyValuesToMap(ev.GetAttributes())
		switch ev.GetName() {
		case "gen_ai.content.prompt":
			if input == "" {
				input = valueToPayloadString(evAttrs["gen_ai.prompt"])
			}
		case "gen_ai.content.completion":
			if output == "" {
				output = valueToPayloadString(evAttrs["gen_ai.completion"])
			}
		case "gen_ai.user.message":
			if input == "" {
				input = valueToPayloadString(evAttrs["content"])
			}
		case "gen_ai.choice":
			if output == "" {
				if msg, ok := evAttrs["message"]; ok {
					output = valueToPayloadString(msg)
				} else {
					output = valueToPayloadString(evAttrs["content"])
				}
			}
		}
	}
	return input, output
}

func valueToPayloadString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(encoded)
}

func extractFirstString(attrs map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := attrs[key]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func extractNonNegativeInt64(attrs map[string]any, keys []string) int64 {
	for _, key := range keys {
		raw, ok := attrs[key]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case int64:
			if v >= 0 {
				return v
			}
		case int:
			if v >= 0 {
				return int64(v)
			}
		case float64:
			if v >= 0 && v == math.Trunc(v) {
				return int64(v)
			}
		case string:
			if parsed, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && parsed >= 0 {
				return parsed
			}
		}
	}
	return 0
}

func resolveSpanKind(attrs map[string]any, kind tracev1.Span_SpanKind) string {
	if v := extractFirstString(attrs, "cozeloop.span_type", "openinference.span.kind"); v != "" {
		return strings.ToLower(v)
	}
	if op := strings.ToLower(extractFirstString(attrs, "gen_ai.operation.name")); op != "" {
		switch op {
		case "chat", "text_completion", "generate_content", "embeddings":
			return "llm"
		case "execute_tool":
			return "tool"
		case "invoke_agent", "create_agent":
			return "agent"
		default:
			return op
		}
	}
	if extractFirstString(attrs, "gen_ai.system", "gen_ai.request.model", "llm.model_name") != "" {
		return "llm"
	}
	if name := otelSpanKindName(kind); name != "" {
		return name
	}
	return "custom"
}

func otelSpanKindName(kind tracev1.Span_SpanKind) string {
	switch kind {
	case tracev1.Span_SPAN_KIND_INTERNAL:
		return "internal"
	case tracev1.Span_SPAN_KIND_SERVER:
		return "server"
	case tracev1.Span_SPAN_KIND_CLIENT:
		return "client"
	case tracev1.Span_SPAN_KIND_PRODUCER:
		return "producer"
	case tracev1.Span_SPAN_KIND_CONSUMER:
		return "consumer"
	default:
		return ""
	}
}

func resolveStatus(st *tracev1.Status) (string, string) {
	if st == nil {
		return "", ""
	}
	switch st.GetCode() {
	case tracev1.Status_STATUS_CODE_ERROR:
		return "error", st.GetMessage()
	case tracev1.Status_STATUS_CODE_OK:
		return "ok", st.GetMessage()
	default:
		return "", st.GetMessage()
	}
}
