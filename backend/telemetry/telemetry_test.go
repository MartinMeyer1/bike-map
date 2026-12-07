package telemetry

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	lognoop "go.opentelemetry.io/otel/log/noop"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// TestSignalsFollowTheStandardVariables guarantees telemetry is configured
// by the OTEL_* variables only: without an endpoint nothing is exported (a
// dev machine or CI never tries to reach a collector), a signal-specific
// endpoint enables that signal alone, and OTEL_SDK_DISABLED wins.
func TestSignalsFollowTheStandardVariables(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		want signals
	}{
		{"nothing set", nil, signals{}},
		{"one endpoint for all", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "https://otlp.example"}, signals{true, true, true}},
		{"metrics only", map[string]string{"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "https://otlp.example/v1/metrics"}, signals{metrics: true}},
		{"SDK disabled", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "https://otlp.example", "OTEL_SDK_DISABLED": "true"}, signals{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := enabledSignals(func(k string) string { return c.env[k] })
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// TestWithoutEndpointEverythingIsNoop guarantees that a backend started
// without OTEL configuration installs no SDK: nothing buffers, nothing
// exports, and stopping it has nothing to flush.
func TestWithoutEndpointEverythingIsNoop(t *testing.T) {
	for _, k := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"} {
		t.Setenv(k, "")
	}
	// Other tests of this binary install SDK providers.
	restoreLogging(t)
	otel.SetTracerProvider(tracenoop.NewTracerProvider())
	otel.SetMeterProvider(metricnoop.NewMeterProvider())
	otel.SetLoggerProvider(lognoop.NewLoggerProvider())
	shutdown, err := Setup(context.Background(), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); ok {
		t.Error("an SDK tracer provider is installed")
	}
	if _, ok := otel.GetMeterProvider().(*sdkmetric.MeterProvider); ok {
		t.Error("an SDK meter provider is installed")
	}
	if _, ok := otel.GetLoggerProvider().(*sdklog.LoggerProvider); ok {
		t.Error("an SDK logger provider is installed")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Error(err)
	}
}

// TestShutdownFlushesEverySignal guarantees nothing buffered is lost when the
// backend stops: the last spans, metrics and logs go out at shutdown, not at
// the next export interval that never comes.
func TestShutdownFlushesEverySignal(t *testing.T) {
	spans := &spanExporter{}
	metrics := &metricExporter{}
	logs := &logExporter{}
	shutdown := install(resource.Empty(), exporters{spans: spans, metrics: metrics, logs: logs}, &bytes.Buffer{})

	ctx := context.Background()
	_, span := otel.Tracer("test").Start(ctx, "work")
	span.End()
	counter, _ := otel.Meter("test").Int64Counter("test.counter")
	counter.Add(ctx, 1)
	var rec log.Record
	rec.SetBody(attribute.StringValue("hello"))
	otel.GetLoggerProvider().Logger("test").Emit(ctx, rec)

	if err := shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if n := spans.count(); n != 1 {
		t.Errorf("%d spans exported, want 1", n)
	}
	if !metrics.exported() {
		t.Error("metrics not exported at shutdown")
	}
	if n := logs.count(); n != 1 {
		t.Errorf("%d logs exported, want 1", n)
	}
}

// spanExporter counts the spans exported (tracetest.InMemoryExporter
// forgets them at shutdown).
type spanExporter struct {
	mu sync.Mutex
	n  int
}

func (e *spanExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.n += len(spans)
	return nil
}
func (e *spanExporter) Shutdown(context.Context) error { return nil }
func (e *spanExporter) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.n
}

// metricExporter records whether anything was exported.
type metricExporter struct {
	mu  sync.Mutex
	got []metricdata.ResourceMetrics
}

func (e *metricExporter) Temporality(k sdkmetric.InstrumentKind) metricdata.Temporality {
	return sdkmetric.DefaultTemporalitySelector(k)
}
func (e *metricExporter) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(k)
}
func (e *metricExporter) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got = append(e.got, *rm)
	return nil
}
func (e *metricExporter) ForceFlush(context.Context) error { return nil }
func (e *metricExporter) Shutdown(context.Context) error   { return nil }
func (e *metricExporter) names() map[string]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	names := map[string]bool{}
	for _, rm := range e.got {
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				names[m.Name] = true
			}
		}
	}
	return names
}
func (e *metricExporter) exported() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, rm := range e.got {
		for _, sm := range rm.ScopeMetrics {
			if len(sm.Metrics) > 0 {
				return true
			}
		}
	}
	return false
}

// logExporter keeps the records exported.
type logExporter struct {
	mu      sync.Mutex
	records []sdklog.Record
}

func (e *logExporter) Export(_ context.Context, records []sdklog.Record) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range records {
		e.records = append(e.records, r.Clone())
	}
	return nil
}
func (e *logExporter) all() []sdklog.Record {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.records
}
func (e *logExporter) ForceFlush(context.Context) error { return nil }
func (e *logExporter) Shutdown(context.Context) error   { return nil }
func (e *logExporter) count() int                       { return len(e.all()) }
