package db

// Reporting evaluation runs (migration 0047, Phase 8B).
//
// One row freezes an owner's evaluation draft before scoring: canonical draft
// bytes and digest, the draft's content digest (the identity a later proposal
// binds), a common evaluation input id for pairing baseline and candidate,
// separate output digests, rubric/corpus/reviewer/controls and the improvement
// target and acceptable variation declared before the run. The resulting
// baseline and candidate evaluation ids are recorded when scoring finishes.
//
// A retry with the same (company_id, idempotency_key) returns the existing run
// iff every frozen field is identical; reusing the key with a changed draft is
// a conflict. Nothing here can activate or approve anything.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	EvaluationRunStatusRunning     = "running"
	EvaluationRunStatusScored      = "scored"
	EvaluationRunStatusBlocked     = "blocked"
	EvaluationRunStatusFailed      = "failed"
	EvaluationRunStatusUnavailable = "unavailable"

	maxEvaluationRunKey        = 256
	maxEvaluationRunDraftBytes = 4 << 20
	maxEvaluationRunControls   = 64 << 10
	maxEvaluationRunText       = 4000
)

var (
	ErrEvaluationRunInvalid  = errors.New("reporting evaluation run: invalid")
	ErrEvaluationRunConflict = errors.New("reporting evaluation run: idempotency key already used with different frozen inputs")
	ErrEvaluationRunNotFound = errors.New("reporting evaluation run: not found")
)

type EvaluationRun struct {
	ID                    int64
	CompanyID             int64
	IdempotencyKey        string
	DraftJSON             []byte
	DraftDigest           string
	ContentDigest         string
	EvaluationInputID     string
	BaselineOutputDigest  string
	CandidateOutputDigest string
	RubricRevision        string
	RubricHash            string
	CorpusID              string
	CorpusDigest          string
	CorpusCases           int
	ReviewerIdentity      string
	SubjectIdentity       string
	Controls              []byte
	ImprovementTarget     string
	AcceptableVariation   string
	Calibration           string
	Status                string
	ReasonCode            string
	ErrorDetail           string
	BaselineEvaluationID  *int64
	CandidateEvaluationID *int64
	CreatedBy             string
	CreatedAt             time.Time
	UpdatedAt             time.Time
	CompletedAt           *time.Time
}

// EvaluationRunInput is everything frozen when a run starts. Status starts at
// running; calibration starts unknown.
type EvaluationRunInput struct {
	CompanyID             int64
	IdempotencyKey        string
	DraftJSON             []byte
	DraftDigest           string
	ContentDigest         string
	EvaluationInputID     string
	BaselineOutputDigest  string
	CandidateOutputDigest string
	RubricRevision        string
	RubricHash            string
	CorpusID              string
	CorpusDigest          string
	CorpusCases           int
	ReviewerIdentity      string
	SubjectIdentity       string
	Controls              []byte
	ImprovementTarget     string
	AcceptableVariation   string
	CreatedBy             string
}

// EvaluationRunResult is the mutable outcome written after scoring.
type EvaluationRunResult struct {
	Calibration           string
	Status                string
	ReasonCode            string
	ErrorDetail           string
	BaselineEvaluationID  *int64
	CandidateEvaluationID *int64
}

var evaluationRunStatuses = map[string]bool{
	EvaluationRunStatusRunning:     true,
	EvaluationRunStatusScored:      true,
	EvaluationRunStatusBlocked:     true,
	EvaluationRunStatusFailed:      true,
	EvaluationRunStatusUnavailable: true,
}

func validEvaluationRunStatus(s string) bool { return evaluationRunStatuses[s] }

func canonicalControlsJSON(raw []byte) ([]byte, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return []byte(`{}`), nil
	}
	if len(raw) > maxEvaluationRunControls {
		return nil, fmt.Errorf("%w: controls are too large", ErrEvaluationRunInvalid)
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%w: controls must be a JSON object", ErrEvaluationRunInvalid)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after controls", ErrEvaluationRunInvalid)
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%w: encode controls: %v", ErrEvaluationRunInvalid, err)
	}
	return out, nil
}

