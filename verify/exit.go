package verify

import (
	"fmt"
	"strings"
)

// ReportableFinding is the minimal per-finding state the exit gate checks. The
// caller (report generation) supplies these from the task's findings.
type ReportableFinding struct {
	ID           int64
	Severity     string
	Status       string // triage status
	HasReproduce bool   // observation + reproduction + impact evidence present
	Provisional  bool   // a verdict is still provisional (not final)
}

// CheckReportable is Redcat's machine exit gate: a deliverable may not be
// generated while any *confirmed* finding lacks reproduction/impact evidence, or
// while any provisional verdict remains. false_positive / duplicate / ignored
// findings are not confirmed and do not block. Returns a non-nil error naming the
// first blocker so the operator can act.
func CheckReportable(findings []ReportableFinding) error {
	for _, f := range findings {
		if !isConfirmed(f.Status) {
			continue
		}
		if f.Provisional {
			return fmt.Errorf("report blocked: finding #%d still has a provisional verdict; finalise it before generating a deliverable", f.ID)
		}
		if !f.HasReproduce {
			return fmt.Errorf("report blocked: confirmed finding #%d (%s) has no observation + reproduction + impact evidence; prove it or re-triage it before generating a deliverable", f.ID, f.Severity)
		}
	}
	return nil
}

func isConfirmed(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "false_positive", "false-positive", "duplicate", "ignored", "open":
		return false
	}
	// confirmed / exploited / anything else that names a real vuln blocks.
	return true
}
