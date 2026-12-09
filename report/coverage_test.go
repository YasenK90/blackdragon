package report

import (
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// The coverage report renders the coverage ledger honestly: an incomplete or
// blocked run is never shown as "covered", and an unexamined risk class is never
// shown as clean.

func TestBuildCoverageMarksIncomplete(t *testing.T) {
	l := &db.CoverageLedger{
		Entries: []db.CoverageEntry{
			{Surface: "https://t/a", RiskArea: "sqli", Outcome: db.OutcomeNoIssueFound, Evidence: "3 payloads", Reason: "tested"},
		},
		Unexamined: []string{"xss"},
		Completeness: &db.CoverageCompleteness{Complete: false, State: "paused", Caveat: "run paused after 4h"},
	}
	md := BuildCoverage(l)
	if !strings.Contains(md, "paused") || !strings.Contains(strings.ToLower(md), "incomplete") {
		t.Fatalf("incomplete run must be marked, got:\n%s", md)
	}
	if !strings.Contains(md, "xss") || !strings.Contains(strings.ToLower(md), "unexamined") {
		t.Fatalf("an unexamined risk class must be listed as unexamined, got:\n%s", md)
	}
}

func TestBuildCoverageCompleteHasNoCaveatBanner(t *testing.T) {
	l := &db.CoverageLedger{
		Entries: []db.CoverageEntry{{Surface: "x", RiskArea: "sqli", Outcome: db.OutcomeReported, Evidence: "e", Reason: "r"}},
		Completeness: &db.CoverageCompleteness{Complete: true, State: "complete", Caveat: ""},
	}
	md := BuildCoverage(l)
	if strings.Contains(strings.ToLower(md), "incomplete") {
		t.Fatalf("a complete run must not read incomplete:\n%s", md)
	}
}

func TestBuildCoverageBlockedNotCovered(t *testing.T) {
	// A blocked-unverified surface (environment blocked it) must not read as covered.
	l := &db.CoverageLedger{
		Entries: []db.CoverageEntry{{Surface: "https://t/b", RiskArea: "rce", Outcome: db.OutcomeNeedsFollowUp, Reason: "environment blocked"}},
		Gaps:    []db.CoverageGap{{Kind: db.GapNeedsFollowUp, RiskArea: "rce"}},
		Completeness: &db.CoverageCompleteness{Complete: false, State: "aborted", Caveat: "aborted"},
	}
	md := BuildCoverage(l)
	if !strings.Contains(strings.ToLower(md), "needs") || strings.Contains(strings.ToLower(md), "covered: rce") {
		t.Fatalf("a needs-follow-up surface must not read as covered:\n%s", md)
	}
}
