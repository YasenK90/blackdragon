package verify

import (
	"context"

	"github.com/blackdragon/blackdragon/review"
)

// SeverityGate applies the capability severity floor inside the chain: a
// capability goal proved by non-high/critical evidence is a Kill. It shares the
// logic used by agent.capabilityEvidenceError so the two cannot drift; here the
// finding carries whether it is a capability goal and its evidence severity.
type CapabilityFloor struct{}

func (CapabilityFloor) Name() string { return "severity-floor" }

func (CapabilityFloor) Check(_ context.Context, f *Finding) (review.Verdict, string) {
	if !f.Evidence.CapabilityGoal {
		return review.Accept, ""
	}
	sev := lowerTrim(f.Severity)
	if sev != "high" && sev != "critical" {
		return review.Reject, "capability goal requires a high/critical finding, got " + sev
	}
	return review.Accept, ""
}

// ScoreGate applies the evidence-sufficiency score as a floor: it may Reject
// (<55) or Downgrade (55–74) or Accept-as-floor (>=75). It never forces
// acceptance past the reviewer — Accept here means "the floor permits it".
type ScoreGate struct{}

func (ScoreGate) Name() string { return "evidence-score" }

func (ScoreGate) Check(_ context.Context, f *Finding) (review.Verdict, string) {
	s := Score(f.Evidence)
	v := s.Verdict()
	detail := "score " + itoa(s.Score) + " -> " + v.String()
	if s.ProbableCap {
		detail += " (probable-cap: no independent artifact)"
	}
	return v, detail
}

// ReviewerGate runs the independent reviewer as the final, authoritative gate.
// The score gate upstream is a floor it cannot raise above; this gate may still
// Reject or Downgrade a finding the floor permitted.
type ReviewerGate struct {
	Reviewer review.Reviewer
}

func (ReviewerGate) Name() string { return "reviewer" }

func (g ReviewerGate) Check(ctx context.Context, f *Finding) (review.Verdict, string) {
	v, reason, err := review.Review(ctx, g.Reviewer, review.ReviewInput{
		FindingID: f.ID,
		Severity:  f.Severity,
		Claim:     f.Claim,
	})
	if err != nil {
		return review.Reject, "review unavailable (fail-closed): " + err.Error()
	}
	return v, reason
}
