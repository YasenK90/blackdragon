package verify

import "testing"

func TestCheckReportableBlocksUnprovenConfirmed(t *testing.T) {
	err := CheckReportable([]ReportableFinding{
		{ID: 1, Severity: "high", Status: "confirmed", HasReproduce: true},
		{ID: 2, Severity: "critical", Status: "confirmed", HasReproduce: false},
	})
	if err == nil {
		t.Fatal("a confirmed finding without reproduction must block the report")
	}
}

func TestCheckReportableBlocksProvisional(t *testing.T) {
	err := CheckReportable([]ReportableFinding{
		{ID: 3, Severity: "medium", Status: "confirmed", HasReproduce: true, Provisional: true},
	})
	if err == nil {
		t.Fatal("a provisional verdict must block the report")
	}
}

func TestCheckReportableAllowsNonConfirmed(t *testing.T) {
	err := CheckReportable([]ReportableFinding{
		{ID: 4, Status: "false_positive", HasReproduce: false},
		{ID: 5, Status: "duplicate", HasReproduce: false},
		{ID: 6, Status: "ignored", HasReproduce: false},
		{ID: 7, Status: "open", HasReproduce: false},
		// pending / in_progress / risk_accepted are the common states and are NOT
		// confirmed: treating them as blocking would freeze nearly every report.
		{ID: 10, Status: "pending", HasReproduce: false},
		{ID: 11, Status: "in_progress", HasReproduce: false},
		{ID: 12, Status: "risk_accepted", HasReproduce: false},
	})
	if err != nil {
		t.Fatalf("non-confirmed findings must not block: %v", err)
	}
}

func TestCheckReportableBlocksResolvedWithoutRepro(t *testing.T) {
	// A resolved/fixed finding was confirmed first, so its reproduction is still owed.
	err := CheckReportable([]ReportableFinding{{ID: 13, Status: "resolved", HasReproduce: false}})
	if err == nil {
		t.Fatal("a resolved finding lacking reproduction must block")
	}
}

func TestCheckReportableAllowsProvenConfirmed(t *testing.T) {
	err := CheckReportable([]ReportableFinding{
		{ID: 8, Severity: "high", Status: "confirmed", HasReproduce: true},
		{ID: 9, Severity: "low", Status: "exploited", HasReproduce: true},
	})
	if err != nil {
		t.Fatalf("proven confirmed findings must pass: %v", err)
	}
}
