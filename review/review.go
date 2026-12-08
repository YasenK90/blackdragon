// Package review is the independent-review seam of the verification gate chain.
//
// A finding is judged twice: once by the executor that produced it, and once
// again here, in a fresh context, against the evidence that supports it. The
// reviewer's verdict is advisory relative to the numeric evidence score (which
// is a hard floor it cannot raise above); it is authoritative above that floor.
//
// Phase 0 lands the interface and a NoOp implementation so the rest of the
// codebase (and the Phase-1 verify.Chain) can be written against it. Phase 1
// fills in LLMReviewer (fresh-context model pass) and the status rubric.
package review

import (
	"context"
	"errors"
	"fmt"
)

// Verdict is the reviewer's judgement of a finding.
type Verdict int

const (
	// Reject kills the finding: it must not reach a deliverable.
	Reject Verdict = iota
	// Downgrade keeps the finding but lowers its severity: real but under-proven.
	Downgrade
	// Accept allows the finding at its stated severity. Only a reviewer may
	// Accept; the numeric score can never force it.
	Accept
)

func (v Verdict) String() string {
	switch v {
	case Reject:
		return "reject"
	case Downgrade:
		return "downgrade"
	case Accept:
		return "accept"
	default:
		return "unknown"
	}
}

// EvidenceRef names one piece of evidence attached to a finding. The reviewer
// uses its Kind and Content to judge whether the claim is supported; it never
// trusts the executor's summary.
type EvidenceRef struct {
	Kind    string // "traffic", "tool_output", "operator_input", "screenshot", "reproduction"
	Content string // the evidence body the reviewer reasons over
}

// ReviewInput is everything a reviewer is allowed to see. It deliberately does
// not carry the executor's verdict, so the reviewer forms its own judgement.
type ReviewInput struct {
	FindingID int64
	Severity  string // claimed severity (critical|high|medium|low)
	Claim     string // the finding's one-line claim
	Evidence  []EvidenceRef
	// Score is the evidence-sufficiency score computed upstream (verify.Score).
	// It is a floor: a low score forbids acceptance regardless of the reviewer.
	Score int
}

// ScoreFloor mirrors verify.BandKill without importing verify (which imports
// this package), so the two cannot form an import cycle.
const ScoreFloor = 55

// Reviewer re-judges a finding in a fresh context.
type Reviewer interface {
	// Review returns a verdict and a human-readable reason. An error means the
	// review could not be performed; callers fail closed (treat as not accepted).
	Review(ctx context.Context, in ReviewInput) (Verdict, string, error)
}

// ErrNoReviewer is returned when Review is called without a reviewer.
var ErrNoReviewer = errors.New("review: no reviewer configured")

// Review runs r over in, guarding the nil case so an unconfigured reviewer can
// never be mistaken for an accepting one.
func Review(ctx context.Context, r Reviewer, in ReviewInput) (Verdict, string, error) {
	if r == nil {
		return Reject, ErrNoReviewer.Error(), ErrNoReviewer
	}
	return r.Review(ctx, in)
}

// NoOp is the Phase-0 placeholder. It never accepts: an unimplemented reviewer
// must not let a finding through. It returns Downgrade so a finding survives for
// human attention but is flagged as not independently reviewed.
type NoOp struct{}

func (NoOp) Review(_ context.Context, in ReviewInput) (Verdict, string, error) {
	return Downgrade, fmt.Sprintf("finding %d: no independent reviewer implemented yet (downgraded, not accepted)", in.FindingID), nil
}
