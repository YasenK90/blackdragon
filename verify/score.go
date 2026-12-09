// Package verify is the verification wedge: the ordered gate chain that decides
// whether a finding may reach a deliverable. Nothing here trusts the executor's
// verdict; every gate re-derives its answer from evidence.
//
// score.go is a Go port of redstrike-ai/scripts/evidence_score.py (logic only):
// a 0-100 evidence-sufficiency score from independent components, used as a hard
// floor on the verdict. It only forbids — it never forces — acceptance; the
// independent reviewer stays the authority above the floor.
package verify

import (
	"fmt"
	"math"
	"strings"

	"github.com/blackdragon/blackdragon/review"
)

// Named weights (sum to 100), documented constants mirroring the Python module.
const (
	WRequestResponse     = 20
	WReadback            = 20
	WImpactArtifact      = 20
	WBrowserVerification = 15
	WReliability         = 15
	WChainDepth          = 10
)

// Named thresholds and decision bands.
const (
	ReliabilityMin = 0.8 // hit-rate below this => race/timing, prorated credit
	ChainDepthMin  = 2   // a chain this deep earns the chain bonus

	BandKill = 55 // score < BandKill        -> Reject
	BandPass = 75 // BandKill <= s < BandPass -> Downgrade
	// s >= BandPass -> Accept (as a floor)
)

// Component keys used in EvidenceScore.Components.
const (
	CompRequestResponse     = "request_response"
	CompReadback            = "readback"
	CompImpactArtifact      = "impact_artifact"
	CompBrowserVerification = "browser_verification"
	CompReliability         = "reliability"
	CompChainDepth          = "chain_depth"
)

// Evidence is the input to Score: independent component facts. The semantic
// components (readback, impact) are asserted by the reviewer; the rest are
// mechanical.
type Evidence struct {
	RequestResponse bool
	Readback        bool
	ImpactArtifact  bool
	BrowserVerif    bool
	// WhiteBox: a code_citation substitutes for the HTTP request/response artifact,
	// and is not a wire artifact, so it is never outcome-discounted.
	WhiteBox bool
	// Independent: the finding has at least one independent, reproducible artifact
	// (not just the producing skill's own log/tool_output).
	Independent     bool
	ReliabilityRuns int
	ReliabilityHits int
	ChainDepth      int
	// DynamicOutcome is the recorded execution outcome of the backing wire artifact:
	// "success" (default), "fail", or "unknown". A fail/unknown outcome on a wire
	// artifact zeroes the request_response and readback components.
	DynamicOutcome string
	// CapabilityGoal marks the finding as the proof of a capability goal, which the
	// severity floor gates on (unrelated to scoring, but carried on the same input).
	CapabilityGoal bool
}

// EvidenceScore is the computed result.
type EvidenceScore struct {
	Score       int
	Components  map[string]float64
	ProbableCap bool
	Flags       []string
}

func (e EvidenceScore) flagsContain(sub string) bool {
	for _, f := range e.Flags {
		if contains(f, sub) {
			return true
		}
	}
	return false
}

// Verdict maps the final score to the mechanical floor band.
func (e EvidenceScore) Verdict() review.Verdict { return Decision(e.Score) }

// Decision maps a 0-100 score to its band verdict (the floor).
func Decision(score int) review.Verdict {
	switch {
	case score < BandKill:
		return review.Reject
	case score < BandPass:
		return review.Downgrade
	default:
		return review.Accept
	}
}

