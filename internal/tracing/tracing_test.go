package tracing

import (
	"context"
	"testing"
)

// The tracer is opt-in: with OTEL_EXPORTER_OTLP_ENDPOINT unset, Setup must return
// a usable no-op shutdown and never error. A dead collector must not become a hard
// failure on startup.
func TestSetupDisabledWhenNoEndpoint(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	shutdown, err := Setup(context.Background(), "test")
	if err != nil {
		t.Fatalf("disabled must not error: %v", err)
	}
	if shutdown == nil {
		t.Fatal("shutdown must be non-nil even when disabled")
	}
	if tracerEnabled() {
		t.Fatal("tracer must be disabled when endpoint is unset")
	}
	_ = shutdown(context.Background())
}

func TestParseEndpoint(t *testing.T) {
	h, insecure := ParseEndpoint("http://collector:4318")
	if h != "collector:4318" || !insecure {
		t.Fatalf("got %q insecure=%v", h, insecure)
	}
	h2, insecure2 := ParseEndpoint("https://collector:4318")
	if h2 != "collector:4318" || insecure2 {
		t.Fatalf("https: got %q insecure=%v", h2, insecure2)
	}
}
