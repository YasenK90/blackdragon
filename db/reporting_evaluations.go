package db

// Report evaluations (migration 0042): durable evaluation records, per-criterion
// results and paired comparisons. Phase 5 records what an independent evaluator
// observed about a report. It stores nothing that can activate, approve or
// promote guidance — there is no pointer, flag or status that means "in
// production" — and the report renderer reads none of these tables.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Calibration states for the evaluator itself. "unknown" is not a pass: a judge
// that has not been calibrated against known-good and known-bad fixtures cannot
// support a promotion decision.
const (
	EvaluationCalibrationUnknown = "unknown"
	EvaluationCalibrationPassed  = "passed"
	EvaluationCalibrationFailed  = "failed"
)

// Evaluation outcomes. Deliberately no "active": an evaluation reports that
// promotion is blocked; it never performs promotion.
const (
	EvaluationStatusScored      = "scored"
	EvaluationStatusBlocked     = "blocked"
	EvaluationStatusFailed      = "failed"
	EvaluationStatusUnavailable = "unavailable"
)

// ErrEvaluationSelfReview refuses an evaluation whose subject and reviewer are
// the same identity. The database enforces the same rule with a CHECK, so a
// self-review cannot be written even if this guard is bypassed.
var ErrEvaluationSelfReview = errors.New("reporting evaluation: subject and reviewer identities match")

var evaluationCalibrations = map[string]bool{
	EvaluationCalibrationUnknown: true,
	EvaluationCalibrationPassed:  true,
	EvaluationCalibrationFailed:  true,
}

var evaluationStatuses = map[string]bool{
	EvaluationStatusScored:      true,
	EvaluationStatusBlocked:     true,
	EvaluationStatusFailed:      true,
	EvaluationStatusUnavailable: true,
}

// ValidEvaluationCalibration reports whether s is a known calibration state.
func ValidEvaluationCalibration(s string) bool { return evaluationCalibrations[s] }

// ValidEvaluationStatus reports whether s is a known evaluation status. It
// rejects "active": activation is not an evaluation state.
func ValidEvaluationStatus(s string) bool { return evaluationStatuses[s] }

// EvaluationRecord identifies one evaluation: what was scored, how, by whom.
// CompanyID is the audience; evaluations are always company-scoped.
type EvaluationRecord struct {
	ID               int64
	CompanyID        int64
	ContentDigest    string
	RubricRevision   string
	SubjectIdentity  string
	ReviewerIdentity string
	Calibration      string // unknown | passed | failed
	Status           string // scored | blocked | failed | unavailable
}

// CriterionResultRow is one criterion's outcome inside an evaluation. CostMicros
// and LatencyMS are nil when the measurement was unavailable, which is different
// from zero.
type CriterionResultRow struct {
	CriterionID      string
	CasesTotal       int
	CasesPassed      int
	CasesFailed      int
	FirstRunFailures int
	CostMicros       *int64
	LatencyMS        *int64
	FailureDetail    string
}

// EvaluationComparisonRow is one criterion's paired comparison of a baseline and
// a candidate evaluation, with the operational counters for that pair.
type EvaluationComparisonRow struct {
	CriterionID           string
	BaselinePassed        int
	CandidatePassed       int
	CasesTotal            int
	RenderingErrors       int
	FallbackCount         int
	PersistenceFailures   int
	EvaluationInputID     string
	BaselineOutputDigest  string
	CandidateOutputDigest string
}