func validateEvaluationRunInput(in *EvaluationRunInput) ([]byte, error) {
	if in.CompanyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrEvaluationRunInvalid)
	}
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.IdempotencyKey == "" || len(in.IdempotencyKey) > maxEvaluationRunKey {
		return nil, fmt.Errorf("%w: idempotency key must be 1..%d bytes", ErrEvaluationRunInvalid, maxEvaluationRunKey)
	}
	if len(in.DraftJSON) == 0 || len(in.DraftJSON) > maxEvaluationRunDraftBytes {
		return nil, fmt.Errorf("%w: draft bytes are required and bounded", ErrEvaluationRunInvalid)
	}
	for name, digest := range map[string]string{
		"draft": in.DraftDigest, "content": in.ContentDigest, "input": in.EvaluationInputID,
		"baseline output": in.BaselineOutputDigest, "candidate output": in.CandidateOutputDigest,
		"rubric hash": in.RubricHash, "corpus": in.CorpusDigest,
	} {
		if !validEvaluationDigest(digest) {
			return nil, fmt.Errorf("%w: %s digest must be 64 lowercase hex characters", ErrEvaluationRunInvalid, name)
		}
	}
	if strings.TrimSpace(in.RubricRevision) == "" {
		return nil, fmt.Errorf("%w: rubric revision is required", ErrEvaluationRunInvalid)
	}
	if strings.TrimSpace(in.CorpusID) == "" || in.CorpusCases <= 0 {
		return nil, fmt.Errorf("%w: corpus id and positive case count are required", ErrEvaluationRunInvalid)
	}
	in.ReviewerIdentity = strings.TrimSpace(in.ReviewerIdentity)
	in.SubjectIdentity = strings.TrimSpace(in.SubjectIdentity)
	if in.ReviewerIdentity == "" || in.SubjectIdentity == "" {
		return nil, fmt.Errorf("%w: subject and reviewer identities are required", ErrEvaluationRunInvalid)
	}
	if in.ReviewerIdentity == in.SubjectIdentity {
		return nil, ErrEvaluationSelfReview
	}
	controls, err := canonicalControlsJSON(in.Controls)
	if err != nil {
		return nil, err
	}
	in.Controls = controls
	in.ImprovementTarget = strings.TrimSpace(in.ImprovementTarget)
	in.AcceptableVariation = strings.TrimSpace(in.AcceptableVariation)
	if in.ImprovementTarget == "" || in.AcceptableVariation == "" {
		return nil, fmt.Errorf("%w: improvement target and acceptable variation are required before scoring", ErrEvaluationRunInvalid)
	}
	if len(in.ImprovementTarget) > maxEvaluationRunText || len(in.AcceptableVariation) > maxEvaluationRunText {
		return nil, fmt.Errorf("%w: improvement target or acceptable variation is too long", ErrEvaluationRunInvalid)
	}
	in.CreatedBy = strings.TrimSpace(in.CreatedBy)
	if in.CreatedBy == "" {
		return nil, fmt.Errorf("%w: created_by is required", ErrEvaluationRunInvalid)
	}
	return controls, nil
}

const evaluationRunColumns = `id, company_id, idempotency_key, draft_json, draft_digest,
	content_digest, evaluation_input_id, baseline_output_digest, candidate_output_digest,
	rubric_revision, rubric_hash, corpus_id, corpus_digest, corpus_cases,
	reviewer_identity, subject_identity, controls, improvement_target, acceptable_variation,
	calibration, status, reason_code, error_detail, baseline_evaluation_id, candidate_evaluation_id,
	created_by, created_at, updated_at, completed_at`

func scanEvaluationRun(sc interface{ Scan(...any) error }) (*EvaluationRun, error) {
	var r EvaluationRun
	var controls []byte
	var baselineID, candidateID sql.NullInt64
	var completed sql.NullTime
	err := sc.Scan(&r.ID, &r.CompanyID, &r.IdempotencyKey, &r.DraftJSON, &r.DraftDigest,
		&r.ContentDigest, &r.EvaluationInputID, &r.BaselineOutputDigest, &r.CandidateOutputDigest,
		&r.RubricRevision, &r.RubricHash, &r.CorpusID, &r.CorpusDigest, &r.CorpusCases,
		&r.ReviewerIdentity, &r.SubjectIdentity, &controls, &r.ImprovementTarget, &r.AcceptableVariation,
		&r.Calibration, &r.Status, &r.ReasonCode, &r.ErrorDetail, &baselineID, &candidateID,
		&r.CreatedBy, &r.CreatedAt, &r.UpdatedAt, &completed)
	if err != nil {
		return nil, err
	}
	r.Controls = controls
	if baselineID.Valid {
		v := baselineID.Int64
		r.BaselineEvaluationID = &v
	}
	if candidateID.Valid {
		v := candidateID.Int64
		r.CandidateEvaluationID = &v
	}
	if completed.Valid {
		v := completed.Time
		r.CompletedAt = &v
	}
	return &r, nil
}

