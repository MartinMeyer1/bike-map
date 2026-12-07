// Package telemetry exports traces, metrics and logs over OTLP (HTTP), set
// up by the standard OTEL_* environment variables only. Without an endpoint
// nothing is installed: the OpenTelemetry API stays a no-op.
package telemetry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
)

// ServiceName is the default service.name; OTEL_SERVICE_NAME overrides it.
const ServiceName = "bike-map"

type signals struct{ traces, metrics, logs bool }

// enabledSignals tells which signals have an OTLP endpoint, general or
// signal-specific. OTEL_SDK_DISABLED=true turns them all off.
func enabledSignals(getenv func(string) string) signals {
	if strings.EqualFold(getenv("OTEL_SDK_DISABLED"), "true") {
		return signals{}
	}
	all := getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != ""
	return signals{
		traces:  all || getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") != "",
		metrics: all || getenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT") != "",
		logs:    all || getenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT") != "",
	}
}

// exporters of the enabled signals; nil for a disabled one.
type exporters struct {
	spans   sdktrace.SpanExporter
	metrics sdkmetric.Exporter
	logs    sdklog.Exporter
}

// Setup installs the global providers of the signals configured by the
// environment and returns the function that flushes and stops them. The
// OTLP exporters read their endpoint, headers, timeout etc. themselves.
func Setup(ctx context.Context, stdout io.Writer) (shutdown func(context.Context) error, err error) {
	on := enabledSignals(os.Getenv)
	var exp exporters
	if on.traces {
		if exp.spans, err = otlptracehttp.New(ctx); err != nil {
			return nil, err
		}
	}
	if on.metrics {
		if exp.metrics, err = otlpmetrichttp.New(ctx); err != nil {
			return nil, err
		}
	}
	if on.logs {
		if exp.logs, err = otlploghttp.New(ctx); err != nil {
			return nil, err
		}
	}
	// Later options win: OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES
	// override the default name.
	res, err := resource.New(ctx,
		resource.WithAttributes(semconv.ServiceName(ServiceName)),
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
	)
	if err != nil {
		return nil, err
	}
	return install(res, exp, stdout), nil
}

// install sets the global providers of the given exporters.
func install(res *resource.Resource, exp exporters, stdout io.Writer) func(context.Context) error {
	var stops []func(context.Context) error
	var logs *sdklog.LoggerProvider

	if exp.spans != nil {
		tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(exp.spans))
		otel.SetTracerProvider(tp)
		stops = append(stops, tp.Shutdown)
	}
	if exp.metrics != nil {
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp.metrics)))
		otel.SetMeterProvider(mp)
		stops = append(stops, mp.Shutdown)
		if err := processMetrics(mp); err != nil {
			slog.Error("process metrics", "error", err)
		}
	}
	if exp.logs != nil {
		logs = sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewBatchProcessor(exp.logs)))
		otel.SetLoggerProvider(logs)
		stops = append(stops, logs.Shutdown)
	}

	// slog's default also takes the standard log package's output: the
	// log.Printf calls come out as JSON too.
	var provider log.LoggerProvider
	if logs != nil {
		provider = logs
	}
	slog.SetDefault(slog.New(newLogHandler(stdout, provider)))

	return func(ctx context.Context) error {
		var errs []error
		for _, stop := range stops {
			errs = append(errs, stop(ctx))
		}
		return errors.Join(errs...)
	}
}
