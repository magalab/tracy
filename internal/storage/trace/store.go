package trace

import (
	"context"
	"errors"
	domain "github.com/magalab/tracy/internal/trace"
)

var (
	ErrTooLarge      = errors.New("trace exceeds response limits")
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrNotFound      = errors.New("trace resource not found")
)

type TracePageOptions struct {
	Cursor        string
	Limit         int
	WithoutDetail bool
}

type TracePage struct {
	Spans      []domain.Span
	NextCursor string
}

type Store interface {
	Append(ctx context.Context, spans []domain.Span) error
	GetTrace(ctx context.Context, workspaceID, traceID string) ([]domain.Span, error)
	GetTracePage(ctx context.Context, workspaceID, traceID string, opts TracePageOptions) (TracePage, error)
	GetSpan(ctx context.Context, workspaceID, traceID, spanID string) (domain.Span, error)
	ListTraces(ctx context.Context, query domain.Query) (domain.Page, error)
	Metrics(ctx context.Context, query domain.MetricsQuery) (domain.Metrics, error)
}
