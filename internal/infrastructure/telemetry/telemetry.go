package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"google.golang.org/grpc"
)

// InitTracer initializes an OpenTelemetry TracerProvider with an OTLP gRPC exporter.
// If otlpEndpoint is empty or "disabled", it sets up a fallback tracer without crashing.
func InitTracer(ctx context.Context, serviceName, serviceVersion, otlpEndpoint string) (*sdktrace.TracerProvider, func(context.Context) error, error) {
	// Global W3C Trace Context and Baggage propagation
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	if otlpEndpoint == "" || otlpEndpoint == "disabled" {
		slog.Info("🔍 [OpenTelemetry] Tracing exporter desabilitado (sem endpoint OTLP)")
		tp := sdktrace.NewTracerProvider()
		otel.SetTracerProvider(tp)
		return tp, tp.Shutdown, nil
	}

	slog.Info("🔍 [OpenTelemetry] Conectando ao coletor OTLP",
		slog.String("service", serviceName),
		slog.String("endpoint", otlpEndpoint),
	)

	exporter, err := otlptracegrpc.New(ctx,
		otlptracegrpc.WithInsecure(),
		otlptracegrpc.WithEndpoint(otlpEndpoint),
		otlptracegrpc.WithDialOption(grpc.WithInsecure()),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("falha ao criar exportador OTLP: %w", err)
	}

	env := os.Getenv("ENVIRONMENT")
	if env == "" {
		env = "development"
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceNameKey.String(serviceName),
			semconv.ServiceVersionKey.String(serviceVersion),
			semconv.DeploymentEnvironmentKey.String(env),
		),
		resource.WithProcess(),
		resource.WithOS(),
		resource.WithHost(),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("falha ao configurar resource telemetry: %w", err)
	}

	bsp := sdktrace.NewBatchSpanProcessor(exporter)
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithResource(res),
		sdktrace.WithSpanProcessor(bsp),
	)

	otel.SetTracerProvider(tp)
	slog.Info("✅ [OpenTelemetry] TracerProvider inicializado com sucesso!", slog.String("service", serviceName))

	return tp, tp.Shutdown, nil
}
