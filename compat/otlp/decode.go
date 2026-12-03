// Package otlp contains the OpenTelemetry (OTLP/HTTP) protocol boundary.
// OTLP protobuf and JSON DTOs are intentionally kept here and mapped to Tracy's domain model.
package otlp

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	domain "github.com/magalab/tracy/internal/trace"
	collectorv1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// ErrInvalidPayload indicates that the raw OTLP protobuf or JSON body could not be decoded.
var ErrInvalidPayload = errors.New("invalid OTLP payload")

// DecodeProtobuf decodes an OTLP/HTTP protobuf ExportTraceServiceRequest.
func DecodeProtobuf(body []byte) (*collectorv1.ExportTraceServiceRequest, error) {
	req := &collectorv1.ExportTraceServiceRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPayload, err)
	}
	return req, nil
}

// MapProtobuf decodes an OTLP/HTTP protobuf payload and maps it into Tracy domain spans.
func MapProtobuf(body []byte, workspaceID string, receivedAt time.Time) ([]domain.Span, error) {
	req, err := DecodeProtobuf(body)
	if err != nil {
		return nil, err
	}
	return Map(req, workspaceID, receivedAt)
}

// MapJSON decodes an OTLP/HTTP JSON payload and maps it into Tracy domain spans.
func MapJSON(body []byte, workspaceID string, receivedAt time.Time) ([]domain.Span, error) {
	req, err := DecodeJSON(body)
	if err != nil {
		return nil, err
	}
	return Map(req, workspaceID, receivedAt)
}

// EncodeProtobufResponse encodes an empty OTLP ExportTraceServiceResponse as protobuf.
func EncodeProtobufResponse() ([]byte, error) {
	return proto.Marshal(&collectorv1.ExportTraceServiceResponse{})
}

// EncodeJSONResponse returns an empty OTLP ExportTraceServiceResponse JSON object.
func EncodeJSONResponse() []byte {
	return []byte("{}")
}

// DecodeJSON decodes an OTLP/HTTP JSON ExportTraceServiceRequest according to the
// OpenTelemetry OTLP/JSON protobuf encoding specification (hex trace/span IDs,
// string-or-number 64-bit integers, and string-or-number enums).
func DecodeJSON(body []byte) (*collectorv1.ExportTraceServiceRequest, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("%w: empty JSON body", ErrInvalidPayload)
	}
	var raw jsonExportTraceRequest
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPayload, err)
	}
	req := &collectorv1.ExportTraceServiceRequest{
		ResourceSpans: make([]*tracev1.ResourceSpans, 0, len(raw.ResourceSpans)),
	}
	for _, rs := range raw.ResourceSpans {
		outRS := &tracev1.ResourceSpans{
			SchemaUrl:  rs.SchemaURL,
			ScopeSpans: make([]*tracev1.ScopeSpans, 0, len(rs.ScopeSpans)),
		}
		if rs.Resource != nil {
			attrs, err := convertJSONKeyValues(rs.Resource.Attributes)
			if err != nil {
				return nil, err
			}
			outRS.Resource = &resourcev1.Resource{
				Attributes:             attrs,
				DroppedAttributesCount: rs.Resource.DroppedAttributesCount,
			}
		}
		for _, ss := range rs.ScopeSpans {
			outSS := &tracev1.ScopeSpans{
				SchemaUrl: ss.SchemaURL,
				Spans:     make([]*tracev1.Span, 0, len(ss.Spans)),
			}
			if ss.Scope != nil {
				attrs, err := convertJSONKeyValues(ss.Scope.Attributes)
				if err != nil {
					return nil, err
				}
				outSS.Scope = &commonv1.InstrumentationScope{
					Name:                   ss.Scope.Name,
					Version:                ss.Scope.Version,
					Attributes:             attrs,
					DroppedAttributesCount: ss.Scope.DroppedAttributesCount,
				}
			}
			for _, sp := range ss.Spans {
				outSpan, err := convertJSONSpan(sp)
				if err != nil {
					return nil, err
				}
				outSS.Spans = append(outSS.Spans, outSpan)
			}
			outRS.ScopeSpans = append(outRS.ScopeSpans, outSS)
		}
		req.ResourceSpans = append(req.ResourceSpans, outRS)
	}
	return req, nil
}

type jsonExportTraceRequest struct {
	ResourceSpans []jsonResourceSpans `json:"resourceSpans"`
}

type jsonResourceSpans struct {
	Resource   *jsonResource    `json:"resource"`
	ScopeSpans []jsonScopeSpans `json:"scopeSpans"`
	SchemaURL  string           `json:"schemaUrl"`
}

