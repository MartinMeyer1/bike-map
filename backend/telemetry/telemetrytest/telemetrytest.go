// Package telemetrytest records the spans and metrics of a test binary in
// memory. The global providers can be set once only for instruments created
// before (package-level ones), so one SDK serves the whole binary: spans are
// reset per test, metrics are read as deltas from a baseline.
package telemetrytest

import (
	"context"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

var (
	once   sync.Once
	spans  *tracetest.InMemoryExporter
	reader *sdkmetric.ManualReader
)

func install() {
	once.Do(func() {
		spans = tracetest.NewInMemoryExporter()
		otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans)))
		reader = sdkmetric.NewManualReader()
		otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	})
}

// Spans forgets the spans ended so far and returns a function giving those
// ended since. Tests using it must not run in parallel.
func Spans(t testing.TB) func() tracetest.SpanStubs {
	t.Helper()
	install()
	spans.Reset()
	return spans.GetSpans
}

// Named returns the spans of that name.
func Named(all tracetest.SpanStubs, name string) tracetest.SpanStubs {
	var out tracetest.SpanStubs
	for _, s := range all {
		if s.Name == name {
			out = append(out, s)
		}
	}
	return out
}

// Attr returns the value of a span attribute, and whether it is set.
func Attr(s tracetest.SpanStub, key attribute.Key) (attribute.Value, bool) {
	for _, kv := range s.Attributes {
		if kv.Key == key {
			return kv.Value, true
		}
	}
	return attribute.Value{}, false
}

// Metrics reads metrics as changes since it was called.
type Metrics struct {
	baseline metricdata.ResourceMetrics
}

// NewMetrics takes the baseline the deltas are measured from.
func NewMetrics(t testing.TB) *Metrics {
	t.Helper()
	install()
	return &Metrics{baseline: collect(t)}
}

// Delta is the change since the baseline of the data points of the metric
// having all the given attributes: the sum of a counter, the number of
// measurements of a histogram.
func (m *Metrics) Delta(t testing.TB, name string, attrs ...attribute.KeyValue) float64 {
	t.Helper()
	return value(collect(t), name, attrs) - value(m.baseline, name, attrs)
}

// Gauge is the current value of a gauge (summed over matching points), and
// whether it has any matching point.
func (m *Metrics) Gauge(t testing.TB, name string, attrs ...attribute.KeyValue) (float64, bool) {
	t.Helper()
	rm := collect(t)
	return value(rm, name, attrs), len(points(rm, name, attrs)) > 0
}

// Attributes returns the attribute sets of a metric's data points.
func (m *Metrics) Attributes(t testing.TB, name string) []attribute.Set {
	t.Helper()
	return points(collect(t), name, nil)
}

func collect(t testing.TB) metricdata.ResourceMetrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	return rm
}

func matches(set attribute.Set, attrs []attribute.KeyValue) bool {
	for _, kv := range attrs {
		if v, ok := set.Value(kv.Key); !ok || v != kv.Value {
			return false
		}
	}
	return true
}

func value(rm metricdata.ResourceMetrics, name string, attrs []attribute.KeyValue) float64 {
	var total float64
	forEach(rm, name, attrs, func(_ attribute.Set, v float64) { total += v })
	return total
}

func points(rm metricdata.ResourceMetrics, name string, attrs []attribute.KeyValue) []attribute.Set {
	var sets []attribute.Set
	forEach(rm, name, attrs, func(s attribute.Set, _ float64) { sets = append(sets, s) })
	return sets
}

func forEach(rm metricdata.ResourceMetrics, name string, attrs []attribute.KeyValue, f func(attribute.Set, float64)) {
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			switch d := m.Data.(type) {
			case metricdata.Sum[int64]:
				for _, p := range d.DataPoints {
					if matches(p.Attributes, attrs) {
						f(p.Attributes, float64(p.Value))
					}
				}
			case metricdata.Sum[float64]:
				for _, p := range d.DataPoints {
					if matches(p.Attributes, attrs) {
						f(p.Attributes, p.Value)
					}
				}
			case metricdata.Gauge[int64]:
				for _, p := range d.DataPoints {
					if matches(p.Attributes, attrs) {
						f(p.Attributes, float64(p.Value))
					}
				}
			case metricdata.Gauge[float64]:
				for _, p := range d.DataPoints {
					if matches(p.Attributes, attrs) {
						f(p.Attributes, p.Value)
					}
				}
			case metricdata.Histogram[float64]:
				for _, p := range d.DataPoints {
					if matches(p.Attributes, attrs) {
						f(p.Attributes, float64(p.Count))
					}
				}
			case metricdata.Histogram[int64]:
				for _, p := range d.DataPoints {
					if matches(p.Attributes, attrs) {
						f(p.Attributes, float64(p.Count))
					}
				}
			}
		}
	}
}
