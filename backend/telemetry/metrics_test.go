package telemetry

import (
	"bytes"
	"context"
	"testing"

	"go.opentelemetry.io/otel/sdk/resource"
)

// TestProcessMetricsAreExported guarantees the Go runtime, the host (CPU,
// memory, network) and the uptime are exported with the metrics: the
// dashboards' resource panels read them.
func TestProcessMetricsAreExported(t *testing.T) {
	restoreLogging(t)
	metrics := &metricExporter{}
	shutdown := install(resource.Empty(), exporters{metrics: metrics}, &bytes.Buffer{})
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	names := metrics.names()
	for _, want := range []string{
		"go.goroutine.count", "go.memory.used",
		"process.cpu.time", "system.cpu.time", "system.memory.usage", "system.network.io",
		"process.uptime",
	} {
		if !names[want] {
			t.Errorf("%s not exported", want)
		}
	}
}