func evaluationRunMatchesFrozen(r *EvaluationRun, in EvaluationRunInput) bool {
	if r == nil {
		return false
	}
	if !bytes.Equal(r.DraftJSON, in.DraftJSON) || r.DraftDigest != in.DraftDigest ||
		r.ContentDigest != in.ContentDigest || r.EvaluationInputID != in.EvaluationInputID ||
		r.BaselineOutputDigest != in.BaselineOutputDigest || r.CandidateOutputDigest != in.CandidateOutputDigest ||
		r.RubricRevision != in.RubricRevision || r.RubricHash != in.RubricHash ||
		r.CorpusID != in.CorpusID || r.CorpusDigest != in.CorpusDigest || r.CorpusCases != in.CorpusCases ||
		r.ReviewerIdentity != in.ReviewerIdentity || r.SubjectIdentity != in.SubjectIdentity ||
		r.ImprovementTarget != in.ImprovementTarget || r.AcceptableVariation != in.AcceptableVariation ||
		r.CreatedBy != in.CreatedBy {
		return false
	}
	got, err := canonicalControlsJSON(r.Controls)
	if err != nil {
		return false
	}
	want, err := canonicalControlsJSON(in.Controls)
	if err != nil {
		return false
	}
	return bytes.Equal(got, want)
}

// CreateOrGetEvaluationRun creates one frozen run, or returns the existing run
// when the company/idempotency key already names identical frozen inputs. A
// different draft (or any other frozen field) under the same key returns
// ErrEvaluationRunConflict and writes nothing.
func (d *DB) CreateOrGetEvaluationRun(ctx context.Context, in EvaluationRunInput) (*EvaluationRun, bool, error) {
	if d == nil {
		return nil, false, ErrEvaluationRunInvalid
	}
	controls, err := validateEvaluationRunInput(&in)
	if err != nil {
		return nil, false, err
	}
	var id int64
	err = d.QueryRowContext(ctx, `INSERT INTO reporting_evaluation_runs
		(company_id, idempotency_key, draft_json, draft_digest, content_digest, evaluation_input_id,
		 baseline_output_digest, candidate_output_digest, rubric_revision, rubric_hash,
		 corpus_id, corpus_digest, corpus_cases, reviewer_identity, subject_identity, controls,
		 improvement_target, acceptable_variation, calibration, status, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::jsonb,$17,$18,'unknown','running',$19)
		ON CONFLICT (company_id, idempotency_key) DO NOTHING
		RETURNING id`,
		in.CompanyID, in.IdempotencyKey, string(in.DraftJSON), in.DraftDigest, in.ContentDigest, in.EvaluationInputID,
		in.BaselineOutputDigest, in.CandidateOutputDigest, in.RubricRevision, in.RubricHash,
		in.CorpusID, in.CorpusDigest, in.CorpusCases, in.ReviewerIdentity, in.SubjectIdentity, string(controls),
		in.ImprovementTarget, in.AcceptableVariation, in.CreatedBy).Scan(&id)
	if err == nil {
		r, err := d.GetEvaluationRun(ctx, in.CompanyID, id)
		return r, true, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, fmt.Errorf("reporting evaluation run: create: %w", err)
	}
	existing, err := d.GetEvaluationRunByIdempotencyKey(ctx, in.CompanyID, in.IdempotencyKey)
	if err != nil {
		return nil, false, err
	}
	if existing == nil {
		return nil, false, fmt.Errorf("%w: key %q", ErrEvaluationRunConflict, in.IdempotencyKey)
	}
	if !evaluationRunMatchesFrozen(existing, in) {
		return nil, false, fmt.Errorf("%w: key %q", ErrEvaluationRunConflict, in.IdempotencyKey)
	}
	return existing, false, nil
}