type jsonResource struct {
	Attributes             []jsonKeyValue `json:"attributes"`
	DroppedAttributesCount uint32         `json:"droppedAttributesCount"`
}

type jsonScopeSpans struct {
	Scope     *jsonScope `json:"scope"`
	Spans     []jsonSpan `json:"spans"`
	SchemaURL string     `json:"schemaUrl"`
}

type jsonScope struct {
	Name                   string         `json:"name"`
	Version                string         `json:"version"`
	Attributes             []jsonKeyValue `json:"attributes"`
	DroppedAttributesCount uint32         `json:"droppedAttributesCount"`
}

type jsonSpan struct {
	TraceID                string          `json:"traceId"`
	SpanID                 string          `json:"spanId"`
	TraceState             string          `json:"traceState"`
	ParentSpanID           string          `json:"parentSpanId"`
	Name                   string          `json:"name"`
	Kind                   json.RawMessage `json:"kind"`
	StartTimeUnixNano      jsonUint64      `json:"startTimeUnixNano"`
	EndTimeUnixNano        jsonUint64      `json:"endTimeUnixNano"`
	Attributes             []jsonKeyValue  `json:"attributes"`
	DroppedAttributesCount uint32          `json:"droppedAttributesCount"`
	Events                 []jsonEvent     `json:"events"`
	Status                 *jsonStatus     `json:"status"`
}

type jsonEvent struct {
	TimeUnixNano           jsonUint64     `json:"timeUnixNano"`
	Name                   string         `json:"name"`
	Attributes             []jsonKeyValue `json:"attributes"`
	DroppedAttributesCount uint32         `json:"droppedAttributesCount"`
}

type jsonStatus struct {
	Message string          `json:"message"`
	Code    json.RawMessage `json:"code"`
}

type jsonKeyValue struct {
	Key   string        `json:"key"`
	Value *jsonAnyValue `json:"value"`
}

type jsonAnyValue struct {
	StringValue *string           `json:"stringValue"`
	BoolValue   *bool             `json:"boolValue"`
	IntValue    *jsonInt64        `json:"intValue"`
	DoubleValue *float64          `json:"doubleValue"`
	ArrayValue  *jsonArrayValue   `json:"arrayValue"`
	KvlistValue *jsonKeyValueList `json:"kvlistValue"`
	BytesValue  *string           `json:"bytesValue"`
}

type jsonArrayValue struct {
	Values []*jsonAnyValue `json:"values"`
}

type jsonKeyValueList struct {
	Values []jsonKeyValue `json:"values"`
}

type jsonUint64 uint64

func (u *jsonUint64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*u = 0
		return nil
	}
	if trimmed[0] == '"' {
		var raw string
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return err
		}
		if raw == "" {
			*u = 0
			return nil
		}
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid uint64 string %q: %w", raw, err)
		}
		*u = jsonUint64(parsed)
		return nil
	}
	parsed, err := strconv.ParseUint(string(trimmed), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid uint64 value %s: %w", string(trimmed), err)
	}
	*u = jsonUint64(parsed)
	return nil
}

type jsonInt64 int64

func (v *jsonInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*v = 0
		return nil
	}
	if trimmed[0] == '"' {
		var raw string
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return err
		}
		if raw == "" {
			*v = 0
			return nil
		}
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid int64 string %q: %w", raw, err)
		}
		*v = jsonInt64(parsed)
		return nil
	}
	parsed, err := strconv.ParseInt(string(trimmed), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid int64 value %s: %w", string(trimmed), err)
	}
	*v = jsonInt64(parsed)
	return nil
}

func convertJSONSpan(sp jsonSpan) (*tracev1.Span, error) {
	traceID, err := decodeHexID(sp.TraceID, "traceId")
	if err != nil {
		return nil, err
	}
	spanID, err := decodeHexID(sp.SpanID, "spanId")
	if err != nil {
		return nil, err
	}
	parentSpanID, err := decodeHexID(sp.ParentSpanID, "parentSpanId")
	if err != nil {
		return nil, err
	}
	kind, err := parseSpanKind(sp.Kind)
	if err != nil {
		return nil, err
	}
	attrs, err := convertJSONKeyValues(sp.Attributes)
	if err != nil {
		return nil, err
	}
	events := make([]*tracev1.Span_Event, 0, len(sp.Events))
	for _, ev := range sp.Events {
		evAttrs, err := convertJSONKeyValues(ev.Attributes)
		if err != nil {
			return nil, err
		}
		events = append(events, &tracev1.Span_Event{
			TimeUnixNano:           uint64(ev.TimeUnixNano),
			Name:                   ev.Name,
			Attributes:             evAttrs,
			DroppedAttributesCount: ev.DroppedAttributesCount,
		})
	}
	var status *tracev1.Status
	if sp.Status != nil {
		code, err := parseStatusCode(sp.Status.Code)
		if err != nil {
			return nil, err
		}
		status = &tracev1.Status{
			Message: sp.Status.Message,
			Code:    code,
		}
	}
	return &tracev1.Span{
		TraceId:                traceID,
		SpanId:                 spanID,
		TraceState:             sp.TraceState,
		ParentSpanId:           parentSpanID,
		Name:                   sp.Name,
		Kind:                   kind,
		StartTimeUnixNano:      uint64(sp.StartTimeUnixNano),
		EndTimeUnixNano:        uint64(sp.EndTimeUnixNano),
		Attributes:             attrs,
		DroppedAttributesCount: sp.DroppedAttributesCount,
		Events:                 events,
		Status:                 status,
	}, nil
}

