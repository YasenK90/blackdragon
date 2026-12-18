package evaluation

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// ReviewInput binds observations to the report bytes and independent judge.
// Report is the frozen content under review. Calibration uses a separate set.
type ReviewInput struct {
	CompanyID         int64
	Report            []byte
	Subject, Reviewer string
	Rubric            Rubric
	Cases             FixtureSet
}

// Review evaluates a frozen report under explicit subject and reviewer
// identities and returns an EvaluationRecord for persistence together with the
// hard-gate report.
//
// Execution order is fail-closed:
//  1. Validate identities and refuse self-review.
//  2. Run deterministic hard-gate and verdict-schema checks before any model call.
//  3. Calibrate the judge against known-good and known-bad fixtures before
//     scoring the candidate report.
//  4. Score the candidate report; promotion remains blocked in Phase 5 because
//     owner approval is pending.
func Review(in ReviewInput, judge *Evaluator, calibration FixtureSet) (db.EvaluationRecord, GateReport, error) {
	subject, reviewer := strings.TrimSpace(in.Subject), strings.TrimSpace(in.Reviewer)
	if subject == "" || reviewer == "" || in.CompanyID <= 0 || len(in.Report) == 0 {
		return db.EvaluationRecord{}, GateReport{}, fmt.Errorf("company, report and reviewer identities required")
	}
	if subject == reviewer {
		return db.EvaluationRecord{}, GateReport{}, db.ErrEvaluationSelfReview
	}

	rec := db.EvaluationRecord{
		CompanyID:        in.CompanyID,
		ContentDigest:    fmt.Sprintf("%x", sha256.Sum256(in.Report)),
		RubricRevision:   in.Rubric.Revision + "@sha256:" + in.Rubric.Digest(),
		SubjectIdentity:  subject,
		ReviewerIdentity: reviewer,
		Calibration:      db.EvaluationCalibrationUnknown,
		Status:           db.EvaluationStatusUnavailable,
	}

	gates, err := EvaluateGates(in.Cases, in.Rubric)
	if err != nil {
		return rec, GateReport{}, err
	}
	hasUnknown := false
	for _, g := range gates.Gates {
		if g.ID == "owner_approval" {
			continue
		}
		if g.State == GateFail {
			rec.Status = db.EvaluationStatusBlocked
			return rec, gates, nil
		}
		if g.State == GateUnknown {
			hasUnknown = true
		}
	}
	if hasUnknown {
		rec.Status = db.EvaluationStatusUnavailable
		return rec, gates, nil
	}

	if judge == nil || judge.Judge == nil {
		rec.Status = db.EvaluationStatusUnavailable
		return rec, gates, nil
	}

	result, err := Calibrate(judge, calibration)
	if err != nil {
		rec.Status = db.EvaluationStatusUnavailable
		return rec, gates, err
	}
	rec.Calibration = result.State
	if result.State != db.EvaluationCalibrationPassed {
		if result.State == db.EvaluationCalibrationFailed {
			rec.Status = db.EvaluationStatusBlocked
		} else {
			rec.Status = db.EvaluationStatusUnavailable
		}
		return rec, gates, nil
	}

	passed, err := judge.Judge(in.Report)
	if err != nil {
		rec.Status = db.EvaluationStatusUnavailable
		return rec, gates, err
	}
	// Scoring and approval are independent. The pending owner gate still blocks promotion.
	rec.Status = db.EvaluationStatusFailed
	if passed {
		rec.Status = db.EvaluationStatusScored
	}
	return rec, gates, nil
}