// validEvaluationDigest matches the migration's CHECK: 64 lowercase hex digits.
func validEvaluationDigest(s string) bool {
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

func validateEvaluationRecord(rec EvaluationRecord) error {
	if rec.CompanyID <= 0 {
		return fmt.Errorf("reporting evaluation: company id must be positive")
	}
	if !validEvaluationDigest(rec.ContentDigest) {
		return fmt.Errorf("reporting evaluation: content digest must be 64 lowercase hex characters")
	}
	if strings.TrimSpace(rec.RubricRevision) == "" {
		return fmt.Errorf("reporting evaluation: rubric revision must not be empty")
	}
	if strings.TrimSpace(rec.SubjectIdentity) == "" {
		return fmt.Errorf("reporting evaluation: subject identity must not be empty")
	}
	if strings.TrimSpace(rec.ReviewerIdentity) == "" {
		return fmt.Errorf("reporting evaluation: reviewer identity must not be empty")
	}
	if rec.SubjectIdentity == rec.ReviewerIdentity {
		return ErrEvaluationSelfReview
	}
	if !evaluationCalibrations[rec.Calibration] {
		return fmt.Errorf("reporting evaluation: unknown calibration %q", rec.Calibration)
	}
	if !evaluationStatuses[rec.Status] {
		return fmt.Errorf("reporting evaluation: unknown status %q", rec.Status)
	}
	return nil
}

// SaveEvaluation inserts one evaluation and returns its id. Self-review is
// refused in Go and again by the table's CHECK.
func (d *DB) SaveEvaluation(ctx context.Context, rec EvaluationRecord) (int64, error) {
	if err := validateEvaluationRecord(rec); err != nil {
		return 0, err
	}
	var id int64
	err := d.QueryRowContext(ctx, `INSERT INTO reporting_evaluations
		(company_id, content_digest, rubric_revision, subject_identity, reviewer_identity, calibration, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id`,
		rec.CompanyID, rec.ContentDigest, rec.RubricRevision, rec.SubjectIdentity,
		rec.ReviewerIdentity, rec.Calibration, rec.Status).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("reporting evaluation: save evaluation: %w", err)
	}
	return id, nil
}

func validateCriterionResultRow(row CriterionResultRow) error {
	if strings.TrimSpace(row.CriterionID) == "" {
		return fmt.Errorf("reporting evaluation: criterion id must not be empty")
	}
	if row.CasesTotal < 0 || row.CasesPassed < 0 || row.CasesFailed < 0 || row.FirstRunFailures < 0 {
		return fmt.Errorf("reporting evaluation: criterion %q has a negative count", row.CriterionID)
	}
	if row.CostMicros != nil && *row.CostMicros < 0 {
		return fmt.Errorf("reporting evaluation: criterion %q has a negative cost", row.CriterionID)
	}
	if row.LatencyMS != nil && *row.LatencyMS < 0 {
		return fmt.Errorf("reporting evaluation: criterion %q has a negative latency", row.CriterionID)
	}
	return nil
}

