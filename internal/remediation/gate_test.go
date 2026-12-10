package remediation

import "testing"

// Remediable is the gate: a finding may be remediated only when it is a real,
// proven vulnerability (confirmed and carrying reproduction evidence). An
// unproven or non-confirmed finding is refused with a named reason.

func TestRemediableAcceptsProven(t *testing.T) {
	f := Finding{ID: 1, Status: "confirmed", Severity: "high", Evidence: []string{"req"}}
	if err := Remediable(f); err != nil {
		t.Fatalf("a proven confirmed finding must be remediable: %v", err)
	}
}

func TestRemediableRefusesUnconfirmed(t *testing.T) {
	for _, st := range []string{"pending", "in_progress", "false_positive", "duplicate", "ignored", ""} {
		if err := Remediable(Finding{ID: 1, Status: st, Evidence: []string{"req"}}); err == nil {
			t.Errorf("status %q must not be remediable", st)
		}
	}
}

func TestRemediableRefusesNoEvidence(t *testing.T) {
	if err := Remediable(Finding{ID: 1, Status: "confirmed"}); err == nil {
		t.Fatal("a confirmed finding with no evidence must not be remediable")
	}
}
