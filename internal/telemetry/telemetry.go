package telemetry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutmetric"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Config controls OpenTelemetry exporters.
type Config struct {
	ServiceVersion string
	Endpoint       string
	Stdout         bool
	FilePath       string
	// Writer overrides stdout/file output when non-nil (used in tests).
	Writer io.Writer
}

// PhaseSummary captures wall-clock duration and heap allocation for a single run phase.
type PhaseSummary struct {
	Phase       string
	Duration    time.Duration
	HeapAllocMB float64
}

// Instruments holds pre-registered OTel metric instruments for ARI.
type Instruments struct {
	PhaseDuration      metric.Float64Histogram
	HTTPRequestDur     metric.Float64Histogram
	HTTPRetries        metric.Int64Counter
	ResourcesExtracted metric.Int64Counter
	HeapAllocMB        metric.Float64Gauge
}

// Telemetry wraps OTel providers, instruments, and local phase summaries.
type Telemetry struct {
	Tracer      trace.Tracer
	Meter       metric.Meter
	Instruments *Instruments

	tracerProvider *sdktrace.TracerProvider
	meterProvider  *sdkmetric.MeterProvider
	file           *os.File

	mu        sync.Mutex
	summaries []PhaseSummary
}

// Init configures OpenTelemetry tracing and metrics for ari-go.
func Init(ctx context.Context, cfg Config) (*Telemetry, error) {
	version := cfg.ServiceVersion
	if version == "" {
		version = "dev"
	}

	res := resource.NewSchemaless(
		attribute.String("service.name", "ari-go"),
		attribute.String("service.version", version),
	)

	var spanExporter sdktrace.SpanExporter
	var metricReader sdkmetric.Reader
	var outFile *os.File

	switch {
	case cfg.Writer != nil:
		var err error
		spanExporter, err = stdouttrace.New(stdouttrace.WithWriter(cfg.Writer))
		if err != nil {
			return nil, fmt.Errorf("create stdout trace exporter: %w", err)
		}
		mExp, err := stdoutmetric.New(stdoutmetric.WithWriter(cfg.Writer))
		if err != nil {
			return nil, fmt.Errorf("create stdout metric exporter: %w", err)
		}
		metricReader = sdkmetric.NewPeriodicReader(mExp, sdkmetric.WithInterval(60*time.Second))

	case strings.TrimSpace(cfg.Endpoint) != "":
		var err error
		spanExporter, err = otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(strings.TrimSpace(cfg.Endpoint)))
		if err != nil {
			return nil, fmt.Errorf("create OTLP trace exporter: %w", err)
		}
		mExp, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(strings.TrimSpace(cfg.Endpoint)))
		if err != nil {
			return nil, fmt.Errorf("create OTLP metric exporter: %w", err)
		}
		metricReader = sdkmetric.NewPeriodicReader(mExp, sdkmetric.WithInterval(15*time.Second))

	case cfg.Stdout || strings.TrimSpace(cfg.FilePath) != "":
		w := io.Writer(os.Stdout)
		if strings.TrimSpace(cfg.FilePath) != "" {
			f, err := os.Create(cfg.FilePath)
			if err != nil {
				return nil, fmt.Errorf("create otel output file %q: %w", cfg.FilePath, err)
			}
			outFile = f
			w = f
		}
		var err error
		spanExporter, err = stdouttrace.New(stdouttrace.WithWriter(w))
		if err != nil {
			if outFile != nil {
				_ = outFile.Close()
			}
			return nil, fmt.Errorf("create stdout trace exporter: %w", err)
		}
		mExp, err := stdoutmetric.New(stdoutmetric.WithWriter(w))
		if err != nil {
			if outFile != nil {
				_ = outFile.Close()
			}
			return nil, fmt.Errorf("create stdout metric exporter: %w", err)
		}
		metricReader = sdkmetric.NewPeriodicReader(mExp, sdkmetric.WithInterval(60*time.Second))

	default:
		// In-process no-network providers so spans/metrics still work without external exporters.
		metricReader = sdkmetric.NewManualReader()
	}

	tpOpts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	if spanExporter != nil {
		tpOpts = append(tpOpts, sdktrace.WithBatcher(spanExporter))
	}
	tp := sdktrace.NewTracerProvider(tpOpts...)
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(metricReader),
	)

	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)

	tracer := tp.Tracer("github.com/mace-ltd/azure-resource-inventory-go")
	meter := mp.Meter("github.com/mace-ltd/azure-resource-inventory-go")

	inst, err := registerInstruments(meter)
	if err != nil {
		_ = tp.Shutdown(ctx)
		_ = mp.Shutdown(ctx)
		if outFile != nil {
			_ = outFile.Close()
		}
		return nil, err
	}

	return &Telemetry{
		Tracer:         tracer,
		Meter:          meter,
		Instruments:    inst,
		tracerProvider: tp,
		meterProvider:  mp,
		file:           outFile,
	}, nil
}

