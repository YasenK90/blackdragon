package db

// Reporting evaluation gate evidence (migration 0043): the immutable Phase 5
// record that Phase 6 reads before asking the owner to approve anything.
//
// This file deliberately defines its own gate vocabulary. Package db must not
// import internal/reportlearning, so the Phase 5 review package maps its
// GateReport onto EvaluationControl values when it builds the evidence; the
// contract is the JSON shape here, not a package dependency.
//
// Evidence binds exact identities, not labels: the company, the report content
// digest, the full rubric revision and its hash, the candidate revision and
// asset, the frozen corpus, every hard-gate outcome and every criterion total.
// Attaching it verifies those bindings against the persisted evaluation and its
// criteria, and the read-side eligibility check verifies them again inside the
// caller's transaction. Missing or partial evidence is an error, never an
// implicit "not yet": Phase 6 must fail closed.
//
// Nothing here activates, approves or promotes anything. Eligibility means one
// evaluation has complete evidence and every gate except the owner's is pass;
// the owner gate is still pending, so approval remains a Phase 6 action.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// EvaluationEvidenceSchemaVersion is the only evidence document version this
// package accepts. A stored document with any other version is incomplete.
const EvaluationEvidenceSchemaVersion = 1

// EvaluationGateOwnerApproval is the one gate evidence does not require to
// pass: Phase 5 records it as pending, and only Phase 6 may resolve it.
const EvaluationGateOwnerApproval = "owner_approval"

// Control outcomes inside stored evidence. "pending" is used for the owner gate;
// the seven independent gates are pass or fail (unknown is not a pass).
const (
	EvaluationControlPass    = "pass"
	EvaluationControlFail    = "fail"
	EvaluationControlUnknown = "unknown"
	EvaluationControlPending = "pending"
)

// evaluationIndependentGateIDs is the fixed set of seven hard gates whose
// evidence must be "pass" before an evaluation is eligible. Order matches the
// Phase 5 GateReport order, which keeps diagnostics deterministic.
var evaluationIndependentGateIDs = [...]string{
	"authorization",
	"verification",
	"disclosure",
	"unsupported_claim",
	"unapproved_retrieval",
	"criteria",
	"rollback_format",
}

var evaluationControlStates = map[string]bool{
	EvaluationControlPass:    true,
	EvaluationControlFail:    true,
	EvaluationControlUnknown: true,
	EvaluationControlPending: true,
}

var (
	// ErrEvaluationEvidenceMissing means the evaluation exists but no evidence
	// document was ever attached. It is never treated as "eligible".
	ErrEvaluationEvidenceMissing = errors.New("reporting evaluation evidence: missing")
	// ErrEvaluationEvidenceIncomplete means the document is absent, malformed,
	// partial or inconsistent with the persisted evaluation. Callers must fail
	// closed; the message names the offending field or criterion.
	ErrEvaluationEvidenceIncomplete = errors.New("reporting evaluation evidence: incomplete or inconsistent")
	// ErrEvaluationEvidenceImmutable means evidence was already attached, or a
	// write tried to replace evidence that exists. Evidence is write-once.
	ErrEvaluationEvidenceImmutable = errors.New("reporting evaluation evidence: already recorded")
	// ErrEvaluationNotFound means no evaluation with that id exists for the
	// requested company (wrong company is indistinguishable from missing).
	ErrEvaluationNotFound = errors.New("reporting evaluation: not found")
)

// EvaluationIndependentGateIDs returns a copy of the seven independent gate ids
// whose evidence must be "pass" for eligibility.
func EvaluationIndependentGateIDs() []string {
	out := make([]string, len(evaluationIndependentGateIDs))
	copy(out, evaluationIndependentGateIDs[:])
	return out
}

// EvaluationEvidence is the write-once Phase 5 evidence document. It is stored
// as JSONB on reporting_evaluations and is never updated after attachment.
type EvaluationEvidence struct {
	SchemaVersion     int                        `json:"schema_version"`
	CompanyID         int64                      `json:"company_id"`
	ContentDigest     string                     `json:"content_digest"`
	RubricRevision    string                     `json:"rubric_revision"`
	RubricHash        string                     `json:"rubric_hash"`
	CandidateRevision string                     `json:"candidate_revision"`
	CandidateAsset    string                     `json:"candidate_asset"`
	SubjectIdentity   string                     `json:"subject_identity"`
	ReviewerIdentity  string                     `json:"reviewer_identity"`
	Corpus            EvaluationCorpusEvidence   `json:"corpus"`
	Controls          []EvaluationControl        `json:"controls"`
	Criteria          []EvaluationCriterionTotal `json:"criteria"`
}

