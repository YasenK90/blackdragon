package server

import (
	"context"
	"log/slog"

	"github.com/blackdragon/blackdragon/agent"
	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/review"
	"github.com/blackdragon/blackdragon/verify"
)

// verifyChain is the ordered gate chain the live wedge runs on every finding:
// capability severity floor -> evidence-sufficiency score floor -> independent
// reviewer (appended only when a reviewer provider is available). A model failure
// inside the reviewer fails closed (Reject) per review.LLMReviewer.
func (s *Server) buildVerifyChain() verify.Chain {
	gates := []verify.Gate{verify.CapabilityFloor{}, verify.ScoreGate{}}
	if rv := s.reviewerReviewer(); rv != nil {
		gates = append(gates, verify.ReviewerGate{Reviewer: rv})
	}
	return verify.Chain{Gates: gates}
}

// reviewerReviewer builds the live reviewer: the model reviewer wrapped in
// LLMReviewer (score floor + rubric). It uses the `reviewer` agent's bound profile
// if set (so review can run on a DIFFERENT provider than the finder), else the
// active profile. Returns nil when no provider can be built — the chain then runs
// score-only rather than blocking on a model that isn't configured.
func (s *Server) reviewerReviewer() review.Reviewer {
	if s.m == nil || s.m.pg == nil {
		return nil
	}
	pid := s.effectiveProfileForAgent("reviewer", nil)
	var prof *db.LLMProfile
	if pid != nil {
		prof, _ = s.m.pg.ProfileByID(*pid)
	}
	if prof == nil {
		prof, _ = s.m.pg.ActiveProfile()
	}
	if prof == nil {
		return nil
	}
	prov, _, ok := s.providerForProfile(prof.ID)
	if !ok {
		return nil
	}
	return review.NewLLMReviewer(review.NewModelReviewer(prov))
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
