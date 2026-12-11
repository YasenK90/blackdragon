package server

import (
	"testing"

	"github.com/blackdragon/blackdragon/review"
	"github.com/blackdragon/blackdragon/verify"
)

// The live wedge must actually reject a capability finding proved only by a
// trigger (traffic but no readback): the ScoreGate kills thin evidence.
func TestLiveChainKillsThinCapabilityFinding(t *testing.T) {
	chain := (&Server{}).buildVerifyChain()
	v, reasons := chain.EvaluateObservation(nil, verify.Observation{
		ID: 1, Severity: "high", Status: "confirmed",
		Claim: "RCE confirmed", HasTraffic: true, HasReadback: false, Capability: true,
	})
	if v != review.Reject {
		t.Fatalf("thin capability finding verdict = %v, want Reject (score gate)", v)
	}
	if len(reasons) == 0 {
		t.Fatal("reasons must explain the reject")
	}
}

// A well-evidenced finding (traffic + readback + impact) passes the chain.
func TestLiveChainPassesStrongFinding(t *testing.T) {
	chain := (&Server{}).buildVerifyChain()
	v, _ := chain.EvaluateObservation(nil, verify.Observation{
		ID: 2, Severity: "high", Status: "confirmed",
		Claim: "IDOR returns PII", HasTraffic: true, HasReadback: true,
	})
	// ScoreGate: traffic+readback+independent = 20+20+15 = 55 -> Downgrade (not Reject).
	if v == review.Reject {
		t.Fatalf("strong finding must not be rejected, got %v", v)
	}
}

// Capability floor: a capability goal at low severity is killed before the score.
func TestLiveChainCapabilityFloorKills(t *testing.T) {
	chain := (&Server{}).buildVerifyChain()
	v, reasons := chain.EvaluateObservation(nil, verify.Observation{
		ID: 3, Severity: "low", Status: "confirmed", Claim: "root achieved",
		HasTraffic: true, HasReadback: true, Capability: true,
	})
	if v != review.Reject || len(reasons) == 0 || reasons[0].Gate != "severity-floor" {
		t.Fatalf("capability-at-low verdict=%v reasons=%+v, want severity-floor Reject", v, reasons)
	}
}
