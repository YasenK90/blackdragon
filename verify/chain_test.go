package verify

import (
	"context"
	"testing"

	"github.com/blackdragon/blackdragon/review"
)

// The gate chain is the single place "may this ship?" is answered. Order matters:
// provenance -> severity floor -> evidence score (floor) -> reviewer. A Kill
// short-circuits; two gates can never disagree about the same finding.

type fakeGate struct {
	name    string
	verdict review.Verdict
	reason  string
	called  *bool
}

func (g fakeGate) Name() string { return g.name }
func (g fakeGate) Check(_ context.Context, _ *Finding) (review.Verdict, string) {
	if g.called != nil {
		*g.called = true
	}
	return g.verdict, g.reason
}

func TestChainShortCircuitsOnKill(t *testing.T) {
	var secondCalled bool
	chain := Chain{Gates: []Gate{
		fakeGate{name: "provenance", verdict: review.Reject, reason: "traffic unbound"},
		fakeGate{name: "score", verdict: review.Accept, called: &secondCalled},
	}}
	v, reasons := chain.Evaluate(context.Background(), &Finding{})
	if v != review.Reject {
		t.Fatalf("verdict = %v, want Reject", v)
	}
	if secondCalled {
		t.Fatal("a later gate ran after a Kill; the chain must short-circuit")
	}
	if len(reasons) == 0 || reasons[0].Gate != "provenance" {
		t.Fatalf("reasons = %+v, want the killing gate first", reasons)
	}
}

func TestChainPassRequiresEveryGate(t *testing.T) {
	chain := Chain{Gates: []Gate{
		fakeGate{name: "provenance", verdict: review.Accept},
		fakeGate{name: "score", verdict: review.Downgrade},
		fakeGate{name: "review", verdict: review.Accept},
	}}
	v, _ := chain.Evaluate(context.Background(), &Finding{})
	if v != review.Downgrade {
		t.Fatalf("verdict = %v, want Downgrade (the weakest non-kill gate wins)", v)
	}
}

func TestChainSeverityKillNotOverriddenByScorePass(t *testing.T) {
	chain := Chain{Gates: []Gate{
		fakeGate{name: "severity", verdict: review.Reject, reason: "capability goal needs high"},
		fakeGate{name: "score", verdict: review.Accept},
	}}
	if v, _ := chain.Evaluate(context.Background(), &Finding{}); v != review.Reject {
		t.Fatalf("a severity Kill must not be overridden by a later Accept, got %v", v)
	}
}

func TestChainAllAcceptIsAccept(t *testing.T) {
	chain := Chain{Gates: []Gate{
		fakeGate{name: "a", verdict: review.Accept},
		fakeGate{name: "b", verdict: review.Accept},
	}}
	if v, _ := chain.Evaluate(context.Background(), &Finding{}); v != review.Accept {
		t.Fatalf("all-accept = %v, want Accept", v)
	}
}

// A composed chain over the real gates: a capability goal proved by a low finding
// is killed by the severity gate before the score or reviewer run; a well-evidenced
// non-capability finding passes all gates.
func TestComposedChainSeverityKillsCapabilityGoal(t *testing.T) {
	chain := Chain{Gates: []Gate{CapabilityFloor{}, ScoreGate{}, ReviewerGate{Reviewer: review.NoOp{}}}}
	f := &Finding{Severity: "low", Evidence: Evidence{CapabilityGoal: true, RequestResponse: true, Readback: true, ImpactArtifact: true, Independent: true}}
	v, reasons := chain.Evaluate(context.Background(), f)
	if v != review.Reject || reasons[0].Gate != "severity-floor" {
		t.Fatalf("capability goal with low evidence: verdict=%v reasons=%+v", v, reasons)
	}
	if len(reasons) != 1 {
		t.Fatalf("severity Kill must short-circuit, got %d gates run", len(reasons))
	}
}

func TestComposedChainWeakEvidenceDowngrades(t *testing.T) {
	// 35 -> Reject from the score gate.
	chain := Chain{Gates: []Gate{CapabilityFloor{}, ScoreGate{}}}
	f := &Finding{Severity: "high", Evidence: Evidence{RequestResponse: true, Independent: true}}
	if v, _ := chain.Evaluate(context.Background(), f); v != review.Reject {
		t.Fatalf("thin evidence must be rejected by the score gate, got %v", v)
	}
}

func TestReviewerGateFailClosedOnError(t *testing.T) {
	gate := ReviewerGate{} // nil reviewer -> error -> Reject
	if v, _ := gate.Check(context.Background(), &Finding{}); v != review.Reject {
		t.Fatalf("nil reviewer must fail closed (Reject), got %v", v)
	}
}
