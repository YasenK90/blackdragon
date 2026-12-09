package verify

import (
	"testing"

	"github.com/blackdragon/blackdragon/review"
)

// Port of redstrike-ai/scripts/evidence_score.py (logic only). Each test case is
// one of the Python module's own selftest assertions, so the Go port is pinned to
// the original's behaviour rather than re-derived.

func TestScoreWeightsSumTo100(t *testing.T) {
	if got := WRequestResponse + WReadback + WImpactArtifact + WBrowserVerification + WReliability + WChainDepth; got != 100 {
		t.Fatalf("weights sum to %d, want 100", got)
	}
}

func TestScoreThinReflectionKills(t *testing.T) {
	s := Score(Evidence{RequestResponse: true, Independent: true})
	if s.Score != 35 {
		t.Fatalf("score = %d, want 35 (20 rr + 15 deterministic reliability)", s.Score)
	}
	if s.Verdict() != review.Reject {
		t.Fatalf("verdict = %v, want Reject", s.Verdict())
	}
}

func TestScoreReadbackDowngrades(t *testing.T) {
	s := Score(Evidence{RequestResponse: true, Readback: true, Independent: true})
	if s.Score != 55 {
		t.Fatalf("score = %d, want 55", s.Score)
	}
	if s.Verdict() != review.Downgrade {
		t.Fatalf("verdict = %v, want Downgrade", s.Verdict())
	}
}

func TestScoreImpactPasses(t *testing.T) {
	s := Score(Evidence{RequestResponse: true, Readback: true, ImpactArtifact: true, Independent: true})
	if s.Score != 75 {
		t.Fatalf("score = %d, want 75", s.Score)
	}
	if s.Verdict() != review.Accept {
		t.Fatalf("verdict = %v, want Accept", s.Verdict())
	}
}

func TestScoreStrongRaceFullCreditNoFlag(t *testing.T) {
	s := Score(Evidence{RequestResponse: true, Readback: true, ImpactArtifact: true, Independent: true, ReliabilityRuns: 20, ReliabilityHits: 18})
	if s.Components[CompReliability] != float64(WReliability) || s.Score != 75 || s.Verdict() != review.Accept {
		t.Fatalf("strong race: reliability=%v score=%d verdict=%v", s.Components[CompReliability], s.Score, s.Verdict())
	}
	if s.flagsContain("race/timing") {
		t.Fatalf("a >=0.8 hit rate must not be flagged: %v", s.Flags)
	}
}

func TestScoreFlakyRaceProratedAndFlagged(t *testing.T) {
	s := Score(Evidence{RequestResponse: true, Readback: true, ImpactArtifact: true, Independent: true, ReliabilityRuns: 10, ReliabilityHits: 5})
	if s.Components[CompReliability] != round2(WReliability*0.5) {
		t.Fatalf("flaky reliability = %v, want %v", s.Components[CompReliability], round2(WReliability*0.5))
	}
	if !s.flagsContain("race/timing -- needs chaining") {
		t.Fatalf("flaky race must be flagged: %v", s.Flags)
	}
	// 20+20+20+7.5 = 67.5 -> 68 -> Downgrade
	if s.Score != 68 || s.Verdict() != review.Downgrade {
		t.Fatalf("flaky race score = %d verdict = %v, want 68/Downgrade", s.Score, s.Verdict())
	}
}

func TestScoreChainDepthBonus(t *testing.T) {
	base := Score(Evidence{RequestResponse: true, Readback: true, Independent: true})
	deep := Score(Evidence{RequestResponse: true, Readback: true, Independent: true, ChainDepth: 2})
	if deep.Components[CompChainDepth] != float64(WChainDepth) || deep.Score != base.Score+WChainDepth {
		t.Fatalf("chain depth 2: comp=%v score=%d, want %v and %d", deep.Components[CompChainDepth], deep.Score, WChainDepth, base.Score+WChainDepth)
	}
	if Score(Evidence{ChainDepth: 1}).Components[CompChainDepth] != 0 {
		t.Fatal("chain depth 1 must not earn the bonus")
	}
}

func TestScoreProbableCapOnCircularEvidence(t *testing.T) {
	s := Score(Evidence{Readback: true, ImpactArtifact: true, Independent: false})
	if !s.ProbableCap {
		t.Fatal("circular-only evidence must set ProbableCap")
	}
	if !s.flagsContain("circular-evidence") {
		t.Fatalf("circular evidence must be flagged: %v", s.Flags)
	}
	// A request_response IS an independent artifact, so it lifts the cap.
	if Score(Evidence{RequestResponse: true}).ProbableCap {
		t.Fatal("request_response must lift ProbableCap")
	}
}

func TestScoreFailsClosedOnBadWireOutcome(t *testing.T) {
	// A wire artifact whose execution outcome is fail/unknown does not satisfy
	// request_response or readback (the request was attempted, not shown to succeed).
	s := Score(Evidence{RequestResponse: true, Readback: true, ImpactArtifact: true, Independent: true, DynamicOutcome: "fail"})
	if s.Components[CompRequestResponse] != 0 || s.Components[CompReadback] != 0 {
		t.Fatalf("bad outcome must zero rr+readback: %v", s.Components)
	}
	if s.Verdict() != review.Reject {
		t.Fatalf("bad wire outcome should reject (only impact+reliability left), got %v score %d", s.Verdict(), s.Score)
	}
}

func TestDecisionBands(t *testing.T) {
	cases := []struct {
		score int
		want  review.Verdict
	}{
		{0, review.Reject}, {54, review.Reject},
		{55, review.Downgrade}, {74, review.Downgrade},
		{75, review.Accept}, {100, review.Accept},
	}
	for _, c := range cases {
		if got := Decision(c.score); got != c.want {
			t.Errorf("Decision(%d) = %v, want %v", c.score, got, c.want)
		}
	}
}
