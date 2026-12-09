package verify

import (
	"testing"

	"github.com/blackdragon/blackdragon/review"
)

// Status qualification (Dark-Moon): three levels, and UNCONFIRMED caps severity at
// low. This is the vocabulary deliverables use, so an unproven lead is never shown
// at high severity.

func TestQualifyExploited(t *testing.T) {
	f := &Finding{Severity: "critical", Evidence: Evidence{ImpactArtifact: true, Readback: true}}
	if got := Qualify(f); got != Exploited {
		t.Fatalf("impact+readback => Exploited, got %v", got)
	}
}

func TestQualifyConfirmed(t *testing.T) {
	// demonstrated effect (readback) but not necessarily end-to-end impact
	f := &Finding{Severity: "high", Evidence: Evidence{RequestResponse: true, Readback: true}}
	if got := Qualify(f); got != Confirmed {
		t.Fatalf("request/response + readback => Confirmed, got %v", got)
	}
}

func TestQualifyUnconfirmedCapsSeverity(t *testing.T) {
	// only a differential/trigger, no readback: a lead, capped at low.
	f := &Finding{Severity: "critical", Evidence: Evidence{RequestResponse: true}}
	if got := Qualify(f); got != Unconfirmed {
		t.Fatalf("no readback => Unconfirmed, got %v", got)
	}
	if f.Severity != "low" {
		t.Fatalf("Unconfirmed must cap severity at low, got %q", f.Severity)
	}
}

func TestQualifyCapabilityGoalAtLowIsUnconfirmed(t *testing.T) {
	f := &Finding{Severity: "low", Evidence: Evidence{RequestResponse: true, Readback: true, ImpactArtifact: true, CapabilityGoal: true}}
	// capability goal proven only at low severity cannot read confirmed/exploited.
	if got := Qualify(f); got != Unconfirmed {
		t.Fatalf("capability goal at low severity => Unconfirmed, got %v", got)
	}
}

// The score floor lives in review (to avoid an import cycle) and in verify (as
// BandKill). They must agree, or a finding could pass one floor and fail the other.
func TestScoreFloorMatchesReviewFloor(t *testing.T) {
	if review.ScoreFloor != BandKill {
		t.Fatalf("review.ScoreFloor=%d != verify.BandKill=%d — the two floors drifted", review.ScoreFloor, BandKill)
	}
}
