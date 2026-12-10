// Package tracing wires an OPT-IN OpenTelemetry tracer. When
// OTEL_EXPORTER_OTLP_ENDPOINT is unset, Setup returns a no-op provider: the app
// behaves exactly as today, emits no spans, and makes no network call. A dead
// collector with the endpoint set must not break startup or requests — the
// exporter batches in the background and errors are dropped.
package tracing

import (
	"context"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

var enabled atomic.Bool

// tracerEnabled reports whether a real provider was installed (tests + hot-path
// shortcuts use it).
func tracerEnabled() bool { return enabled.Load() }

// ParseEndpoint splits an OTLP endpoint URL into host:port and whether the scheme
// is plaintext http (insecure). An empty string returns ("", false).
func ParseEndpoint(raw string) (host string, insecure bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false
	}
	return u.Host, u.Scheme == "http"
}

// Setup installs the global tracer provider. With no endpoint it is a no-op that
// returns a shutdown func and nil error. The returned shutdown is always non-nil.
func Setup(ctx context.Context, serviceVersion string) (shutdown func(context.Context) error, err error) {
	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if endpoint == "" {
		otel.SetTracerProvider(trace.NewNoopTracerProvider())
		enabled.Store(false)
		return func(context.Context) error { return nil }, nil
	}
	host, insecure := ParseEndpoint(endpoint)
	opts := []otlptracehttp.Option{
		otlptracehttp.WithEndpoint(host),
		otlptracehttp.WithTimeout(5 * time.Second),
	}
	if insecure {
		opts = append(opts, otlptracehttp.WithInsecure())
	}
	exp, eerr := otlptracehttp.New(ctx, opts...)
	if eerr != nil {
		// Fail-open: a bad endpoint must not stop the server. Fall back to no-op.
		otel.SetTracerProvider(trace.NewNoopTracerProvider())
		enabled.Store(false)
		return func(context.Context) error { return nil }, nil
	}
	res, _ := resource.New(ctx, resource.WithAttributes(
		semconv.ServiceName("blackdragon"),
		semconv.ServiceVersion(serviceVersion),
	))
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp), // batched: never blocks the request path
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)
	enabled.Store(true)
	return tp.Shutdown, nil
}

// spanRouteClasses mirrors server/httpmetrics.go's bounded vocabulary so span names
// are bounded too. Kept here (not imported) to avoid an import cycle
// server -> tracing -> server.
var spanRouteClasses = map[string]bool{
	"tasks": true, "exploration": true, "findings": true, "traffic": true,
	"assets": true, "companies": true, "report": true, "reports": true,
	"llm": true, "agents": true, "mcp": true, "skills": true, "tools": true,
	"intercept": true, "settings": true, "knowledge": true, "rbac": true,
	"audit": true, "metrics": true, "health": true, "ready": true, "auth": true,
	"browser": true, "notify": true, "sync": true, "workspace": true,
}

// SpanRouteName maps a path to its bounded route class for a span name.
func SpanRouteName(path string) string {
	p := strings.TrimPrefix(path, "/api/")
	if i := strings.IndexByte(p, '/'); i >= 0 {
		p = p[:i]
	}
	if spanRouteClasses[p] {
		return p
	}
	return "other"
}

// StartRequestSpan opens a request span named by the bounded route class and
// returns an end func that records the status and ends the span. When tracing is
// disabled this is a cheap no-op (no allocation beyond the interface call).
func StartRequestSpan(ctx context.Context, method, path string) (context.Context, func(status int)) {
	if !enabled.Load() {
		return ctx, func(int) {}
	}
	ctx, span := otel.Tracer("blackdragon/http").Start(ctx, method+" "+SpanRouteName(path))
	return ctx, func(status int) {
		span.SetAttributes(attribute.Int("http.status_code", status))
		span.End()
	}
}
