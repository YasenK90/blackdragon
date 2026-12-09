package verify

import (
	"context"

	"github.com/blackdragon/blackdragon/review"
)

// Finding is the minimal view a gate reasons over. It deliberately omits the
// executor's verdict; each gate re-derives its answer from the evidence here.
type Finding struct {
	ID         int64
	Severity   string
	Claim      string
	Status     string // triage status: confirmed | open | false_positive | duplicate | ignored | …
	Provenance Provenance
	Evidence   Evidence
}

// Provenance is the server-side "is the evidence real" result (OG's prove_goal
// path). A gate that owns this fills it before the chain runs.
type Provenance struct {
	HasBoundTraffic bool
	Recomputed      bool // verified server-side against current bindings
}

// Gate is one decision in the chain.
type Gate interface {
	Name() string
	Check(ctx context.Context, f *Finding) (review.Verdict, string)
}

// Reason is the recorded outcome of one gate.
type Reason struct {
	Gate    string
	Verdict review.Verdict
	Detail  string
}

// Chain is the ordered gate pipeline. It answers "may this finding ship?" once,
// so no two subsystems can disagree.
type Chain struct {
	Gates []Gate
}

// Evaluate runs the gates in order. A Reject short-circuits and is final. Among
// non-rejecting gates, the weakest verdict wins (a Downgrade from any gate
// downgrades the result). Every gate that ran leaves a Reason.
func (c Chain) Evaluate(ctx context.Context, f *Finding) (review.Verdict, []Reason) {
	final := review.Accept
	var reasons []Reason
	for _, g := range c.Gates {
		v, detail := g.Check(ctx, f)
		reasons = append(reasons, Reason{Gate: g.Name(), Verdict: v, Detail: detail})
		if v == review.Reject {
			return review.Reject, reasons
		}
		if v == review.Downgrade {
			final = review.Downgrade
		}
	}
	return final, reasons
}
