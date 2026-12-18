package server

// Request metrics with a BOUNDED label set. Labeling by the raw request path (or a
// task id) would make /api/metrics a memory sink: every distinct id mints a new
// series. So the only labels are method + a coarse route CLASS (the first path
// segment under /api) + status. Two ids on the same class share one bucket.
//
// This is a plain, lock-guarded counter map — not a full Prometheus histograms —
// because the endpoint (server/metrics.go) renders text format and the cardinality
// is what matters. Durations are tracked as a running sum + count per class.

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// routeClasses is the fixed vocabulary a route class may take. Anything not here
// maps to "other". Keep it small and stable.
var routeClasses = map[string]bool{
	"tasks": true, "exploration": true, "findings": true, "traffic": true,
	"assets": true, "companies": true, "report": true, "reports": true,
	"llm": true, "agents": true, "mcp": true, "skills": true, "tools": true,
	"intercept": true, "settings": true, "knowledge": true, "rbac": true,
	"audit": true, "metrics": true, "health": true, "ready": true, "auth": true,
	"browser": true, "notify": true,
	"sync": true, "workspace": true,
}

// routeClass maps a path to its coarse class: the first segment under /api/, or
// "other". Bounded by construction — no id or sub-path survives.
func routeClass(path string) string {
	p := strings.TrimPrefix(path, "/api/")
	if i := strings.IndexByte(p, '/'); i >= 0 {
		p = p[:i]
	}
	if routeClasses[p] {
		return p
	}
	return "other"
}

type httpMetricKey struct{ method, class, status string }

type durationAgg struct {
	sum   time.Duration
	count int64
}

// httpMetrics holds bounded request counters and per-class duration aggregates.
type httpMetrics struct {
	mu        sync.Mutex
	counts    map[httpMetricKey]int64
	durations map[string]durationAgg // class -> sum/count
}

func newHTTPMetrics() *httpMetrics {
	return &httpMetrics{counts: map[httpMetricKey]int64{}, durations: map[string]durationAgg{}}
}

// record tallies one request into its (method, class, status) bucket and folds its
// duration into the class aggregate.
func (h *httpMetrics) record(method, path string, status int, d time.Duration) {
	class := routeClass(path)
	key := httpMetricKey{method, class, strconv.Itoa(status)}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.counts[key]++
	if class != "other" {
		agg := h.durations[class]
		agg.sum += d
		agg.count++
		h.durations[class] = agg
	}
}

// countFor reports the count for one (method, class, status) bucket. Tests use it;
// the renderer iterates all buckets. status is the numeric code as a string.
func (h *httpMetrics) countFor(method, class, status string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.counts[httpMetricKey{method, class, status}]
}

// snapshot returns the counters as a stable, sorted slice of (labelSet, count) for
// the metrics renderer, plus per-class duration aggregates.
func (h *httpMetrics) snapshot() ([]httpSeries, []httpDuration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	series := make([]httpSeries, 0, len(h.counts))
	for k, n := range h.counts {
		series = append(series, httpSeries{method: k.method, class: k.class, status: k.status, count: n})
	}
	sort.Slice(series, func(i, j int) bool {
		if series[i].class != series[j].class {
			return series[i].class < series[j].class
		}
		if series[i].method != series[j].method {
			return series[i].method < series[j].method
		}
		return series[i].status < series[j].status
	})
	durs := make([]httpDuration, 0, len(h.durations))
	for class, agg := range h.durations {
		durs = append(durs, httpDuration{class: class, sum: agg.sum, count: agg.count})
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i].class < durs[j].class })
	return series, durs
}

type httpSeries struct {
	method, class, status string
	count                 int64
}
type httpDuration struct {
	class string
	sum   time.Duration
	count int64
}

// statusRecorder captures the response code for the middleware.
type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.code == 0 {
		s.code = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Flush preserves streaming responses (SSE) through the metrics/request
// recorders. Without it a handler's http.Flusher type assertion fails and SSE
// endpoints answer 500 when served through Server.Handler.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// wrap records the method, route class, status and duration of every request it
// serves, without changing the response.
func (h *httpMetrics) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		code := rec.code
		if code == 0 {
			code = http.StatusOK
		}
		h.record(r.Method, r.URL.Path, code, time.Since(start))
	})
}

// httpMetricsFor returns the server's request-metrics sink, creating it once.
func (s *Server) httpMetricsFor() *httpMetrics {
	s.httpStatsOnce.Do(func() { s.httpStats = newHTTPMetrics() })
	return s.httpStats
}

// labelCounts returns the counters as pre-formatted Prometheus label sets
// (method="..",route="..",status="..") -> count, for the metrics renderer.
func (h *httpMetrics) labelCounts() map[string]int {
	series, _ := h.snapshot()
	out := make(map[string]int, len(series))
	for _, s := range series {
		out[`method="`+s.method+`",route="`+s.class+`",status="`+s.status+`"`] = int(s.count)
	}
	return out
}
