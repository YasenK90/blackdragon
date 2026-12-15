package server

import (
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// Free text from a reviewer is untrusted. Tokenizing replaces detectable values
// (URLs, emails, IPs, internal hosts) so the stored text carries placeholders,
// and the count tells a reader the text was altered rather than written that
// way.
func TestSanitizeFeedbackRedactsValues(t *testing.T) {
	in := "the summary leaks https://internal.example.com/a?token=x and admin@corp.internal (10.1.2.3)"
	out, n := sanitizeFeedback(in)
	if n == 0 {
		t.Fatalf("nothing redacted from %q", out)
	}
	for _, leak := range []string{"https://internal.example.com/a?token=x", "admin@corp.internal", "10.1.2.3"} {
		if strings.Contains(out, leak) {
			t.Errorf("stored text still contains %q:\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "URL_") || !strings.Contains(out, "EMAIL_") || !strings.Contains(out, "IP_PRIVATE_") {
		t.Errorf("expected URL/EMAIL/IP_PRIVATE placeholders in:\n%s", out)
	}
	// Clean text passes through unchanged with a zero count.
	if got, n := sanitizeFeedback("the executive summary is buried"); got != "the executive summary is buried" || n != 0 {
		t.Fatalf("clean text changed: %q (%d)", got, n)
	}
}

// The request is validated before anything is stored: vocabularies, sizes, and
// a reason for a verdict that asserts a problem.
func TestValidateFeedbackInput(t *testing.T) {
	ok := feedbackRequest{SnapshotID: 7, Category: db.FeedbackCategoryClarity, Verdict: "2", Reason: "too long"}
	if _, err := validateFeedbackInput(ok); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	cases := []struct {
		name string
		in   feedbackRequest
	}{
		{"no snapshot", feedbackRequest{Category: db.FeedbackCategoryAccuracy, Verdict: "correct"}},
		{"unknown category", feedbackRequest{SnapshotID: 1, Category: "vibes", Verdict: "correct"}},
		{"verdict wrong family", feedbackRequest{SnapshotID: 1, Category: db.FeedbackCategoryClarity, Verdict: "correct"}},
		{"unknown verdict", feedbackRequest{SnapshotID: 1, Category: db.FeedbackCategoryAccuracy, Verdict: "great"}},
		{"problem verdict without reason", feedbackRequest{SnapshotID: 1, Category: db.FeedbackCategoryAccuracy, Verdict: "incorrect"}},
		{"fail without reason", feedbackRequest{SnapshotID: 1, Category: db.FeedbackCategoryCompliance, Verdict: "fail"}},
		{"oversized reason", feedbackRequest{SnapshotID: 1, Category: db.FeedbackCategoryAccuracy, Verdict: "correct", Reason: strings.Repeat("x", maxFeedbackText+1)}},
	}
	for _, c := range cases {
		if _, err := validateFeedbackInput(c.in); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
	// A clean verdict may omit the reason.
	if _, err := validateFeedbackInput(feedbackRequest{SnapshotID: 1, Category: db.FeedbackCategoryAccuracy, Verdict: "correct"}); err != nil {
		t.Fatalf("correct without reason rejected: %v", err)
	}
}

// Validation redacts before it returns: the caller stores what comes back, so
// the redacted form is the only one that can reach the database.
func TestValidateFeedbackInputRedacts(t *testing.T) {
	got, err := validateFeedbackInput(feedbackRequest{
		SnapshotID: 1,
		Category:   db.FeedbackCategoryEvidence,
		Verdict:    "3",
		Reason:     "cites https://staging.example.com/x",
		Correction: "drop the admin@corp.internal screenshot",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Reason, "staging.example.com") || strings.Contains(got.Correction, "corp.internal") {
		t.Fatalf("validation returned raw values: %+v", got)
	}
	if got.RedactedCount == 0 {
		t.Fatalf("redaction count not reported: %+v", got)
	}
}