// Score computes the evidence-sufficiency score. Pure — no I/O.
func Score(in Evidence) EvidenceScore {
	var flags []string
	comp := map[string]float64{}

	wireRR := in.RequestResponse && !in.WhiteBox
	outcome := lowerTrim(in.DynamicOutcome)
	if outcome == "" {
		outcome = "success"
	}
	outcomeBad := wireRR && (outcome == "fail" || outcome == "unknown")

	if outcomeBad {
		comp[CompRequestResponse] = 0
	} else if in.RequestResponse {
		comp[CompRequestResponse] = WRequestResponse
	} else {
		comp[CompRequestResponse] = 0
	}
	if in.RequestResponse && in.WhiteBox {
		flags = append(flags, "white-box: a code_citation substitutes for the HTTP request/response artifact")
	}
	if outcomeBad {
		flags = append(flags, "execution-outcome: the backing wire execution outcome is '"+outcome+"', not 'success' — request_response + readback NOT satisfied (a probe that did not succeed does not prove the effect)")
	}
	if outcomeBad {
		comp[CompReadback] = 0
	} else if in.Readback {
		comp[CompReadback] = WReadback
	} else {
		comp[CompReadback] = 0
	}
	if in.ImpactArtifact {
		comp[CompImpactArtifact] = WImpactArtifact
	} else {
		comp[CompImpactArtifact] = 0
	}
	if in.BrowserVerif {
		comp[CompBrowserVerification] = WBrowserVerification
	} else {
		comp[CompBrowserVerification] = 0
	}

	relPts, relFlag := reliabilityComponent(in.ReliabilityRuns, in.ReliabilityHits)
	comp[CompReliability] = relPts
	if relFlag != "" {
		flags = append(flags, relFlag)
	}

	if in.ChainDepth >= ChainDepthMin {
		comp[CompChainDepth] = WChainDepth
	} else {
		comp[CompChainDepth] = 0
	}

	var raw float64
	for _, v := range comp {
		raw += v
	}
	total := roundHalfUp(raw)
	if total < 0 {
		total = 0
	}
	if total > 100 {
		total = 100
	}

	// The probable-cap axis: capped iff there is no independent artifact. A
	// request_response or a browser verification IS an independent artifact type,
	// so either lifts the cap on its own.
	independent := in.Independent || in.RequestResponse || in.BrowserVerif
	probableCap := !independent
	if probableCap {
		flags = append(flags, "circular-evidence: only the skill's own log/tool_output -> confidence capped at 'probable' (an independent artifact is required to read 'confirmed')")
	}

	return EvidenceScore{Score: total, Components: comp, ProbableCap: probableCap, Flags: flags}
}

// reliabilityComponent returns (points, flag) for the reliability component.
// runs<=0 => deterministic, full credit. runs>0 => full credit at hit-rate
// >= ReliabilityMin, else prorated credit + a "race/timing -- needs chaining" flag.
func reliabilityComponent(runs, hits int) (float64, string) {
	if runs < 0 {
		runs = 0
	}
	if hits < 0 {
		hits = 0
	}
	if runs == 0 {
		return float64(WReliability), ""
	}
	hitRate := math.Min(float64(hits)/float64(runs), 1.0)
	if hitRate >= ReliabilityMin {
		return float64(WReliability), ""
	}
	flag := "race/timing -- needs chaining (hit-rate " + trimFloat(hitRate) + " < " + trimFloat(ReliabilityMin) + "; " + itoa(hits) + "/" + itoa(runs) + " runs hit)"
	return round2(WReliability * hitRate), flag
}

// roundHalfUp rounds half up to an int (avoids banker's rounding at a band edge,
// so a raw 74.5 reads 75).
func roundHalfUp(x float64) int { return int(math.Floor(x + 0.5)) }

// round2 rounds to two decimals (matches Python round(x, 2) used for prorated credit).
func round2(x float64) float64 { return math.Round(x*100) / 100 }

// lowerTrim is strings.ToLower ∘ strings.TrimSpace.
func lowerTrim(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// contains is strings.Contains.
func contains(s, sub string) bool { return strings.Contains(s, sub) }

// trimFloat formats a float the way the Python flag text does (%g-like): no trailing zeros.
func trimFloat(x float64) string { return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", x), "0"), ".") }

// itoa is strconv.Itoa.
func itoa(n int) string { return fmt.Sprintf("%d", n) }
