package evaluation

// Paired comparison of a baseline report evaluation and a candidate run.
//
// A comparison is only meaningful when both runs were produced under the same
// fixture, subject configuration, resource budget, seed (where the renderer
// supports one), judge, rubric revision and renderer configuration. Compare
// refuses runs that disagree on the evaluation identity — distinct ids, same
// company, same content digest and same rubric revision — and it records any
// control that was unavailable instead of assuming it held. A control that is
// present on both sides but differs is a rejection, not a silently ignored
// difference.
//
// Quality metrics are reported per criterion as a paired delta with its
// denominator, never as a single bare number. Operational metrics (latency,
// tokens, cost, rendering errors, fallbacks, persistence failures, snapshot
// integrity) are kept apart from quality so a cheaper or faster run is not
// mistaken for a better report. First-run failures survive a successful retry:
// a case that failed once and passed later still counts as a first-run failure.
//
// Persistence goes through EvaluationStore, implemented by *db.DB, whose
// SaveComparison re-verifies the stored pair (distinct ids, same company, same
// content digest, same rubric revision) inside the write transaction. Nothing
// here can promote or activate anything.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// CriterionDelta is one criterion's paired outcome across the baseline and the
// candidate. Baseline and Candidate are cases passed; Total is the shared
// denominator. First-run failures are carried beside the passes so a retry that
// eventually succeeded is not reported as a clean first attempt.
type CriterionDelta struct {
	CriterionID               string
	Baseline                  int
	Candidate                 int
	Total                     int
	BaselineFirstRunFailures  int
	CandidateFirstRunFailures int
}

// OperationalMetrics are run costs and defects, deliberately separate from the
// quality deltas. A nil measurement means it was unavailable, which is
// different from zero.
type OperationalMetrics struct {
	LatencyMS           *int64
	Tokens              *int64
	CostMicros          *int64
	RenderingErrors     int
	FallbackCount       int
	PersistenceFailures int
	SnapshotIntegrity   string
}

// Controls are the conditions both runs must share for their quality to be
// compared. An empty string or a nil Seed means that control was unavailable
// for the run; Compare records it rather than assuming it matched.
type Controls struct {
	FixtureID      string `json:"fixture_id,omitempty"`
	SubjectConfig  string `json:"subject_config,omitempty"`
	ResourceBudget string `json:"resource_budget,omitempty"`
	Seed           *int64 `json:"seed,omitempty"`
	Judge          string `json:"judge,omitempty"`
	Renderer       string `json:"renderer,omitempty"`
}

// Evaluation is one completed run: which stored evaluation it is, what content
// and rubric revision produced it, the controls it ran under, its per-criterion
// results and its operational metrics. Company, digest and rubric are the run's
// identity; two evaluations with different values are not comparable.
type Evaluation struct {
	ID             int64
	CompanyID      int64
	ContentDigest  string
	RubricRevision string
	// EvaluationInputID is the common controlled input identity for an explicit
	// baseline/candidate pair. OutputDigest identifies this side's output, so
	// two different outputs for the same input remain comparable and distinct.
	// Legacy evaluations leave both empty and keep the original same-digest rule.
	EvaluationInputID string
	OutputDigest      string
	Controls          Controls
	Criteria          []db.CriterionResultRow
	Operational       OperationalMetrics
}

// Comparison is a validated paired comparison. Operational carries the
// candidate run's metrics; the baseline's remain on the baseline Evaluation.
// UnavailableControls is ordered by control (fixture, subject configuration,
// resource budget, seed, judge, renderer) so repeated runs serialize identically.
type Comparison struct {
	ContentDigest         string
	RubricRevision        string
	BaselineEvaluationID  int64
	CandidateEvaluationID int64
	EvaluationInputID     string
	BaselineOutputDigest  string
	CandidateOutputDigest string
	Criteria              []CriterionDelta
	Operational           OperationalMetrics
	UnavailableControls   []string
}

// Comparison errors are named so a caller can classify a refusal without
// parsing prose. Compare never returns a partially built Comparison on error.
var (
	ErrComparisonSameEvaluation    = errors.New("reporting evaluation: comparison requires two distinct evaluations")
	ErrComparisonCompanyMismatch   = errors.New("reporting evaluation: comparison evaluations belong to different companies")
	ErrComparisonDigestMismatch    = errors.New("reporting evaluation: comparison content digests differ")
	ErrComparisonRubricMismatch    = errors.New("reporting evaluation: comparison rubric revisions differ")
	ErrComparisonInputMismatch     = errors.New("reporting evaluation: comparison evaluation input ids differ")
	ErrComparisonPairingIncomplete = errors.New("reporting evaluation: explicit pairing requires input and both output digests")
	ErrComparisonControlMismatch   = errors.New("reporting evaluation: comparison control differs")
	ErrComparisonCriteriaMismatch  = errors.New("reporting evaluation: comparison criteria are not paired")
	ErrComparisonInvalidCounts     = errors.New("reporting evaluation: comparison counts are invalid")
	ErrComparisonNoCriteria        = errors.New("reporting evaluation: comparison has no criteria")
	ErrComparisonIncomplete        = errors.New("reporting evaluation: comparison is missing its content or rubric identity")
	ErrComparisonNoStore           = errors.New("reporting evaluation: comparison store is required")
)