func registerInstruments(meter metric.Meter) (*Instruments, error) {
	phaseDur, err := meter.Float64Histogram(
		"ari.phase.duration",
		metric.WithDescription("Wall-clock duration of each ARI execution phase in seconds"),
		metric.WithUnit("s"),
	)
	if err != nil {
		return nil, fmt.Errorf("register ari.phase.duration: %w", err)
	}

	httpDur, err := meter.Float64Histogram(
		"ari.http.request.duration",
		metric.WithDescription("Duration of Azure ARM/ARG HTTP requests in seconds"),
		metric.WithUnit("s"),
	)
	if err != nil {
		return nil, fmt.Errorf("register ari.http.request.duration: %w", err)
	}

	httpRetries, err := meter.Int64Counter(
		"ari.http.retries",
		metric.WithDescription("Number of HTTP retries due to 429/5xx throttling or transient errors"),
	)
	if err != nil {
		return nil, fmt.Errorf("register ari.http.retries: %w", err)
	}

	resExtracted, err := meter.Int64Counter(
		"ari.resources.extracted",
		metric.WithDescription("Count of Azure items extracted by collector kind"),
	)
	if err != nil {
		return nil, fmt.Errorf("register ari.resources.extracted: %w", err)
	}

	heapMB, err := meter.Float64Gauge(
		"ari.memory.heap_alloc_mb",
		metric.WithDescription("Go heap allocation in MiB at the end of each phase"),
		metric.WithUnit("MiBy"),
	)
	if err != nil {
		return nil, fmt.Errorf("register ari.memory.heap_alloc_mb: %w", err)
	}

	return &Instruments{
		PhaseDuration:      phaseDur,
		HTTPRequestDur:     httpDur,
		HTTPRetries:        httpRetries,
		ResourcesExtracted: resExtracted,
		HeapAllocMB:        heapMB,
	}, nil
}

// RecordPhase executes fn inside a child OTel span, recording phase duration and heap allocation.
func (t *Telemetry) RecordPhase(ctx context.Context, phase string, fn func(context.Context) error) error {
	ctx, span := t.Tracer.Start(ctx, "ari."+phase, trace.WithAttributes(attribute.String("ari.phase", phase)))
	start := time.Now()
	err := fn(ctx)
	dur := time.Since(start)

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	heapMB := float64(ms.HeapAlloc) / (1024 * 1024)

	span.SetAttributes(
		attribute.Float64("ari.duration_seconds", dur.Seconds()),
		attribute.Float64("ari.heap_alloc_mb", heapMB),
	)

	if t.Instruments != nil {
		attrs := metric.WithAttributes(attribute.String("phase", phase))
		t.Instruments.PhaseDuration.Record(ctx, dur.Seconds(), attrs)
		t.Instruments.HeapAllocMB.Record(ctx, heapMB, attrs)
	}

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.End()

	t.mu.Lock()
	t.summaries = append(t.summaries, PhaseSummary{
		Phase:       phase,
		Duration:    dur,
		HeapAllocMB: heapMB,
	})
	t.mu.Unlock()

	return err
}

// Summaries returns a copy of recorded phase timings and heap metrics.
func (t *Telemetry) Summaries() []PhaseSummary {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]PhaseSummary, len(t.summaries))
	copy(out, t.summaries)
	return out
}

// Shutdown flushes and closes OTel providers and any open output file.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	var errs []error
	if t.tracerProvider != nil {
		if err := t.tracerProvider.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if t.meterProvider != nil {
		if err := t.meterProvider.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if t.file != nil {
		if err := t.file.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
