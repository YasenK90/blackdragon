package server

import (
	"net/http"
	"strconv"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

// coverageMarkdown renders a coverage ledger to Markdown via report.BuildCoverage
// (the single renderer), with an explicit no-ledger body for a nil ledger.
func coverageMarkdown(l *db.CoverageLedger) string {
	if l == nil {
		return "## Coverage\n\n_No coverage ledger recorded for this run._\n"
	}
	return report.BuildCoverage(l)
}

// taskCoverageMarkdown serves a task's coverage ledger as a Markdown deliverable,
// the request path for report.BuildCoverage.
func (s *Server) taskCoverageMarkdown(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	as := s.m.Assets()
	if as == nil {
		writeErr(w, 503, "asset store not enabled")
		return
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil {
		writeErr(w, 400, "bad task id")
		return
	}
	ledger, err := as.CoverageLedger(taskID)
	if err != nil {
		writeErr(w, 500, "coverage ledger query failed")
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write([]byte(coverageMarkdown(ledger)))
}