// EvaluationStore persists a comparison's per-criterion rows. *db.DB satisfies
// it; the database re-checks that the pair shares a company, digest and rubric
// revision and that the ids are distinct.
type EvaluationStore interface {
	SaveComparison(ctx context.Context, baselineID, candidateID int64, rows []db.EvaluationComparisonRow) error
}

// Compare validates that baseline and candidate are the same evaluation of the
// same content under the same rubric and controls, then reports paired
// per-criterion deltas and the candidate's operational metrics. It rejects a
// digest or rubric revision mismatch outright: results produced from different
// content or a different rubric are not diffable.
func Compare(baseline, candidate Evaluation) (Comparison, error) {
	if baseline.ID <= 0 || candidate.ID <= 0 {
		return Comparison{}, fmt.Errorf("%w: evaluation ids must be positive", ErrComparisonSameEvaluation)
	}
	if baseline.ID == candidate.ID {
		return Comparison{}, fmt.Errorf("%w: id %d", ErrComparisonSameEvaluation, baseline.ID)
	}
	if baseline.CompanyID <= 0 || candidate.CompanyID <= 0 || baseline.CompanyID != candidate.CompanyID {
		return Comparison{}, fmt.Errorf("%w: %d and %d", ErrComparisonCompanyMismatch, baseline.CompanyID, candidate.CompanyID)
	}
	paired := baseline.EvaluationInputID != "" || candidate.EvaluationInputID != "" ||
		baseline.OutputDigest != "" || candidate.OutputDigest != ""
	var inputID, baselineOutput, candidateOutput string
	if paired {
		// Explicit pairing: the two runs share one controlled input id but may
		// have different output digests; both output digests must be present and
		// distinct enough to identify their side. Legacy callers that leave all
		// pairing fields empty keep the original same-content-digest rule below.
		if strings.TrimSpace(baseline.EvaluationInputID) == "" || strings.TrimSpace(candidate.EvaluationInputID) == "" ||
			strings.TrimSpace(baseline.OutputDigest) == "" || strings.TrimSpace(candidate.OutputDigest) == "" {
			return Comparison{}, fmt.Errorf("%w", ErrComparisonPairingIncomplete)
		}
		if baseline.EvaluationInputID != candidate.EvaluationInputID {
			return Comparison{}, fmt.Errorf("%w: %s and %s",
				ErrComparisonInputMismatch, baseline.EvaluationInputID, candidate.EvaluationInputID)
		}
		if !validComparisonDigest(baseline.OutputDigest) || !validComparisonDigest(candidate.OutputDigest) {
			return Comparison{}, fmt.Errorf("%w: output digests must be 64 lowercase hex characters", ErrComparisonPairingIncomplete)
		}
		inputID, baselineOutput, candidateOutput = baseline.EvaluationInputID, baseline.OutputDigest, candidate.OutputDigest
	} else {
		if strings.TrimSpace(baseline.ContentDigest) == "" || strings.TrimSpace(candidate.ContentDigest) == "" {
			return Comparison{}, fmt.Errorf("%w: content digest is required", ErrComparisonDigestMismatch)
		}
		if baseline.ContentDigest != candidate.ContentDigest {
			return Comparison{}, fmt.Errorf("%w: %s and %s", ErrComparisonDigestMismatch, baseline.ContentDigest, candidate.ContentDigest)
		}
	}
	if strings.TrimSpace(baseline.RubricRevision) == "" || strings.TrimSpace(candidate.RubricRevision) == "" {
		return Comparison{}, fmt.Errorf("%w: rubric revision is required", ErrComparisonRubricMismatch)
	}
	if baseline.RubricRevision != candidate.RubricRevision {
		return Comparison{}, fmt.Errorf("%w: %s and %s", ErrComparisonRubricMismatch, baseline.RubricRevision, candidate.RubricRevision)
	}

	unavailable, err := compareControls(baseline.Controls, candidate.Controls)
	if err != nil {
		return Comparison{}, err
	}
	criteria, err := pairedCriteria(baseline.Criteria, candidate.Criteria)
	if err != nil {
		return Comparison{}, err
	}

	return Comparison{
		ContentDigest:         baseline.ContentDigest,
		RubricRevision:        baseline.RubricRevision,
		BaselineEvaluationID:  baseline.ID,
		CandidateEvaluationID: candidate.ID,
		EvaluationInputID:     inputID,
		BaselineOutputDigest:  baselineOutput,
		CandidateOutputDigest: candidateOutput,
		Criteria:              criteria,
		Operational:           candidate.Operational,
		UnavailableControls:   unavailable,
	}, nil
}

func validComparisonDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// controlValue is one control reduced to comparable strings. available is false
// when either side could not report the control.
type controlValue struct {
	name                string
	baseline, candidate string
	available           bool
}

// controlValues returns the controls in a fixed order so UnavailableControls is
// deterministic and independent of map iteration.
func controlValues(b, c Controls) []controlValue {
	text := func(name, bv, cv string) controlValue {
		bv, cv = strings.TrimSpace(bv), strings.TrimSpace(cv)
		return controlValue{name: name, baseline: bv, candidate: cv, available: bv != "" && cv != ""}
	}
	seed := controlValue{name: "seed"}
	if b.Seed != nil && c.Seed != nil {
		seed.baseline = strconv.FormatInt(*b.Seed, 10)
		seed.candidate = strconv.FormatInt(*c.Seed, 10)
		seed.available = true
	}
	return []controlValue{
		text("fixture", b.FixtureID, c.FixtureID),
		text("subject_config", b.SubjectConfig, c.SubjectConfig),
		text("resource_budget", b.ResourceBudget, c.ResourceBudget),
		seed,
		text("judge", b.Judge, c.Judge),
		text("renderer", b.Renderer, c.Renderer),
	}
}

// compareControls records every unavailable control and rejects the comparison
// when a control that both runs reported differs. An unavailable control is not
// treated as a match; it is surfaced to the caller.
func compareControls(baseline, candidate Controls) ([]string, error) {
	var unavailable []string
	for _, control := range controlValues(baseline, candidate) {
		if !control.available {
			unavailable = append(unavailable, control.name)
			continue
		}
		if control.baseline != control.candidate {
			return nil, fmt.Errorf("%w: %s %q and %q",
				ErrComparisonControlMismatch, control.name, control.baseline, control.candidate)
		}
	}
	return unavailable, nil
}

// pairedCriteria pairs each baseline criterion with its candidate counterpart.
// The criterion sets must match exactly — a criterion only one run returned is
// not a paired change — and each criterion's denominator must agree, because the
// same fixture was scored. Output follows baseline criterion order.
func pairedCriteria(baseline, candidate []db.CriterionResultRow) ([]CriterionDelta, error) {
	if len(baseline) == 0 || len(candidate) == 0 {
		return nil, ErrComparisonNoCriteria
	}
	if len(baseline) != len(candidate) {
		return nil, fmt.Errorf("%w: %d baseline and %d candidate criteria",
			ErrComparisonCriteriaMismatch, len(baseline), len(candidate))
	}

	byID := make(map[string]db.CriterionResultRow, len(candidate))
	for _, row := range candidate {
		if strings.TrimSpace(row.CriterionID) == "" {
			return nil, fmt.Errorf("%w: empty candidate criterion id", ErrComparisonCriteriaMismatch)
		}
		if _, dup := byID[row.CriterionID]; dup {
			return nil, fmt.Errorf("%w: duplicate candidate criterion %q", ErrComparisonCriteriaMismatch, row.CriterionID)
		}
		byID[row.CriterionID] = row
	}

	seen := make(map[string]bool, len(baseline))
	out := make([]CriterionDelta, 0, len(baseline))
	for _, base := range baseline {
		id := base.CriterionID
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("%w: empty baseline criterion id", ErrComparisonCriteriaMismatch)
		}
		if seen[id] {
			return nil, fmt.Errorf("%w: duplicate baseline criterion %q", ErrComparisonCriteriaMismatch, id)
		}
		seen[id] = true

		cand, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: criterion %q is missing from the candidate", ErrComparisonCriteriaMismatch, id)
		}
		if err := validateCriterionCounts(id, base); err != nil {
			return nil, err
		}
		if err := validateCriterionCounts(id, cand); err != nil {
			return nil, err
		}
		if base.CasesTotal != cand.CasesTotal {
			return nil, fmt.Errorf("%w: criterion %q has denominators %d and %d",
				ErrComparisonCriteriaMismatch, id, base.CasesTotal, cand.CasesTotal)
		}
		out = append(out, CriterionDelta{
			CriterionID:               id,
			Baseline:                  base.CasesPassed,
			Candidate:                 cand.CasesPassed,
			Total:                     base.CasesTotal,
			BaselineFirstRunFailures:  base.FirstRunFailures,
			CandidateFirstRunFailures: cand.FirstRunFailures,
		})
	}
	return out, nil
}