// SaveCriterionResults writes every criterion result for one evaluation in one
// transaction. The whole set is required: an empty set is an error rather than a
// successful no-op, so a caller cannot silently drop criteria. A duplicate
// criterion is left to the UNIQUE (evaluation_id, criterion_id) key, which
// rejects the batch instead of overwriting or dropping a row.
func (d *DB) SaveCriterionResults(ctx context.Context, evaluationID int64, rows []CriterionResultRow) error {
	if evaluationID <= 0 {
		return fmt.Errorf("reporting evaluation: evaluation id must be positive")
	}
	if len(rows) == 0 {
		return fmt.Errorf("reporting evaluation: at least one criterion result is required")
	}
	for _, row := range rows {
		if err := validateCriterionResultRow(row); err != nil {
			return err
		}
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to do if the commit succeeded

	var sb strings.Builder
	sb.WriteString(`INSERT INTO reporting_evaluation_results
		(evaluation_id, criterion_id, cases_total, cases_passed, cases_failed,
		 first_run_failures, cost_micros, latency_ms, failure_detail) VALUES `)
	args := make([]any, 0, len(rows)*9)
	for i, row := range rows {
		if i > 0 {
			sb.WriteString(", ")
		}
		base := i * 9
		fmt.Fprintf(&sb, "($%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d)",
			base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8, base+9)
		args = append(args, evaluationID, row.CriterionID, row.CasesTotal, row.CasesPassed,
			row.CasesFailed, row.FirstRunFailures, row.CostMicros, row.LatencyMS, row.FailureDetail)
	}
	if _, err := tx.ExecContext(ctx, sb.String(), args...); err != nil {
		return fmt.Errorf("reporting evaluation: save criterion results: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

// GetEvaluation returns one evaluation with its criterion results in criterion
// order, or nil/nil when the evaluation does not exist.
func (d *DB) GetEvaluation(ctx context.Context, id int64) (*EvaluationRecord, []*CriterionResultRow, error) {
	if id <= 0 {
		return nil, nil, nil
	}
	rec := &EvaluationRecord{}
	err := d.QueryRowContext(ctx, `SELECT id, company_id, content_digest, rubric_revision,
		subject_identity, reviewer_identity, calibration, status
		FROM reporting_evaluations WHERE id = $1`, id).Scan(
		&rec.ID, &rec.CompanyID, &rec.ContentDigest, &rec.RubricRevision,
		&rec.SubjectIdentity, &rec.ReviewerIdentity, &rec.Calibration, &rec.Status)
	if err == sql.ErrNoRows {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reporting evaluation: get evaluation %d: %w", id, err)
	}

	rows, err := d.QueryContext(ctx, `SELECT criterion_id, cases_total, cases_passed, cases_failed,
		first_run_failures, cost_micros, latency_ms, failure_detail
		FROM reporting_evaluation_results WHERE evaluation_id = $1
		ORDER BY criterion_id`, id)
	if err != nil {
		return nil, nil, fmt.Errorf("reporting evaluation: get results %d: %w", id, err)
	}
	defer rows.Close()
	results := []*CriterionResultRow{}
	for rows.Next() {
		row := &CriterionResultRow{}
		var cost, latency sql.NullInt64
		if err := rows.Scan(&row.CriterionID, &row.CasesTotal, &row.CasesPassed, &row.CasesFailed,
			&row.FirstRunFailures, &cost, &latency, &row.FailureDetail); err != nil {
			return nil, nil, fmt.Errorf("reporting evaluation: scan result %d: %w", id, err)
		}
		row.CostMicros = nullInt64Ptr(cost)
		row.LatencyMS = nullInt64Ptr(latency)
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("reporting evaluation: read results %d: %w", id, err)
	}
	return rec, results, nil
}

// ListEvaluations returns one company's evaluations, newest first. companyID is
// the audience: a non-positive id yields none rather than every company's rows.
func (d *DB) ListEvaluations(ctx context.Context, companyID int64, limit int) ([]*EvaluationRecord, error) {
	if companyID <= 0 {
		return []*EvaluationRecord{}, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.QueryContext(ctx, `SELECT id, company_id, content_digest, rubric_revision,
		subject_identity, reviewer_identity, calibration, status
		FROM reporting_evaluations WHERE company_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2`, companyID, limit)
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation: list evaluations: %w", err)
	}
	defer rows.Close()
	out := []*EvaluationRecord{}
	for rows.Next() {
		rec := &EvaluationRecord{}
		if err := rows.Scan(&rec.ID, &rec.CompanyID, &rec.ContentDigest, &rec.RubricRevision,
			&rec.SubjectIdentity, &rec.ReviewerIdentity, &rec.Calibration, &rec.Status); err != nil {
			return nil, fmt.Errorf("reporting evaluation: scan evaluation: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reporting evaluation: read evaluations: %w", err)
	}
	return out, nil
}

func validateComparisonRow(row EvaluationComparisonRow) error {
	if strings.TrimSpace(row.CriterionID) == "" {
		return fmt.Errorf("reporting evaluation: comparison criterion id must not be empty")
	}
	if row.BaselinePassed < 0 || row.CandidatePassed < 0 || row.CasesTotal < 0 ||
		row.RenderingErrors < 0 || row.FallbackCount < 0 || row.PersistenceFailures < 0 {
		return fmt.Errorf("reporting evaluation: comparison criterion %q has a negative counter", row.CriterionID)
	}
	if row.BaselinePassed > row.CasesTotal || row.CandidatePassed > row.CasesTotal {
		return fmt.Errorf("reporting evaluation: comparison criterion %q passed count exceeds total", row.CriterionID)
	}
	if row.EvaluationInputID != "" || row.BaselineOutputDigest != "" || row.CandidateOutputDigest != "" {
		if !validEvaluationDigest(row.EvaluationInputID) ||
			!validEvaluationDigest(row.BaselineOutputDigest) || !validEvaluationDigest(row.CandidateOutputDigest) {
			return fmt.Errorf("reporting evaluation: comparison criterion %q has incomplete pairing digests", row.CriterionID)
		}
	}
	return nil
}

// SaveComparison writes every criterion comparison for a baseline/candidate pair
// in one transaction. The comparison binds counts only; it neither reads nor
// changes either evaluation's status, so persisting a comparison cannot promote
// anything.
func (d *DB) SaveComparison(ctx context.Context, baselineID, candidateID int64, rows []EvaluationComparisonRow) error {
	if baselineID <= 0 || candidateID <= 0 {
		return fmt.Errorf("reporting evaluation: comparison evaluation ids must be positive")
	}
	if len(rows) == 0 {
		return fmt.Errorf("reporting evaluation: at least one comparison row is required")
	}
	for _, row := range rows {
		if err := validateComparisonRow(row); err != nil {
			return err
		}
	}
	pairing := rows[0]
	paired := pairing.EvaluationInputID != "" || pairing.BaselineOutputDigest != "" || pairing.CandidateOutputDigest != ""
	for _, row := range rows[1:] {
		if row.EvaluationInputID != pairing.EvaluationInputID ||
			row.BaselineOutputDigest != pairing.BaselineOutputDigest ||
			row.CandidateOutputDigest != pairing.CandidateOutputDigest {
			return fmt.Errorf("reporting evaluation: comparison rows disagree on pairing identity")
		}
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to do if the commit succeeded

	// IDs come from callers. Verify the persisted pair inside the write transaction.
	var matched int
	if paired {
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM reporting_evaluations b
 JOIN reporting_evaluations c ON c.company_id=b.company_id AND c.rubric_revision=b.rubric_revision
 JOIN reporting_evaluation_runs r ON r.company_id=b.company_id
   AND r.baseline_evaluation_id=b.id AND r.candidate_evaluation_id=c.id
 WHERE b.id=$1 AND c.id=$2 AND b.id<>c.id
   AND r.evaluation_input_id=$3 AND r.baseline_output_digest=$4 AND r.candidate_output_digest=$5
   AND b.content_digest=$4 AND c.content_digest=$5
 FOR SHARE OF b,c`, baselineID, candidateID, pairing.EvaluationInputID,
			pairing.BaselineOutputDigest, pairing.CandidateOutputDigest).Scan(&matched)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM reporting_evaluations b
 JOIN reporting_evaluations c ON c.company_id=b.company_id
 AND c.content_digest=b.content_digest AND c.rubric_revision=b.rubric_revision
 WHERE b.id=$1 AND c.id=$2 AND b.id<>c.id FOR SHARE OF b,c`, baselineID, candidateID).Scan(&matched)
	}
	if err != nil {
		return fmt.Errorf("reporting evaluation: incompatible comparison pair: %w", err)
	}

	var sb strings.Builder
	sb.WriteString(`INSERT INTO reporting_evaluation_comparisons
		(baseline_evaluation_id, candidate_evaluation_id, criterion_id, baseline_passed,
		 candidate_passed, cases_total, rendering_errors, fallback_count, persistence_failures,
		 evaluation_input_id, baseline_output_digest, candidate_output_digest)
		VALUES `)
	args := make([]any, 0, len(rows)*12)
	for i, row := range rows {
		if i > 0 {
			sb.WriteString(", ")
		}
		base := i * 12
		fmt.Fprintf(&sb, "($%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d)",
			base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8, base+9, base+10, base+11, base+12)
		args = append(args, baselineID, candidateID, row.CriterionID, row.BaselinePassed,
			row.CandidatePassed, row.CasesTotal, row.RenderingErrors, row.FallbackCount,
			row.PersistenceFailures, row.EvaluationInputID, row.BaselineOutputDigest, row.CandidateOutputDigest)
	}
	if _, err := tx.ExecContext(ctx, sb.String(), args...); err != nil {
		return fmt.Errorf("reporting evaluation: save comparison: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

// ListEvaluationComparisonRows returns the persisted paired rows for one
// baseline/candidate pair in criterion order, including explicit pairing
// metadata for Phase 8 runs.
func (d *DB) ListEvaluationComparisonRows(ctx context.Context, baselineID, candidateID int64) ([]EvaluationComparisonRow, error) {
	if d == nil || baselineID <= 0 || candidateID <= 0 {
		return nil, fmt.Errorf("reporting evaluation: comparison ids must be positive")
	}
	rows, err := d.QueryContext(ctx, `SELECT criterion_id, baseline_passed, candidate_passed,
		cases_total, rendering_errors, fallback_count, persistence_failures,
		evaluation_input_id, baseline_output_digest, candidate_output_digest
		FROM reporting_evaluation_comparisons
		WHERE baseline_evaluation_id=$1 AND candidate_evaluation_id=$2
		ORDER BY criterion_id`, baselineID, candidateID)
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation: list comparisons: %w", err)
	}
	defer rows.Close()
	out := []EvaluationComparisonRow{}
	for rows.Next() {
		var r EvaluationComparisonRow
		if err := rows.Scan(&r.CriterionID, &r.BaselinePassed, &r.CandidatePassed,
			&r.CasesTotal, &r.RenderingErrors, &r.FallbackCount, &r.PersistenceFailures,
			&r.EvaluationInputID, &r.BaselineOutputDigest, &r.CandidateOutputDigest); err != nil {
			return nil, fmt.Errorf("reporting evaluation: scan comparison: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
