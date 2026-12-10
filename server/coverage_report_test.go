package server

import (
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// The coverage deliverable renders the task's coverage ledger to Markdown via
// report.BuildCoverage (single renderer). These tests pin the handler's data
// shaping without a live DB.

func TestCoverageMarkdownNilLedger(t *testing.T) {
	out := coverageMarkdown(nil)
	if !strings.Contains(strings.ToLower(out), "no coverage ledger") {
		t.Fatalf("a nil ledger must render the no-ledger body, got %q", out)
	}
}

func TestCoverageMarkdownRendersLedger(t *testing.T) {
	l := &db.CoverageLedger{
		Entries: []db.CoverageEntry{{Surface: "https://t/a", RiskArea: "sqli", Outcome: db.OutcomeNoIssueFound, Evidence: "e", Reason: "r"}},
		Completeness: &db.CoverageCompleteness{Complete: false, State: "paused", Caveat: "paused"},
	}
	out := coverageMarkdown(l)
	if !strings.Contains(out, "## Coverage") || !strings.Contains(out, "sqli") {
		t.Fatalf("a ledger must render its coverage section, got %q", out)
	}
}
