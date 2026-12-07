package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	stdlog "log"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
)

// restoreLogging puts the default loggers back after a test replaced them.
func restoreLogging(t *testing.T) {
	logger, flags, out := slog.Default(), stdlog.Flags(), stdlog.Writer()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		stdlog.SetFlags(flags)
		stdlog.SetOutput(out)
	})
}

// TestLogsAreJSONWithTheirTrace guarantees every log line on stdout is one
// JSON object, and that a line logged during a request carries its trace
// and span ids: from a log in Loki one reaches the trace in Tempo.
func TestLogsAreJSONWithTheirTrace(t *testing.T) {
	restoreLogging(t)
	var stdout bytes.Buffer
	shutdown := install(resource.Empty(), exporters{spans: &spanExporter{}}, &stdout)
	defer shutdown(context.Background())

	ctx, span := otel.Tracer("test").Start(context.Background(), "request")
	slog.InfoContext(ctx, "tile rendered", "zoom", 12)
	span.End()

	var line map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &line); err != nil {
		t.Fatalf("not one JSON object: %q", stdout.String())
	}
	if line["msg"] != "tile rendered" || line["level"] != "INFO" || line["zoom"] != float64(12) {
		t.Errorf("got %v", line)
	}
	sc := span.SpanContext()
	if line["trace_id"] != sc.TraceID().String() || line["span_id"] != sc.SpanID().String() {
		t.Errorf("trace_id %v span_id %v, want %s %s", line["trace_id"], line["span_id"], sc.TraceID(), sc.SpanID())
	}
}

// TestLogsWithoutTraceHaveNoTraceID guarantees a log outside any request
// carries no empty or zero trace id.
func TestLogsWithoutTraceHaveNoTraceID(t *testing.T) {
	restoreLogging(t)
	var stdout bytes.Buffer
	shutdown := install(resource.Empty(), exporters{}, &stdout)
	defer shutdown(context.Background())

	slog.Info("started")
	if strings.Contains(stdout.String(), "trace_id") {
		t.Errorf("got %s", stdout.String())
	}
}

// TestStandardLogGoesThroughSlog guarantees the log.Printf calls of the
// codebase (and of libraries) come out as JSON too, and are exported.
func TestStandardLogGoesThroughSlog(t *testing.T) {
	restoreLogging(t)
	var stdout bytes.Buffer
	logs := &logExporter{}
	shutdown := install(resource.Empty(), exporters{logs: logs}, &stdout)

	stdlog.Printf("Synced %d trails", 3)
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	var line map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &line); err != nil || line["msg"] != "Synced 3 trails" {
		t.Errorf("got %q", stdout.String())
	}
	if logs.count() != 1 {
		t.Errorf("%d logs exported, want 1", logs.count())
	}
}

// TestExportedLogsCarryTheirTrace guarantees the OTLP log records are tied
// to the span they were logged in.
func TestExportedLogsCarryTheirTrace(t *testing.T) {
	restoreLogging(t)
	logs := &logExporter{}
	shutdown := install(resource.Empty(), exporters{spans: &spanExporter{}, logs: logs}, &bytes.Buffer{})

	ctx, span := otel.Tracer("test").Start(context.Background(), "request")
	slog.ErrorContext(ctx, "extract failed")
	span.End()
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	records := logs.all()
	if len(records) != 1 {
		t.Fatalf("%d logs exported, want 1", len(records))
	}
	if got := records[0].TraceID(); got != span.SpanContext().TraceID() {
		t.Errorf("trace id %s, want %s", got, span.SpanContext().TraceID())
	}
	if got := records[0].SeverityText(); got != "ERROR" {
		t.Errorf("severity %s", got)
	}
}