func decodeHexID(raw, field string) ([]byte, error) {
	if raw == "" {
		return nil, nil
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid hex %s: %w", field, err)
	}
	return decoded, nil
}

func parseSpanKind(raw json.RawMessage) (tracev1.Span_SpanKind, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return tracev1.Span_SPAN_KIND_UNSPECIFIED, nil
	}
	if trimmed[0] == '"' {
		var name string
		if err := json.Unmarshal(trimmed, &name); err != nil {
			return 0, fmt.Errorf("invalid span kind: %w", err)
		}
		if val, ok := tracev1.Span_SpanKind_value[name]; ok {
			return tracev1.Span_SpanKind(val), nil
		}
		return 0, fmt.Errorf("unknown span kind %q", name)
	}
	var num int32
	if err := json.Unmarshal(trimmed, &num); err != nil {
		return 0, fmt.Errorf("invalid span kind: %w", err)
	}
	return tracev1.Span_SpanKind(num), nil
}

func parseStatusCode(raw json.RawMessage) (tracev1.Status_StatusCode, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return tracev1.Status_STATUS_CODE_UNSET, nil
	}
	if trimmed[0] == '"' {
		var name string
		if err := json.Unmarshal(trimmed, &name); err != nil {
			return 0, fmt.Errorf("invalid status code: %w", err)
		}
		if val, ok := tracev1.Status_StatusCode_value[name]; ok {
			return tracev1.Status_StatusCode(val), nil
		}
		return 0, fmt.Errorf("unknown status code %q", name)
	}
	var num int32
	if err := json.Unmarshal(trimmed, &num); err != nil {
		return 0, fmt.Errorf("invalid status code: %w", err)
	}
	return tracev1.Status_StatusCode(num), nil
}

func convertJSONKeyValues(items []jsonKeyValue) ([]*commonv1.KeyValue, error) {
	if len(items) == 0 {
		return nil, nil
	}
	result := make([]*commonv1.KeyValue, 0, len(items))
	for _, item := range items {
		val, err := convertJSONAnyValue(item.Value)
		if err != nil {
			return nil, fmt.Errorf("attribute %q: %w", item.Key, err)
		}
		result = append(result, &commonv1.KeyValue{Key: item.Key, Value: val})
	}
	return result, nil
}

func convertJSONAnyValue(v *jsonAnyValue) (*commonv1.AnyValue, error) {
	if v == nil {
		return nil, nil
	}
	switch {
	case v.StringValue != nil:
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: *v.StringValue}}, nil
	case v.BoolValue != nil:
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_BoolValue{BoolValue: *v.BoolValue}}, nil
	case v.IntValue != nil:
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_IntValue{IntValue: int64(*v.IntValue)}}, nil
	case v.DoubleValue != nil:
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_DoubleValue{DoubleValue: *v.DoubleValue}}, nil
	case v.BytesValue != nil:
		decoded, err := base64.StdEncoding.DecodeString(*v.BytesValue)
		if err != nil {
			return nil, fmt.Errorf("invalid bytesValue: %w", err)
		}
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_BytesValue{BytesValue: decoded}}, nil
	case v.ArrayValue != nil:
		values := make([]*commonv1.AnyValue, 0, len(v.ArrayValue.Values))
		for _, elem := range v.ArrayValue.Values {
			converted, err := convertJSONAnyValue(elem)
			if err != nil {
				return nil, err
			}
			values = append(values, converted)
		}
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_ArrayValue{ArrayValue: &commonv1.ArrayValue{Values: values}}}, nil
	case v.KvlistValue != nil:
		kvs, err := convertJSONKeyValues(v.KvlistValue.Values)
		if err != nil {
			return nil, err
		}
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_KvlistValue{KvlistValue: &commonv1.KeyValueList{Values: kvs}}}, nil
	default:
		return &commonv1.AnyValue{}, nil
	}
}
