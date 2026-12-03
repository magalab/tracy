package trace

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	MaxInputOutputBytes = 1 << 20
	MaxAttributesBytes  = 256 << 10
	MaxAttributesCount  = 128
	MaxSpanIDBytes      = 256
	MaxNameBytes        = 1024
)

var ErrPayloadTooLarge = errors.New("trace payload is too large")

type Span struct {
	WorkspaceID   string         `json:"workspace_id"`
	TraceID       string         `json:"trace_id"`
	SpanID        string         `json:"span_id"`
	ParentSpanID  string         `json:"parent_span_id,omitempty"`
	LogID         string         `json:"log_id,omitempty"`
	Name          string         `json:"name"`
	Kind          string         `json:"kind"`
	StartTime     time.Time      `json:"start_time"`
	ReceivedAt    time.Time      `json:"received_at"`
	Duration      time.Duration  `json:"duration"`
	Status        string         `json:"status"`
	StatusMessage string         `json:"status_message,omitempty"`
	Input         string         `json:"input,omitempty"`
	Output        string         `json:"output,omitempty"`
	InputTokens   int64          `json:"input_tokens,omitempty"`
	OutputTokens  int64          `json:"output_tokens,omitempty"`
	Attributes    map[string]any `json:"attributes,omitempty"`
}

func (s Span) Validate() error {
	if s.WorkspaceID == "" || s.TraceID == "" || s.SpanID == "" || s.Name == "" {
		return errors.New("workspace_id, trace_id, span_id and name are required")
	}
	if len(s.TraceID) > MaxSpanIDBytes || len(s.SpanID) > MaxSpanIDBytes || len(s.ParentSpanID) > MaxSpanIDBytes || len(s.LogID) > MaxSpanIDBytes || len(s.Name) > MaxNameBytes {
		return ErrPayloadTooLarge
	}
	if s.StartTime.IsZero() || s.Duration < 0 || s.Duration > 24*time.Hour {
		return fmt.Errorf("invalid start_time or duration")
	}
	if len(s.Input) > MaxInputOutputBytes || len(s.Output) > MaxInputOutputBytes {
		return ErrPayloadTooLarge
	}
	if len(s.Attributes) > MaxAttributesCount {
		return ErrPayloadTooLarge
	}
	if len(s.Attributes) > 0 {
		encoded, err := json.Marshal(s.Attributes)
		if err != nil {
			return fmt.Errorf("invalid attributes: %w", err)
		}
		if len(encoded) > MaxAttributesBytes {
			return ErrPayloadTooLarge
		}
	}
	if s.InputTokens < 0 || s.OutputTokens < 0 {
		return fmt.Errorf("token counts cannot be negative")
	}
	return nil
}

type Query struct {
	WorkspaceID, TraceID, LogID, Status, Kind, Name string
	StartTime, EndTime                              *time.Time
	MinDuration, MaxDuration                        time.Duration
	MinTokens, MaxTokens                            int64
	Limit                                           int
	Cursor                                          string
}

type Summary struct {
	WorkspaceID  string    `json:"workspace_id"`
	TraceID      string    `json:"trace_id"`
	StartTime    time.Time `json:"start_time"`
	EndTime      time.Time `json:"end_time"`
	SpanCount    int       `json:"span_count"`
	Status       string    `json:"status"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
}

type Page struct {
	Items      []Summary `json:"items"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

type MetricsQuery struct {
	WorkspaceID string
	StartTime   time.Time
	EndTime     time.Time
}

type UsageBreakdown struct {
	Key          string `json:"key"`
	SpanCount    int64  `json:"span_count"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

type Metrics struct {
	WorkspaceID    string           `json:"workspace_id"`
	StartTime      time.Time        `json:"start_time"`
	EndTime        time.Time        `json:"end_time"`
	RequestCount   int64            `json:"request_count"`
	ErrorCount     int64            `json:"error_count"`
	ErrorRate      float64          `json:"error_rate"`
	InputTokens    int64            `json:"input_tokens"`
	OutputTokens   int64            `json:"output_tokens"`
	AvgLatencyMS   float64          `json:"avg_latency_ms"`
	P50LatencyMS   float64          `json:"p50_latency_ms"`
	P95LatencyMS   float64          `json:"p95_latency_ms"`
	P99LatencyMS   float64          `json:"p99_latency_ms"`
	LatencySampled bool             `json:"latency_sampled,omitempty"`
	UsageBreakdown []UsageBreakdown `json:"usage_breakdown"`
}
