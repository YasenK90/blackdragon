package verify

import (
	"context"

	"github.com/blackdragon/blackdragon/review"
)

// Live wedge: score a just-recorded finding and (when a reviewer is wired) get an
// independent verdict, through the same Chain the tests pin. This is the seam the
// agent's ObserveFinding hook calls; a nil/empty chain -> wedge off (Accept, no
// model call).

// Observation is the wedge's plain-value input. server adapts
// agent.FindingObservation to it, so neither agent nor verify imports the other.
type Observation struct {
	ID          int64
	Severity    string
	Status      string
	Claim       string
	HasTraffic  bool // evidence is a server-verified bound traffic_ref
	HasReadback bool // a demonstrated effect, not just a trigger
	Capability  bool // the goal demanded a capability outcome
}

// toFinding builds the Finding the gates reason over from an Observation.
func (o Observation) toFinding() *Finding {
	return &Finding{
		ID: o.ID, Severity: o.Severity, Claim: o.Claim, Status: o.Status,
		Provenance: Provenance{HasBoundTraffic: o.HasTraffic, Recomputed: o.HasTraffic},
		Evidence: Evidence{
			RequestResponse: o.HasTraffic,
			Readback:        o.HasReadback,
			Independent:     o.HasTraffic,
			CapabilityGoal:  o.Capability,
		},
	}
}

// EvaluateObservation runs the chain over one observation and returns its verdict
// plus per-gate reasons. An empty chain (wedge off) returns Accept with nil reasons.
func (c Chain) EvaluateObservation(ctx context.Context, o Observation) (review.Verdict, []Reason) {
	if len(c.Gates) == 0 {
		return review.Accept, nil
	}
	return c.Evaluate(ctx, o.toFinding())
}
