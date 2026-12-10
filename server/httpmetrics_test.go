package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Request metrics must use a bounded label set: two concrete ids on the same route
// class share one bucket, and an unmapped path falls to "other". Labeling by the
// raw path would blow up cardinality.
func TestHTTPMetricsBoundedLabels(t *testing.T) {
	h := newHTTPMetrics()
	h.record("GET", "/api/tasks/123/coverage", 200, 5*time.Millisecond)
	h.record("GET", "/api/tasks/456/coverage", 200, 7*time.Millisecond)
	if n := h.countFor("GET", "tasks", "200"); n != 2 {
		t.Fatalf("route class bucket count = %d, want 2", n)
	}
}

func TestHTTPMetricsRouteClassUnknown(t *testing.T) {
	h := newHTTPMetrics()
	h.record("POST", "/api/weird/unmapped", 404, time.Millisecond)
	if n := h.countFor("POST", "other", "404"); n != 1 {
		t.Fatalf("unmapped route must fall to 'other', got %d", n)
	}
}

// The middleware must not change the response a handler produces.
func TestHTTPMetricsMiddlewarePassesThrough(t *testing.T) {
	h := newHTTPMetrics()
	hnd := h.wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest("GET", "/api/tasks/9/x", nil))
	if rec.Code != 204 {
		t.Fatalf("status = %d, want 204 (middleware changed it)", rec.Code)
	}
}
