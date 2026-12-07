package telemetry

import (
	"context"
	"io"
	"log/slog"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
)

// newLogHandler writes JSON lines to stdout, with the trace and span ids of
// the context, and hands the records to provider (nil: stdout only).
func newLogHandler(stdout io.Writer, provider log.LoggerProvider) slog.Handler {
	var h slog.Handler = traceIDs{slog.NewJSONHandler(stdout, nil)}
	if provider != nil {
		// The OTLP record carries the trace context itself.
		h = slog.NewMultiHandler(h, otelslog.NewHandler(ServiceName, otelslog.WithLoggerProvider(provider)))
	}
	return h
}

// traceIDs adds trace_id and span_id to the records logged within a span.
type traceIDs struct{ slog.Handler }

func (h traceIDs) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h traceIDs) WithAttrs(attrs []slog.Attr) slog.Handler {
	return traceIDs{h.Handler.WithAttrs(attrs)}
}

func (h traceIDs) WithGroup(name string) slog.Handler {
	return traceIDs{h.Handler.WithGroup(name)}
}