// EvaluationCorpusEvidence freezes the evaluation corpus by identity, digest
// and case count. Cases must be positive: an empty corpus is missing evidence,
// not a corpus that happened to score nothing.
type EvaluationCorpusEvidence struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
	Cases  int    `json:"cases"`
}

// EvaluationControl is one hard-gate outcome recorded by the evidence producer.
// Detail is free text for the operator; State carries the decision.
type EvaluationControl struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// EvaluationCriterionTotal is the complete expected outcome for one required
// criterion. CasesPassed + CasesFailed must equal CasesTotal; a partial total
// is rejected rather than compared as if it were complete.
type EvaluationCriterionTotal struct {
	CriterionID string `json:"criterion_id"`
	CasesTotal  int    `json:"cases_total"`
	CasesPassed int    `json:"cases_passed"`
	CasesFailed int    `json:"cases_failed"`
}

// EvaluationEligibility is the read-side verdict for one evaluation. Eligible
// only means "complete evidence, all seven independent gates pass, owner gate
// pending"; it is not an approval and never changes persisted state.
type EvaluationEligibility struct {
	EvaluationID      int64
	CompanyID         int64
	ContentDigest     string
	RubricRevision    string
	CandidateRevision string
	CandidateAsset    string
	Eligible          bool
	// Reasons lists every unmet condition in deterministic order. It is empty
	// exactly when Eligible is true.
	Reasons []string
}

// rubricRevisionParts splits the "<revision>@sha256:<hex>" form written by the
// Phase 5 review path. A revision without a well-formed hash cannot be bound.
func rubricRevisionParts(revision string) (name, hash string, ok bool) {
	const marker = "@sha256:"
	idx := strings.LastIndex(revision, marker)
	if idx <= 0 {
		return "", "", false
	}
	name = strings.TrimSpace(revision[:idx])
	hash = revision[idx+len(marker):]
	if name == "" || !validEvaluationDigest(hash) {
		return "", "", false
	}
	return name, hash, true
}

// ValidateEvaluationEvidence checks the document's shape and internal bindings
// without touching the database. Database consistency (company, content,
// rubric, stored criteria) is checked by AttachEvaluationEvidence and
// CheckEvaluationEligibility.
func ValidateEvaluationEvidence(ev EvaluationEvidence) error {
	if ev.SchemaVersion != EvaluationEvidenceSchemaVersion {
		return fmt.Errorf("%w: schema version %d, want %d",
			ErrEvaluationEvidenceIncomplete, ev.SchemaVersion, EvaluationEvidenceSchemaVersion)
	}
	if ev.CompanyID <= 0 {
		return fmt.Errorf("%w: company id must be positive", ErrEvaluationEvidenceIncomplete)
	}
	if !validEvaluationDigest(ev.ContentDigest) {
		return fmt.Errorf("%w: content digest must be 64 lowercase hex characters", ErrEvaluationEvidenceIncomplete)
	}
	if _, hash, ok := rubricRevisionParts(ev.RubricRevision); !ok {
		return fmt.Errorf("%w: rubric revision must be <revision>@sha256:<64 lowercase hex>", ErrEvaluationEvidenceIncomplete)
	} else if !validEvaluationDigest(ev.RubricHash) || ev.RubricHash != hash {
		return fmt.Errorf("%w: rubric hash does not match the rubric revision", ErrEvaluationEvidenceIncomplete)
	}
	if strings.TrimSpace(ev.CandidateRevision) == "" {
		return fmt.Errorf("%w: candidate revision must not be empty", ErrEvaluationEvidenceIncomplete)
	}
	if strings.TrimSpace(ev.CandidateAsset) == "" {
		return fmt.Errorf("%w: candidate asset must not be empty", ErrEvaluationEvidenceIncomplete)
	}
	subject, reviewer := strings.TrimSpace(ev.SubjectIdentity), strings.TrimSpace(ev.ReviewerIdentity)
	if subject == "" || reviewer == "" {
		return fmt.Errorf("%w: subject and reviewer identities must not be empty", ErrEvaluationEvidenceIncomplete)
	}
	if subject == reviewer {
		return ErrEvaluationSelfReview
	}
	if strings.TrimSpace(ev.Corpus.ID) == "" || !validEvaluationDigest(ev.Corpus.Digest) || ev.Corpus.Cases <= 0 {
		return fmt.Errorf("%w: frozen corpus requires an id, a 64 lowercase hex digest and a positive case count", ErrEvaluationEvidenceIncomplete)
	}
	if err := validateEvaluationControls(ev.Controls); err != nil {
		return err
	}
	return validateEvidenceCriteria(ev.Criteria)
}

