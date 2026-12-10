package server

import (
	"strings"
	"testing"
)

// /api/metrics renders Prometheus text-format counters the engine already knows.
// The renderer is pure (counts in, text out) so its format is unit-tested without
// a database.

func TestRenderMetricsIsPrometheusFormat(t *testing.T) {
	out := renderMetrics(metricsCounts{
		TasksTotal:      12,
		TasksByStatus:   map[string]int{"running": 2, "done": 9, "failed": 1},
		FindingsBySeverity: map[string]int{"critical": 1, "high": 3},
		UptimeSeconds:   3600,
	})
	for _, want := range []string{
		"# HELP blackdragon_tasks_total",
		"# TYPE blackdragon_tasks_total gauge",
		"blackdragon_tasks_total 12",
		`blackdragon_tasks_by_status{status="running"} 2`,
		`blackdragon_findings_by_severity{severity="high"} 3`,
		"blackdragon_uptime_seconds 3600",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q\n%s", want, out)
		}
	}
}

func TestRenderMetricsEmptyIsValid(t *testing.T) {
	out := renderMetrics(metricsCounts{UptimeSeconds: 0})
	if !strings.Contains(out, "# TYPE blackdragon_tasks_total gauge") {
		t.Fatalf("empty metrics must still declare the gauge:\n%s", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Fatal("Prometheus text must end with a newline")
	}
}

// The /api/metrics renderer exposes the request counters from the middleware.
func TestRenderMetricsHTTPRequests(t *testing.T) {
	out := renderMetrics(metricsCounts{
		HTTPRequests: map[string]int{`method="GET",route="tasks",status="200"`: 3},
	})
	if !strings.Contains(out, `blackdragon_http_requests_total{method="GET",route="tasks",status="200"} 3`) {
		t.Fatalf("missing http request metric:\n%s", out)
	}
}
