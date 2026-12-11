package server

import (
	"context"
	"log/slog"

	"github.com/blackdragon/blackdragon/agent"
	"github.com/blackdragon/blackdragon/review"
	"github.com/blackdragon/blackdragon/verify"
)

// verifyChain is the ordered gate chain the live wedge runs on every finding:
// capability severity floor -> evidence-sufficiency score floor. The independent
// reviewer is appended by wireVerificationWedge only when a reviewer profile is
// bound, so the wedge never blocks on a model call that has no provider.
func (s *Server) buildVerifyChain() verify.Chain {
	return verify.Chain{Gates: []verify.Gate{verify.CapabilityFloor{}, verify.ScoreGate{}}}
}

// wireVerificationWedge attaches the live chain to agent.ObserveFinding: each
// recorded finding is scored, and a Kill/Downgrade is logged so the runtime
// verdict is visible. A nil/empty chain leaves the recording path unchanged.
func (s *Server) wireVerificationWedge() {
	chain := s.buildVerifyChain()
	agent.ObserveFinding = func(o agent.FindingObservation) {
		obs := verify.Observation{
			ID: o.ID, Severity: o.Severity, Status: o.Status, Claim: o.Claim,
			HasTraffic: o.HasTraffic, HasReadback: o.HasReadback, Capability: o.Capability,
		}
		v, reasons := chain.EvaluateObservation(context.Background(), obs)
		if v != review.Accept {
			names := make([]string, 0, len(reasons))
			for _, r := range reasons {
				names = append(names, r.Gate)
			}
			slog.Warn("[verify] finding did not pass the wedge",
				"finding", o.ID, "severity", o.Severity, "verdict", v.String(), "gates", names)
		}
	}
}
