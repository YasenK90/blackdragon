package report

import (
	"strings"
	"testing"
)

// Regression: two findings of the same class with the same (or empty) target must
// not share a SARIF partialFingerprint — GitHub code-scanning would treat them as
// one alert and suppress the other. The fingerprint must be per-finding unique.
func TestSARIFDistinctFindingsHaveDistinctFingerprints(t *testing.T) {
	log := BuildSARIF([]SARIFFinding{
		{ID: 1, VulnClass: "sqli", Name: "login injection", Severity: "high"},   // no target
		{ID: 2, VulnClass: "sqli", Name: "search injection", Severity: "high"},  // no target, same class
	}, SARIFOptions{})
	r := log.Runs[0].Results
	if len(r) != 2 {
		t.Fatalf("results = %d, want 2", len(r))
	}
	fp0 := r[0].PartialFingerprints["primaryLocationLineHash"]
	fp1 := r[1].PartialFingerprints["primaryLocationLineHash"]
	if fp0 == "" || fp1 == "" {
		t.Fatal("fingerprints must be non-empty")
	}
	if fp0 == fp1 {
		t.Fatalf("two distinct findings share fingerprint %q — code-scanning would collapse them", fp0)
	}
}

// A re-run of the SAME finding (same id/class/target) keeps its fingerprint, so
// dismissal stickiness still works.
func TestSARIFSameFindingStableFingerprint(t *testing.T) {
	f := SARIFFinding{ID: 7, VulnClass: "xss", Severity: "high", Target: "https://t/x"}
	a := BuildSARIF([]SARIFFinding{f}, SARIFOptions{})
	b := BuildSARIF([]SARIFFinding{f}, SARIFOptions{})
	if a.Runs[0].Results[0].PartialFingerprints["primaryLocationLineHash"] != b.Runs[0].Results[0].PartialFingerprints["primaryLocationLineHash"] {
		t.Fatal("the same finding must keep a stable fingerprint across builds")
	}
}

var _ = strings.TrimSpace
