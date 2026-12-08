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
	})
	if err != nil {
		t.Fatalf("non-confirmed findings must not block: %v", err)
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
