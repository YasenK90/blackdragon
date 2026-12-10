package server

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// metricsCounts is the data the /api/metrics handler gathers from the engine.
// It is counts only — no finding bodies, no targets — so the public scrape
// surface leaks nothing beyond aggregate numbers.
type metricsCounts struct {
	TasksTotal         int
	TasksByStatus      map[string]int
	FindingsBySeverity map[string]int
	// HTTPRequests holds pre-formatted label sets (method=..,route=..,status=..) ->
	// count, from the bounded-label request middleware (server/httpmetrics.go).
	HTTPRequests  map[string]int
	UptimeSeconds int64
}

// renderMetrics produces Prometheus text exposition format (text/plain;
// version=0.0.4). Pure: same counts → same text.
func renderMetrics(c metricsCounts) string {
	var b strings.Builder
	writeGauge := func(name, help string, value int) {
		fmt.Fprintf(&b, "# HELP %s %s\n", name, help)
		fmt.Fprintf(&b, "# TYPE %s gauge\n", name)
		fmt.Fprintf(&b, "%s %d\n", name, value)
	}
	writeLabeled := func(name, help, label string, m map[string]int) {
		fmt.Fprintf(&b, "# HELP %s %s\n", name, help)
		fmt.Fprintf(&b, "# TYPE %s gauge\n", name)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s{%s=%q} %d\n", name, label, k, m[k])
		}
	}

	writeGauge("blackdragon_tasks_total", "Total tasks.", c.TasksTotal)
	writeLabeled("blackdragon_tasks_by_status", "Tasks by status.", "status", c.TasksByStatus)
	writeLabeled("blackdragon_findings_by_severity", "Findings by severity.", "severity", c.FindingsBySeverity)
	// Request counters: keys are already full label sets (method=..,route=..,status=..).
	if len(c.HTTPRequests) > 0 {
		fmt.Fprintf(&b, "# HELP blackdragon_http_requests_total Total API requests handled.\n")
		fmt.Fprintf(&b, "# TYPE blackdragon_http_requests_total counter\n")
		keys := make([]string, 0, len(c.HTTPRequests))
		for k := range c.HTTPRequests {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "blackdragon_http_requests_total{%s} %d\n", k, c.HTTPRequests[k])
		}
	}
	writeGauge("blackdragon_uptime_seconds", "Process uptime in seconds.", int(c.UptimeSeconds))
	return b.String()
}

// metrics serves Prometheus text-format counters. Public scrape endpoint; counts
// only (no per-finding data). It is read-only and never a source of truth.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	c := metricsCounts{
		TasksByStatus:      map[string]int{},
		FindingsBySeverity: map[string]int{},
		HTTPRequests:       s.httpMetricsFor().labelCounts(),
		UptimeSeconds:      int64(time.Since(processStart).Seconds()),
	}
	if s.m != nil && s.m.pg != nil {
		if rows, err := s.m.pg.Query(`SELECT COALESCE(status,''), count(*) FROM tasks WHERE deleted_at IS NULL GROUP BY status`); err == nil {
			for rows.Next() {
				var st string
				var n int
				if rows.Scan(&st, &n) == nil {
					c.TasksByStatus[st] = n
					c.TasksTotal += n
				}
			}
			rows.Close()
		}
		if rows, err := s.m.pg.Query(`SELECT COALESCE(severity,''), count(*) FROM findings GROUP BY severity`); err == nil {
			for rows.Next() {
				var sev string
				var n int
				if rows.Scan(&sev, &n) == nil {
					c.FindingsBySeverity[sev] = n
				}
			}
			rows.Close()
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(renderMetrics(c)))
}

// processStart is the server's start time for the uptime gauge.
var processStart = time.Now()