func validateEvaluationControls(controls []EvaluationControl) error {
	want := len(evaluationIndependentGateIDs) + 1
	if len(controls) != want {
		return fmt.Errorf("%w: %d gate controls, want %d", ErrEvaluationEvidenceIncomplete, len(controls), want)
	}
	seen := make(map[string]bool, len(controls))
	for _, c := range controls {
		if strings.TrimSpace(c.ID) == "" {
			return fmt.Errorf("%w: gate control has an empty id", ErrEvaluationEvidenceIncomplete)
		}
		if !evaluationControlStates[c.State] {
			return fmt.Errorf("%w: gate %q has unknown state %q", ErrEvaluationEvidenceIncomplete, c.ID, c.State)
		}
		if seen[c.ID] {
			return fmt.Errorf("%w: gate %q appears more than once", ErrEvaluationEvidenceIncomplete, c.ID)
		}
		seen[c.ID] = true
	}
	for _, id := range evaluationIndependentGateIDs {
		if !seen[id] {
			return fmt.Errorf("%w: gate %q is missing", ErrEvaluationEvidenceIncomplete, id)
		}
	}
	if !seen[EvaluationGateOwnerApproval] {
		return fmt.Errorf("%w: gate %q is missing", ErrEvaluationEvidenceIncomplete, EvaluationGateOwnerApproval)
	}
	for id := range seen {
		known := id == EvaluationGateOwnerApproval
		for _, gateID := range evaluationIndependentGateIDs {
			known = known || id == gateID
		}
		if !known {
			return fmt.Errorf("%w: unknown gate %q in evidence", ErrEvaluationEvidenceIncomplete, id)
		}
	}
	return nil
}

func validateEvidenceCriteria(criteria []EvaluationCriterionTotal) error {
	if len(criteria) == 0 {
		return fmt.Errorf("%w: at least one criterion total is required", ErrEvaluationEvidenceIncomplete)
	}
	seen := make(map[string]bool, len(criteria))
	for _, c := range criteria {
		if strings.TrimSpace(c.CriterionID) == "" {
			return fmt.Errorf("%w: criterion total has an empty id", ErrEvaluationEvidenceIncomplete)
		}
		if seen[c.CriterionID] {
			return fmt.Errorf("%w: criterion %q appears more than once", ErrEvaluationEvidenceIncomplete, c.CriterionID)
		}
		seen[c.CriterionID] = true
		if c.CasesTotal <= 0 || c.CasesPassed < 0 || c.CasesFailed < 0 || c.CasesPassed+c.CasesFailed != c.CasesTotal {
			return fmt.Errorf("%w: criterion %q total is incomplete (total=%d passed=%d failed=%d)",
				ErrEvaluationEvidenceIncomplete, c.CriterionID, c.CasesTotal, c.CasesPassed, c.CasesFailed)
		}
	}
	return nil
}

