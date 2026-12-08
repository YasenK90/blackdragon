package review

import (
	"context"
	"strings"
	"testing"
)

// Rubric: Dark-Moon's false-positive downgrade patterns as data. Each classifies a
// claim; the reviewer uses it to downgrade a "confirmed" that is really a lead.

func TestRubricDowngradesKnownFalsePositives(t *testing.T) {
	cases := []struct {
		claim string
		want  bool // true = the rubric wants a downgrade
	}{
		{"reflects the payload but only a bare HTTP 200 on an SPA route", true},
		{"a differential response confirmed the issue", true},
		{"stored XSS is persisted but not executed", true},
		{"the config file is served but not executed", true},
		{"a public Stripe pk_live key was found in the bundle", true},
		{"Sentry DSN exposed in client code", true},
		{"NEXT_PUBLIC_ secret shipped to the browser", true},
		{"the token carries an in-band 'demo / example / do not use' disclaimer", true},
		// real findings are not downgraded by the rubric
		{"blind SSRF fired an OOB callback from the target's egress IP with the token", false},
		{"IDOR returns another user's full PII record", false},
	}
	for _, c := range cases {
		if got := RuleDowngrade(c.claim) != nil; got != c.want {
			t.Errorf("RuleDowngrade(%q) wants downgrade = %v, want %v", c.claim, got, c.want)
		}
	}
}

// The numeric score is a floor the reviewer cannot raise above: a high-confidence
// LLM Accept with a KILL score is Rejected.
type acceptAll struct{}

func (acceptAll) Review(_ context.Context, in ReviewInput) (Verdict, string, error) {
	return Accept, "the model is confident", nil
}

func TestLLMReviewerFloorOverridesAccept(t *testing.T) {
	r := NewLLMReviewer(acceptAll{})
	in := ReviewInput{FindingID: 1, Severity: "critical", Claim: "confirmed SQLi"}
	in.Score = 40 // < BandKill: the floor forbids acceptance regardless of the model
	v, reason, err := r.Review(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if v != Reject {
		t.Fatalf("a KILL score must force Reject even on a model Accept, got %v", v)
	}
	if !strings.Contains(reason, "score") {
		t.Fatalf("reason should cite the score floor, got %q", reason)
	}
}

func TestLLMReviewerPassesThroughAboveFloor(t *testing.T) {
	r := NewLLMReviewer(acceptAll{})
	in := ReviewInput{FindingID: 2, Severity: "high", Claim: "IDOR with PII", Score: 90}
	if v, _, _ := r.Review(context.Background(), in); v != Accept {
		t.Fatalf("above the floor the model's Accept stands, got %v", v)
	}
}
