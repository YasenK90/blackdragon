package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/blackdragon/blackdragon/internal/tracing"
)

// The request passes through both the metrics wrapper and the per-request span
// without its status changing. Exercises the same two pieces handlerFor composes
// (metrics.wrap + tracing.StartRequestSpan), without the auth gate in between.
func TestMetricsAndSpanPassThrough(t *testing.T) {
	h := newHTTPMetrics()
	var sawSpan bool
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// tracing is off by default in tests; StartRequestSpan must still be safe.
		_, end := tracing.StartRequestSpan(r.Context(), r.Method, r.URL.Path)
		sawSpan = true
		end(200)
		w.WriteHeader(200)
	})
	rec := httptest.NewRecorder()
	h.wrap(inner).ServeHTTP(rec, httptest.NewRequest("GET", "/api/tasks/1/x", nil))
	if !sawSpan {
		t.Fatal("inner handler not reached through wrapped chain")
	}
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if h.countFor("GET", "tasks", "200") != 1 {
		t.Fatalf("metrics not recorded through span+metrics chain")
	}
}