// validateCriterionCounts refuses impossible measurements: a negative count, a
// pass total larger than the denominator, or more first-run failures than cases.
func validateCriterionCounts(id string, row db.CriterionResultRow) error {
	if row.CasesTotal <= 0 ||
		row.CasesPassed < 0 || row.CasesPassed > row.CasesTotal ||
		row.CasesFailed < 0 || row.CasesFailed > row.CasesTotal ||
		row.FirstRunFailures < 0 || row.FirstRunFailures > row.CasesTotal {
		return fmt.Errorf("%w: criterion %q total=%d passed=%d failed=%d first_run_failures=%d",
			ErrComparisonInvalidCounts, id, row.CasesTotal, row.CasesPassed,
			row.CasesFailed, row.FirstRunFailures)
	}
	return nil
}

// Persist writes the comparison's per-criterion rows through store, which
// re-verifies the stored pair. Persist re-validates the in-memory comparison
// first, so a hand-built Comparison cannot reach the store with impossible
// counts or identical ids. First-run failures stay paired in the Comparison
// (their durable home is each evaluation's result rows, not this table). It does
// not read or change either evaluation's status: persisting a comparison cannot
// promote anything.
func (c Comparison) Persist(ctx context.Context, store EvaluationStore) error {
	if store == nil {
		return ErrComparisonNoStore
	}
	if c.BaselineEvaluationID <= 0 || c.CandidateEvaluationID <= 0 {
		return fmt.Errorf("%w: evaluation ids must be positive", ErrComparisonSameEvaluation)
	}
	if c.BaselineEvaluationID == c.CandidateEvaluationID {
		return fmt.Errorf("%w: id %d", ErrComparisonSameEvaluation, c.BaselineEvaluationID)
	}
	if strings.TrimSpace(c.ContentDigest) == "" || strings.TrimSpace(c.RubricRevision) == "" {
		return ErrComparisonIncomplete
	}
	if c.EvaluationInputID != "" || c.BaselineOutputDigest != "" || c.CandidateOutputDigest != "" {
		if strings.TrimSpace(c.EvaluationInputID) == "" ||
			!validComparisonDigest(c.BaselineOutputDigest) || !validComparisonDigest(c.CandidateOutputDigest) {
			return ErrComparisonPairingIncomplete
		}
	}
	if len(c.Criteria) == 0 {
		return ErrComparisonNoCriteria
	}
	if c.Operational.RenderingErrors < 0 || c.Operational.FallbackCount < 0 || c.Operational.PersistenceFailures < 0 {
		return fmt.Errorf("%w: negative operational counter", ErrComparisonInvalidCounts)
	}

	seen := make(map[string]bool, len(c.Criteria))
	rows := make([]db.EvaluationComparisonRow, 0, len(c.Criteria))
	for _, delta := range c.Criteria {
		id := delta.CriterionID
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("%w: empty criterion id", ErrComparisonInvalidCounts)
		}
		if seen[id] {
			return fmt.Errorf("%w: duplicate criterion %q", ErrComparisonCriteriaMismatch, id)
		}
		seen[id] = true
		if delta.Total <= 0 ||
			delta.Baseline < 0 || delta.Baseline > delta.Total ||
			delta.Candidate < 0 || delta.Candidate > delta.Total ||
			delta.BaselineFirstRunFailures < 0 || delta.BaselineFirstRunFailures > delta.Total ||
			delta.CandidateFirstRunFailures < 0 || delta.CandidateFirstRunFailures > delta.Total {
			return fmt.Errorf("%w: criterion %q baseline=%d candidate=%d total=%d first_run_failures=%d/%d",
				ErrComparisonInvalidCounts, id, delta.Baseline, delta.Candidate, delta.Total,
				delta.BaselineFirstRunFailures, delta.CandidateFirstRunFailures)
		}
		rows = append(rows, db.EvaluationComparisonRow{
			CriterionID:           id,
			BaselinePassed:        delta.Baseline,
			CandidatePassed:       delta.Candidate,
			CasesTotal:            delta.Total,
			RenderingErrors:       c.Operational.RenderingErrors,
			FallbackCount:         c.Operational.FallbackCount,
			PersistenceFailures:   c.Operational.PersistenceFailures,
			EvaluationInputID:     c.EvaluationInputID,
			BaselineOutputDigest:  c.BaselineOutputDigest,
			CandidateOutputDigest: c.CandidateOutputDigest,
		})
	}

	if err := store.SaveComparison(ctx, c.BaselineEvaluationID, c.CandidateEvaluationID, rows); err != nil {
		return fmt.Errorf("reporting evaluation: persist comparison: %w", err)
	}
	return nil
}