// EvaluationEligibilityQuerier is the read surface shared by *DB and *sql.Tx.
// Phase 6 calls CheckEvaluationEligibility with its own transaction so the
// evidence and the decision it supports are read under the same snapshot.
type EvaluationEligibilityQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// AttachEvaluationEvidence writes the evidence document exactly once. The write
// is refused when:
//   - the document is missing fields, partial or self-reviewed
//   - the bound company, content digest, rubric revision/hash, subject or
//     reviewer do not match the persisted evaluation
//   - its criterion totals do not exactly match the persisted results
//   - evidence was already attached
//
// The table trigger refuses replacement outside this function as well.
func (d *DB) AttachEvaluationEvidence(ctx context.Context, companyID, evaluationID int64, ev EvaluationEvidence) error {
	if companyID <= 0 || evaluationID <= 0 {
		return fmt.Errorf("%w: company and evaluation ids must be positive", ErrEvaluationEvidenceIncomplete)
	}
	if ev.CompanyID != companyID {
		return fmt.Errorf("%w: evidence company %d does not match %d", ErrEvaluationEvidenceIncomplete, ev.CompanyID, companyID)
	}
	if err := ValidateEvaluationEvidence(ev); err != nil {
		return err
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("reporting evaluation evidence: encode: %w", err)
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	var (
		storedCompany                                    int64
		contentDigest, rubricRevision, subject, reviewer string
		alreadyAttached                                  bool
	)
	err = tx.QueryRowContext(ctx, `SELECT company_id, content_digest, rubric_revision,
		subject_identity, reviewer_identity, gate_evidence IS NOT NULL
		FROM reporting_evaluations WHERE id = $1 AND company_id = $2 FOR UPDATE`,
		evaluationID, companyID).Scan(&storedCompany, &contentDigest, &rubricRevision,
		&subject, &reviewer, &alreadyAttached)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: evaluation %d for company %d", ErrEvaluationNotFound, evaluationID, companyID)
	}
	if err != nil {
		return fmt.Errorf("reporting evaluation evidence: read evaluation %d: %w", evaluationID, err)
	}
	if alreadyAttached {
		return fmt.Errorf("%w: evaluation %d", ErrEvaluationEvidenceImmutable, evaluationID)
	}
	if ev.ContentDigest != contentDigest {
		return fmt.Errorf("%w: evidence content digest does not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	if ev.RubricRevision != rubricRevision {
		return fmt.Errorf("%w: evidence rubric revision does not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	_, storedHash, ok := rubricRevisionParts(rubricRevision)
	if !ok || ev.RubricHash != storedHash {
		return fmt.Errorf("%w: evidence rubric hash does not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	if ev.SubjectIdentity != subject || ev.ReviewerIdentity != reviewer {
		return fmt.Errorf("%w: evidence reviewers do not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	if strings.TrimSpace(subject) == strings.TrimSpace(reviewer) {
		return ErrEvaluationSelfReview
	}
	if err := checkEvidenceMatchesStoredResults(ctx, tx, evaluationID, ev.Criteria); err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `UPDATE reporting_evaluations SET gate_evidence = $1::jsonb
		WHERE id = $2 AND company_id = $3 AND gate_evidence IS NULL`,
		string(payload), evaluationID, companyID)
	if err != nil {
		return fmt.Errorf("reporting evaluation evidence: attach to %d: %w", evaluationID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("reporting evaluation evidence: attach result %d: %w", evaluationID, err)
	}
	if affected != 1 {
		return fmt.Errorf("%w: evaluation %d", ErrEvaluationEvidenceImmutable, evaluationID)
	}
	return tx.Commit()
}

// GetEvaluationEvidence returns the evidence attached to one evaluation in one
// company, or nil/nil when the evaluation does not exist for that company or
// has no evidence yet. companyID is the audience: a non-positive id yields none.
func (d *DB) GetEvaluationEvidence(ctx context.Context, companyID, evaluationID int64) (*EvaluationEvidence, error) {
	if companyID <= 0 || evaluationID <= 0 {
		return nil, nil
	}
	var payload []byte
	err := d.QueryRowContext(ctx, `SELECT gate_evidence FROM reporting_evaluations
		WHERE id = $1 AND company_id = $2`, evaluationID, companyID).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation evidence: read evaluation %d: %w", evaluationID, err)
	}
	if payload == nil {
		return nil, nil
	}
	ev, err := decodeEvaluationEvidence(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: stored evidence for evaluation %d: %v", ErrEvaluationEvidenceIncomplete, evaluationID, err)
	}
	if err := ValidateEvaluationEvidence(ev); err != nil {
		return nil, fmt.Errorf("%w: stored evidence for evaluation %d", err, evaluationID)
	}
	return &ev, nil
}

// CheckEvaluationEligibility decides whether one evaluation may be put to the
// owner in Phase 6. Run it with the caller's transaction (*sql.Tx) so no write
// can move the evaluation between the check and the decision; *DB works for
// read-only diagnostics.
//
// Missing or partial evidence returns an error (fail closed). Complete evidence
// that simply does not meet the conditions returns Eligible=false with Reasons,
// for example a failed gate or a blocked evaluation.
func CheckEvaluationEligibility(ctx context.Context, q EvaluationEligibilityQuerier, companyID, evaluationID int64) (EvaluationEligibility, error) {
	out := EvaluationEligibility{EvaluationID: evaluationID, CompanyID: companyID}
	if q == nil || companyID <= 0 || evaluationID <= 0 {
		return out, fmt.Errorf("%w: company and evaluation ids must be positive", ErrEvaluationEvidenceIncomplete)
	}

	var (
		contentDigest, rubricRevision, subject, reviewer string
		status, calibration                              string
		payload                                          []byte
	)
	err := q.QueryRowContext(ctx, `SELECT content_digest, rubric_revision,
		subject_identity, reviewer_identity, status, calibration, gate_evidence
		FROM reporting_evaluations WHERE id = $1 AND company_id = $2 FOR SHARE`,
		evaluationID, companyID).Scan(&contentDigest, &rubricRevision,
		&subject, &reviewer, &status, &calibration, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return out, fmt.Errorf("%w: evaluation %d for company %d", ErrEvaluationNotFound, evaluationID, companyID)
	}
	if err != nil {
		return out, fmt.Errorf("reporting evaluation evidence: eligibility read %d: %w", evaluationID, err)
	}
	if payload == nil {
		return out, fmt.Errorf("%w: evaluation %d", ErrEvaluationEvidenceMissing, evaluationID)
	}
	ev, err := decodeEvaluationEvidence(payload)
	if err != nil {
		return out, fmt.Errorf("%w: evaluation %d: %v", ErrEvaluationEvidenceIncomplete, evaluationID, err)
	}
	if err := ValidateEvaluationEvidence(ev); err != nil {
		return out, err
	}

	out.ContentDigest = contentDigest
	out.RubricRevision = rubricRevision
	out.CandidateRevision = ev.CandidateRevision
	out.CandidateAsset = ev.CandidateAsset

	if ev.CompanyID != companyID {
		return out, fmt.Errorf("%w: stored evidence company %d does not match %d", ErrEvaluationEvidenceIncomplete, ev.CompanyID, companyID)
	}
	if ev.ContentDigest != contentDigest {
		return out, fmt.Errorf("%w: stored evidence content digest does not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	if ev.RubricRevision != rubricRevision {
		return out, fmt.Errorf("%w: stored evidence rubric revision does not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	_, storedHash, ok := rubricRevisionParts(rubricRevision)
	if !ok || ev.RubricHash != storedHash {
		return out, fmt.Errorf("%w: stored evidence rubric hash does not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	if ev.SubjectIdentity != subject || ev.ReviewerIdentity != reviewer {
		return out, fmt.Errorf("%w: stored evidence reviewers do not match evaluation %d", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	if err := checkEvidenceMatchesStoredResults(ctx, q, evaluationID, ev.Criteria); err != nil {
		return out, err
	}

	if status != EvaluationStatusScored {
		out.Reasons = append(out.Reasons, fmt.Sprintf("evaluation status is %q, want %q", status, EvaluationStatusScored))
	}
	if calibration != EvaluationCalibrationPassed {
		out.Reasons = append(out.Reasons, fmt.Sprintf("calibration is %q, want %q", calibration, EvaluationCalibrationPassed))
	}
	if strings.TrimSpace(subject) == strings.TrimSpace(reviewer) {
		out.Reasons = append(out.Reasons, "subject and reviewer identities are not distinct")
	}

	states := make(map[string]string, len(ev.Controls))
	for _, c := range ev.Controls {
		states[c.ID] = c.State
	}
	for _, id := range evaluationIndependentGateIDs {
		if states[id] != EvaluationControlPass {
			out.Reasons = append(out.Reasons, fmt.Sprintf("gate %q is %q, want %q", id, states[id], EvaluationControlPass))
		}
	}
	if states[EvaluationGateOwnerApproval] != EvaluationControlPending {
		out.Reasons = append(out.Reasons, fmt.Sprintf("gate %q is %q, want %q",
			EvaluationGateOwnerApproval, states[EvaluationGateOwnerApproval], EvaluationControlPending))
	}
	out.Eligible = len(out.Reasons) == 0
	return out, nil
}

// checkEvidenceMatchesStoredResults requires the evidence to name exactly the
// persisted criteria, each with identical total/passed/failed counts. A partial
// set or a drifted count is incomplete evidence, not a smaller comparison.
func checkEvidenceMatchesStoredResults(ctx context.Context, q EvaluationEligibilityQuerier, evaluationID int64, evidence []EvaluationCriterionTotal) error {
	stored, err := loadStoredCriterionTotals(ctx, q, evaluationID)
	if err != nil {
		return err
	}
	if len(stored) == 0 {
		return fmt.Errorf("%w: evaluation %d has no stored criterion results", ErrEvaluationEvidenceIncomplete, evaluationID)
	}
	byID := make(map[string]EvaluationCriterionTotal, len(evidence))
	for _, c := range evidence {
		byID[c.CriterionID] = c
	}
	var missing []string
	for id := range stored {
		if _, ok := byID[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("%w: evidence omits stored criteria %v", ErrEvaluationEvidenceIncomplete, missing)
	}
	var mismatched []string
	for _, c := range evidence {
		got, ok := stored[c.CriterionID]
		if !ok {
			mismatched = append(mismatched, c.CriterionID)
			continue
		}
		if got != c {
			mismatched = append(mismatched, c.CriterionID)
		}
	}
	if len(mismatched) > 0 {
		sort.Strings(mismatched)
		return fmt.Errorf("%w: evidence totals do not match stored results for %v", ErrEvaluationEvidenceIncomplete, mismatched)
	}
	if len(stored) != len(evidence) {
		return fmt.Errorf("%w: evidence has %d criteria, stored results have %d", ErrEvaluationEvidenceIncomplete, len(evidence), len(stored))
	}
	return nil
}

func loadStoredCriterionTotals(ctx context.Context, q EvaluationEligibilityQuerier, evaluationID int64) (map[string]EvaluationCriterionTotal, error) {
	rows, err := q.QueryContext(ctx, `SELECT criterion_id, cases_total, cases_passed, cases_failed
		FROM reporting_evaluation_results WHERE evaluation_id = $1`, evaluationID)
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation evidence: read results %d: %w", evaluationID, err)
	}
	defer rows.Close()
	out := map[string]EvaluationCriterionTotal{}
	for rows.Next() {
		var c EvaluationCriterionTotal
		if err := rows.Scan(&c.CriterionID, &c.CasesTotal, &c.CasesPassed, &c.CasesFailed); err != nil {
			return nil, fmt.Errorf("reporting evaluation evidence: scan result %d: %w", evaluationID, err)
		}
		out[c.CriterionID] = c
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reporting evaluation evidence: read results %d: %w", evaluationID, err)
	}
	return out, nil
}

// decodeEvaluationEvidence is strict: unknown fields, trailing documents and
// missing required fields are rejected rather than silently zeroed.
func decodeEvaluationEvidence(payload []byte) (EvaluationEvidence, error) {
	var ev EvaluationEvidence
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		return ev, fmt.Errorf("decode: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ev, fmt.Errorf("decode: trailing data after evidence document")
	}
	return ev, nil
}

// LoadEvaluationEvidenceQuery reads and validates the evidence document using
// any shared query surface (for example the proposal decision transaction).
// It returns the same fail-closed errors as GetEvaluationEvidence.
func LoadEvaluationEvidenceQuery(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, companyID, evaluationID int64) (*EvaluationEvidence, error) {
	if q == nil || companyID <= 0 || evaluationID <= 0 {
		return nil, nil
	}
	var payload []byte
	err := q.QueryRowContext(ctx, `SELECT gate_evidence FROM reporting_evaluations
		WHERE id = $1 AND company_id = $2`, evaluationID, companyID).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting evaluation evidence: read evaluation %d: %w", evaluationID, err)
	}
	if payload == nil {
		return nil, nil
	}
	ev, err := decodeEvaluationEvidence(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: stored evidence for evaluation %d: %v", ErrEvaluationEvidenceIncomplete, evaluationID, err)
	}
	if err := ValidateEvaluationEvidence(ev); err != nil {
		return nil, fmt.Errorf("%w: stored evidence for evaluation %d", err, evaluationID)
	}
	return &ev, nil
}
