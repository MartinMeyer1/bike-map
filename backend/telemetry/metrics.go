package telemetry

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/host"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel/metric"
)

// processMetrics records the Go runtime, the host (CPU, memory, network:
// read from /proc, no cgo) and the process uptime.
func processMetrics(mp metric.MeterProvider) error {
	start := time.Now()
	uptime := func(_ context.Context, o metric.Float64Observer) error {
		o.Observe(time.Since(start).Seconds())
		return nil
	}
	_, err := mp.Meter(ServiceName).Float64ObservableGauge("process.uptime",
		metric.WithUnit("s"), metric.WithDescription("Time since the process started."),
		metric.WithFloat64Callback(uptime))
	return errors.Join(err,
		runtime.Start(runtime.WithMeterProvider(mp)),
		host.Start(host.WithMeterProvider(mp)),
	)
}