func (d *DB) GetEvaluationRun(ctx context.Context, companyID, id int64) (*EvaluationRun, error) {
	if d == nil || companyID <= 0 || id <= 0 {
		return nil, nil
	}
	r, err := scanEvaluationRun(d.QueryRowContext(ctx, `SELECT `+evaluationRunColumns+`
		FROM reporting_evaluation_runs WHERE id=$1 AND company_id=$2`, id, companyID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation run: get %d: %w", id, err)
	}
	return r, nil
}

func (d *DB) GetEvaluationRunByIdempotencyKey(ctx context.Context, companyID int64, key string) (*EvaluationRun, error) {
	if d == nil || companyID <= 0 || strings.TrimSpace(key) == "" {
		return nil, nil
	}
	r, err := scanEvaluationRun(d.QueryRowContext(ctx, `SELECT `+evaluationRunColumns+`
		FROM reporting_evaluation_runs WHERE company_id=$1 AND idempotency_key=$2`, companyID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation run: get by key: %w", err)
	}
	return r, nil
}

// EvaluationRunQuerier is the shared QueryRow surface for *DB and *sql.Tx, so
// proposal verification can re-check the run inside its decision transaction.
type EvaluationRunQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// LookupEvaluationRunByCandidateEvaluation returns the newest run whose
// candidate evaluation is evaluationID in companyID, or nil.
func LookupEvaluationRunByCandidateEvaluation(ctx context.Context, q EvaluationRunQuerier, companyID, evaluationID int64) (*EvaluationRun, error) {
	if q == nil || companyID <= 0 || evaluationID <= 0 {
		return nil, nil
	}
	r, err := scanEvaluationRun(q.QueryRowContext(ctx, `SELECT `+evaluationRunColumns+`
		FROM reporting_evaluation_runs
		WHERE company_id=$1 AND candidate_evaluation_id=$2
		ORDER BY id DESC LIMIT 1`, companyID, evaluationID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation run: lookup candidate evaluation %d: %w", evaluationID, err)
	}
	return r, nil
}

// UpdateEvaluationRun stores the outcome of a run. It never changes the frozen
// inputs (draft, rubric, corpus, identities, controls, target or variation).
func (d *DB) UpdateEvaluationRun(ctx context.Context, companyID, id int64, res EvaluationRunResult) error {
	if d == nil || companyID <= 0 || id <= 0 {
		return fmt.Errorf("%w: company and run ids must be positive", ErrEvaluationRunInvalid)
	}
	if !validEvaluationRunStatus(res.Status) || res.Status == EvaluationRunStatusRunning {
		return fmt.Errorf("%w: final status %q is invalid", ErrEvaluationRunInvalid, res.Status)
	}
	if !ValidEvaluationCalibration(res.Calibration) {
		return fmt.Errorf("%w: unknown calibration %q", ErrEvaluationRunInvalid, res.Calibration)
	}
	res.ReasonCode = strings.TrimSpace(res.ReasonCode)
	res.ErrorDetail = strings.TrimSpace(res.ErrorDetail)
	if len(res.ReasonCode) > 128 || len(res.ErrorDetail) > maxEvaluationRunText {
		return fmt.Errorf("%w: reason or error detail is too long", ErrEvaluationRunInvalid)
	}
	if res.BaselineEvaluationID != nil && *res.BaselineEvaluationID <= 0 {
		return fmt.Errorf("%w: baseline evaluation id must be positive", ErrEvaluationRunInvalid)
	}
	if res.CandidateEvaluationID != nil && *res.CandidateEvaluationID <= 0 {
		return fmt.Errorf("%w: candidate evaluation id must be positive", ErrEvaluationRunInvalid)
	}
	var baselineID, candidateID any
	if res.BaselineEvaluationID != nil {
		baselineID = *res.BaselineEvaluationID
	}
	if res.CandidateEvaluationID != nil {
		candidateID = *res.CandidateEvaluationID
	}
	out, err := d.ExecContext(ctx, `UPDATE reporting_evaluation_runs
		SET calibration=$3, status=$4, reason_code=$5, error_detail=$6,
		    baseline_evaluation_id=COALESCE($7::bigint, baseline_evaluation_id),
		    candidate_evaluation_id=COALESCE($8::bigint, candidate_evaluation_id),
		    updated_at=now(), completed_at=now()
		WHERE id=$1 AND company_id=$2`,
		id, companyID, res.Calibration, res.Status, res.ReasonCode, res.ErrorDetail, baselineID, candidateID)
	if err != nil {
		return fmt.Errorf("reporting evaluation run: update %d: %w", id, err)
	}
	if n, err := out.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return fmt.Errorf("%w: run %d in company %d", ErrEvaluationRunNotFound, id, companyID)
	}
	return nil
}
