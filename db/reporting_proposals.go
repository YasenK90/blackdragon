package db

// Reporting proposals and owner decisions (migration 0044). Phase 6 stores
// declarative reporting proposals — company-scoped immutable JSON plus its
// digests — and the owner-only approval/rollback history.
//
// The model and its digest algorithm live in
// internal/reportlearning/proposal.go. This package must NOT import it:
// reportlearning already imports db, so the storage layer treats the proposal
// JSON as opaque bytes and verifies a storage digest over the exact bytes it
// wrote. Semantic verification of the model digests, the persisted evaluation
// and reviewed-asset integrity is the caller's job, provided as the mandatory
// transactional eligibility callback on activation and rollback.
//
// Nothing in this file is wired to report generation. No report renderer reads
// these tables, and writing a row never activates it: status starts pending and
// the company's current pointer changes only through DecideReportingProposal.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Proposal statuses. There is deliberately no "active": the active revision is
// the current pointer, and it can only name an approved row.
const (
	ReportingProposalStatusPending  = "pending"
	ReportingProposalStatusApproved = "approved"
	ReportingProposalStatusRejected = "rejected"
)

// Owner decision actions.
const (
	ReportingProposalActionApprove  = "approve"
	ReportingProposalActionReject   = "reject"
	ReportingProposalActionRollback = "rollback"
)

// Caller kinds. Only an authenticated human session may propose or decide.
const (
	ReportingProposalCallerHuman = "human"
	ReportingProposalCallerAgent = "agent"
)

var (
	// ErrReportingProposalInvalid marks malformed input or a malformed stored row.
	ErrReportingProposalInvalid = errors.New("reporting proposal: invalid")
	// ErrReportingProposalUnauthenticated: no authenticated session caller.
	ErrReportingProposalUnauthenticated = errors.New("reporting proposal: caller is not authenticated")
	// ErrReportingProposalOwnerRequired: an agent identity cannot approve,
	// reject or roll back (and cannot write proposals at this layer either).
	ErrReportingProposalOwnerRequired = errors.New("reporting proposal: authenticated human owner required")
	// ErrReportingProposalNotFound: no such proposal in the given company.
	ErrReportingProposalNotFound = errors.New("reporting proposal: not found")
	// ErrReportingProposalCrossCompany: the referenced row belongs to another
	// company. Reads never widen scope; decisions refuse it outright.
	ErrReportingProposalCrossCompany = errors.New("reporting proposal: belongs to another company")
	// ErrReportingProposalTampered: the stored bytes no longer match their
	// digest binding, or the JSON disagrees with the persisted metadata.
	ErrReportingProposalTampered = errors.New("reporting proposal: integrity check failed")
	// ErrReportingProposalDigestMismatch: a supplied digest disagrees with the
	// JSON or with the referenced evaluation/rollback target.
	ErrReportingProposalDigestMismatch = errors.New("reporting proposal: digest mismatch")
	// ErrReportingProposalConflict: the same digest/id was stored with
	// different content.
	ErrReportingProposalConflict = errors.New("reporting proposal: conflicting content for the same identity")
	// ErrReportingProposalStalePointer: the expected current pointer did not
	// match the company's actual current revision.
	ErrReportingProposalStalePointer = errors.New("reporting proposal: stale current pointer")
	// ErrReportingProposalNotPending: only a pending proposal can be approved
	// or rejected.
	ErrReportingProposalNotPending = errors.New("reporting proposal: proposal is not pending")
	// ErrReportingProposalNotApproved: rollback can only restore a revision
	// that was already approved, never an unapproved/pending one.
	ErrReportingProposalNotApproved = errors.New("reporting proposal: proposal was never approved")
	// ErrReportingProposalRollbackUnavailable: the requested rollback target is
	// not the active revision's one-step rollback target.
	ErrReportingProposalRollbackUnavailable = errors.New("reporting proposal: rollback target is not available from the active revision")
	// ErrReportingProposalRollbackMismatch: an activation proposal is not based
	// on the revision the caller expects to be current.
	ErrReportingProposalRollbackMismatch = errors.New("reporting proposal: rollback target does not match the expected current revision")
	// ErrReportingProposalEligibilityRequired: activation and rollback require
	// a non-nil transactional eligibility callback.
	ErrReportingProposalEligibilityRequired = errors.New("reporting proposal: eligibility callback is required")
	// ErrReportingProposalEvaluationMismatch: the persisted evaluation is
	// missing, cross-company, or bound to different content.
	ErrReportingProposalEvaluationMismatch = errors.New("reporting proposal: persisted evaluation does not match the proposal")
)

var reportingProposalKinds = map[string]bool{
	"summary":                  true,
	"section_organization":     true,
	"localization":             true,
	"references":               true,
	"checklist_wording":        true,
	"remediation_presentation": true,
	"formatting":               true,
	"guidance":                 true,
}

var reportingProposalActions = map[string]bool{
	ReportingProposalActionApprove:  true,
	ReportingProposalActionReject:   true,
	ReportingProposalActionRollback: true,
}

// ReportingProposalCaller is the authenticated server-side caller. It is built
// from the request's verified session token (server.Server.approver) and the
// account id that token names, never from a request body and never from the
// proposal JSON. UserID is checked against the explicit reporting_owners
// membership inside the decision transaction.
type ReportingProposalCaller struct {
	UserID        int64
	Subject       string
	Kind          string // human | agent
	Authenticated bool
}

// requireHuman accepts only an authenticated human session. Writing a proposal
// does not require the account to be a reporting owner; deciding one does.
func (c ReportingProposalCaller) requireHuman() error {
	if !c.Authenticated || strings.TrimSpace(c.Subject) == "" {
		return ErrReportingProposalUnauthenticated
	}
	if c.Kind != ReportingProposalCallerHuman {
		return ErrReportingProposalOwnerRequired
	}
	return nil
}

// requireOwner accepts only an authenticated human session with an account id.
// The explicit company membership is rechecked transactionally with
// CheckReportingOwnerTx; an administrator or report:write operator is not an
// owner unless that company lists the account.
func (c ReportingProposalCaller) requireOwner() error {
	if err := c.requireHuman(); err != nil {
		return err
	}
	if c.UserID <= 0 {
		return ErrReportingProposalOwnerRequired
	}
	return nil
}

// ReportingProposalInput is one proposal to persist. Company audience is an
// explicit argument to SaveReportingProposal, not part of this struct, so it
// cannot be widened by a payload. The digests and references are checked
// against ProposalJSON before the row is written.
type ReportingProposalInput struct {
	ProposalJSON       []byte
	ContentDigest      string
	ProposalDigest     string
	EvaluationID       int64
	RollbackRevisionID int64
}

// ReportingProposal is one stored proposal. ProposalJSON is the exact canonical
// JSON persisted (and covered by ProposalJSONDigest). RollbackContentDigest is
// read back from that JSON; it is not an independent column.
type ReportingProposal struct {
	ID                    int64
	CompanyID             int64
	ProposalID            string
	Kind                  string
	ContentDigest         string
	ProposalDigest        string
	ProposalJSON          []byte
	ProposalJSONDigest    string
	EvaluationID          int64
	RollbackRevisionID    int64
	RollbackContentDigest string
	Status                string
	CreatedBy             string
	CreatedAt             time.Time
}

// ReportingProposalCurrent is the company's active-revision pointer.
type ReportingProposalCurrent struct {
	CompanyID      int64
	ProposalID     int64
	ProposalDigest string
	UpdatedBy      string
	UpdatedAt      time.Time
}

// ReportingProposalDecisionRequest asks the owner to approve, reject or roll
// back. ProposalID is the proposal being approved/rejected, and for rollback it
// is the previously approved revision to restore. ExpectedCurrent* must match
// the company's actual pointer at decision time (ProposalID 0 = baseline), so a
// concurrent decision fails instead of overwriting the winner.
type ReportingProposalDecisionRequest struct {
	ProposalID            int64
	Action                string
	ExpectedCurrentID     int64
	ExpectedCurrentDigest string
	Reason                string
}

// ReportingProposalEligibility is the read-only state handed to the mandatory
// callback. Proposal is the subject: the revision being activated, or the
// revision being restored by rollback. Active is the currently pointed-to
// revision (nil at baseline). The callback runs inside the decision
// transaction and may query that *sql.Tx for persisted evaluation rows and
// reviewed-asset state; it must verify the model digests with
// reportlearning.Proposal.VerifyDigests and return a non-nil error to veto.
type ReportingProposalEligibility struct {
	CompanyID int64
	Action    string
	Proposal  *ReportingProposal
	Active    *ReportingProposal
	Current   *ReportingProposalCurrent
}

// ReportingProposalEligibilityCheck is transactional and mandatory for
// activation and rollback. A nil callback is refused before any write.
type ReportingProposalEligibilityCheck func(ctx context.Context, tx *sql.Tx, check ReportingProposalEligibility) error

// ReportingProposalDecision is one append-only owner decision audit row.
type ReportingProposalDecision struct {
	ID                    int64
	CompanyID             int64
	ProposalID            int64
	Action                string
	DecidedBy             string
	Reason                string
	ExpectedCurrentID     int64
	ExpectedCurrentDigest string
	PreviousCurrentID     int64
	ResultingCurrentID    int64
	ProposalDigest        string
	CreatedAt             time.Time
}

// reportingProposalJSON is the subset of the model's JSON the storage layer
// needs to cross-check its columns. Everything else is opaque declarative
// content. Ownership/approval claims are deliberately not parsed.
type reportingProposalJSON struct {
	ID             string `json:"id"`
	CompanyID      int64  `json:"company_id"`
	Kind           string `json:"kind"`
	ContentDigest  string `json:"content_digest"`
	ProposalDigest string `json:"proposal_digest"`
	Evaluation     struct {
		EvaluationID  int64  `json:"evaluation_id"`
		ContentDigest string `json:"content_digest"`
	} `json:"evaluation"`
	RollbackTarget struct {
		RevisionID    int64  `json:"revision_id"`
		ContentDigest string `json:"content_digest"`
		ReleaseRef    string `json:"release_ref"`
	} `json:"rollback_target"`
}

func validReportingProposalDigest(s string) bool {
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

func reportingProposalJSONDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func parseReportingProposalJSON(raw []byte) (*reportingProposalJSON, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty proposal JSON", ErrReportingProposalInvalid)
	}
	var env reportingProposalJSON
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%w: proposal JSON: %v", ErrReportingProposalInvalid, err)
	}
	if env.CompanyID <= 0 {
		return nil, fmt.Errorf("%w: proposal company_id must be positive", ErrReportingProposalInvalid)
	}
	if !reportingProposalKinds[env.Kind] {
		return nil, fmt.Errorf("%w: unknown proposal kind %q", ErrReportingProposalInvalid, env.Kind)
	}
	if !validReportingProposalDigest(env.ContentDigest) {
		return nil, fmt.Errorf("%w: content_digest must be 64 lowercase hex characters", ErrReportingProposalInvalid)
	}
	if !validReportingProposalDigest(env.ProposalDigest) {
		return nil, fmt.Errorf("%w: proposal_digest must be 64 lowercase hex characters", ErrReportingProposalInvalid)
	}
	if env.Evaluation.EvaluationID <= 0 {
		return nil, fmt.Errorf("%w: evaluation_id must be positive", ErrReportingProposalInvalid)
	}
	if env.Evaluation.ContentDigest != env.ContentDigest {
		return nil, fmt.Errorf("%w: evaluation content digest does not match proposal content", ErrReportingProposalDigestMismatch)
	}
	if env.RollbackTarget.RevisionID < 0 {
		return nil, fmt.Errorf("%w: rollback revision_id must not be negative", ErrReportingProposalInvalid)
	}
	if !validReportingProposalDigest(env.RollbackTarget.ContentDigest) {
		return nil, fmt.Errorf("%w: rollback content_digest must be 64 lowercase hex characters", ErrReportingProposalInvalid)
	}
	if env.RollbackTarget.RevisionID == 0 && strings.TrimSpace(env.RollbackTarget.ReleaseRef) == "" {
		return nil, fmt.Errorf("%w: baseline rollback target requires a release_ref", ErrReportingProposalInvalid)
	}
	return &env, nil
}

// verifyReportingProposal re-checks the exact-bytes digest and every metadata
// field the storage layer persisted. It cannot recompute the model's
// ContentDigest/ProposalDigest without importing reportlearning; that check is
// the eligibility callback's job at activation/rollback time.
func (p *ReportingProposal) verify() error {
	if p == nil {
		return fmt.Errorf("%w: nil proposal", ErrReportingProposalInvalid)
	}
	if got := reportingProposalJSONDigest(p.ProposalJSON); got != p.ProposalJSONDigest {
		return fmt.Errorf("%w: proposal %d JSON digest is %s, stored %s", ErrReportingProposalTampered, p.ID, got, p.ProposalJSONDigest)
	}
	env, err := parseReportingProposalJSON(p.ProposalJSON)
	if err != nil {
		return fmt.Errorf("%w: proposal %d: %v", ErrReportingProposalTampered, p.ID, err)
	}
	if env.CompanyID != p.CompanyID {
		return fmt.Errorf("%w: proposal %d JSON company %d, stored %d", ErrReportingProposalTampered, p.ID, env.CompanyID, p.CompanyID)
	}
	if env.ID != p.ProposalID || env.Kind != p.Kind ||
		env.ContentDigest != p.ContentDigest || env.ProposalDigest != p.ProposalDigest ||
		env.Evaluation.EvaluationID != p.EvaluationID ||
		env.RollbackTarget.RevisionID != p.RollbackRevisionID {
		return fmt.Errorf("%w: proposal %d JSON metadata disagrees with stored row", ErrReportingProposalTampered, p.ID)
	}
	p.RollbackContentDigest = env.RollbackTarget.ContentDigest
	return nil
}

type reportingProposalQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const reportingProposalColumns = `id, company_id, proposal_id, kind, content_digest, proposal_digest,
	proposal_json, proposal_json_digest, evaluation_id, rollback_revision_id, status, created_by, created_at`

func scanReportingProposal(sc interface{ Scan(...any) error }) (*ReportingProposal, error) {
	var p ReportingProposal
	var proposalJSON string
	if err := sc.Scan(&p.ID, &p.CompanyID, &p.ProposalID, &p.Kind, &p.ContentDigest, &p.ProposalDigest,
		&proposalJSON, &p.ProposalJSONDigest, &p.EvaluationID, &p.RollbackRevisionID,
		&p.Status, &p.CreatedBy, &p.CreatedAt); err != nil {
		return nil, err
	}
	p.ProposalJSON = []byte(proposalJSON)
	if err := p.verify(); err != nil {
		return nil, err
	}
	return &p, nil
}

// loadReportingProposal loads one proposal scoped to companyID. A row that
// exists only in another company is reported as ErrReportingProposalCrossCompany
// rather than hidden as not-found, so a decision cannot accidentally cross an
// audience boundary. A missing id returns nil, nil.
func loadReportingProposal(ctx context.Context, q reportingProposalQueryer, companyID, id int64, forUpdate bool) (*ReportingProposal, error) {
	if companyID <= 0 || id <= 0 {
		return nil, fmt.Errorf("%w: company and proposal ids must be positive", ErrReportingProposalInvalid)
	}
	query := `SELECT ` + reportingProposalColumns + ` FROM reporting_proposals WHERE id=$1 AND company_id=$2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	p, err := scanReportingProposal(q.QueryRowContext(ctx, query, id, companyID))
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var otherCompany int64
	switch err := q.QueryRowContext(ctx, `SELECT company_id FROM reporting_proposals WHERE id=$1`, id).Scan(&otherCompany); {
	case err == nil:
		return nil, fmt.Errorf("%w: proposal %d", ErrReportingProposalCrossCompany, id)
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	default:
		return nil, err
	}
}

func loadReportingProposalCurrent(ctx context.Context, q reportingProposalQueryer, companyID int64, forUpdate bool) (*ReportingProposalCurrent, error) {
	query := `SELECT company_id, proposal_id, proposal_digest, updated_by, updated_at
		FROM reporting_proposal_current WHERE company_id=$1`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	var c ReportingProposalCurrent
	err := q.QueryRowContext(ctx, query, companyID).Scan(&c.CompanyID, &c.ProposalID, &c.ProposalDigest, &c.UpdatedBy, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// checkReportingProposalEvaluation verifies the persisted evaluation link at
// activation/rollback time: same company, same content digest. The callback
// still owns the full rubric/gate/calibration check.
func checkReportingProposalEvaluation(ctx context.Context, q reportingProposalQueryer, p *ReportingProposal) error {
	var companyID int64
	var contentDigest string
	err := q.QueryRowContext(ctx, `SELECT company_id, content_digest FROM reporting_evaluations WHERE id=$1`,
		p.EvaluationID).Scan(&companyID, &contentDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: evaluation %d does not exist", ErrReportingProposalEvaluationMismatch, p.EvaluationID)
	}
	if err != nil {
		return err
	}
	if companyID != p.CompanyID {
		return fmt.Errorf("%w: evaluation %d belongs to company %d", ErrReportingProposalCrossCompany, p.EvaluationID, companyID)
	}
	if contentDigest != p.ContentDigest {
		// Phase 8 corpus evaluations carry their candidate output digest as
		// content_digest; the frozen draft digest lives on the evaluation run
		// that links this evaluation as its candidate side. The server still
		// re-checks eligibility, draft bytes and pairing inside the decision
		// transaction; storage only refuses evaluations with no matching run.
		var runMatch int
		runErr := q.QueryRowContext(ctx, `SELECT 1 FROM reporting_evaluation_runs
			WHERE company_id=$1 AND candidate_evaluation_id=$2 AND content_digest=$3
			  AND status IN ('scored','blocked','unavailable')
			LIMIT 1`, p.CompanyID, p.EvaluationID, p.ContentDigest).Scan(&runMatch)
		if errors.Is(runErr, sql.ErrNoRows) {
			return fmt.Errorf("%w: evaluation %d content digest differs from proposal", ErrReportingProposalEvaluationMismatch, p.EvaluationID)
		}
		if runErr != nil {
			return runErr
		}
	}
	return nil
}

// SaveReportingProposal persists one immutable, company-scoped proposal.
// companyID is the explicit audience and must equal the JSON company_id.
// Identical content is idempotent (the existing row is returned); the same
// digest/id with different content is refused.
func (d *DB) SaveReportingProposal(ctx context.Context, companyID int64, caller ReportingProposalCaller, in ReportingProposalInput) (*ReportingProposal, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingProposalInvalid)
	}
	if err := caller.requireHuman(); err != nil {
		return nil, err
	}
	if len(in.ProposalJSON) == 0 || len(in.ProposalJSON) > 4<<20 {
		return nil, fmt.Errorf("%w: proposal JSON size is invalid", ErrReportingProposalInvalid)
	}
	if !validReportingProposalDigest(in.ContentDigest) || !validReportingProposalDigest(in.ProposalDigest) {
		return nil, fmt.Errorf("%w: digests must be 64 lowercase hex characters", ErrReportingProposalInvalid)
	}
	if in.EvaluationID <= 0 {
		return nil, fmt.Errorf("%w: evaluation id must be positive", ErrReportingProposalInvalid)
	}
	if in.RollbackRevisionID < 0 {
		return nil, fmt.Errorf("%w: rollback revision id must not be negative", ErrReportingProposalInvalid)
	}

	env, err := parseReportingProposalJSON(in.ProposalJSON)
	if err != nil {
		return nil, err
	}
	if env.CompanyID != companyID {
		return nil, fmt.Errorf("%w: JSON company %d, requested %d", ErrReportingProposalCrossCompany, env.CompanyID, companyID)
	}
	if env.ContentDigest != in.ContentDigest || env.ProposalDigest != in.ProposalDigest {
		return nil, fmt.Errorf("%w: supplied digests disagree with proposal JSON", ErrReportingProposalDigestMismatch)
	}
	if env.Evaluation.EvaluationID != in.EvaluationID {
		return nil, fmt.Errorf("%w: supplied evaluation id disagrees with proposal JSON", ErrReportingProposalDigestMismatch)
	}
	if env.RollbackTarget.RevisionID != in.RollbackRevisionID {
		return nil, fmt.Errorf("%w: supplied rollback revision disagrees with proposal JSON", ErrReportingProposalDigestMismatch)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to do if the commit succeeded

	// The persisted evaluation must exist and belong to this audience. Its
	// semantic validity (calibration, gates, criteria) is rechecked by the
	// mandatory callback at decision time.
	if err := checkReportingProposalEvaluation(ctx, tx, &ReportingProposal{
		CompanyID: companyID, EvaluationID: in.EvaluationID, ContentDigest: in.ContentDigest,
	}); err != nil {
		return nil, err
	}

	// A rollback target is a previously approved revision in the same company,
	// and its content digest must be the one bound into this proposal.
	if in.RollbackRevisionID > 0 {
		target, err := loadReportingProposal(ctx, tx, companyID, in.RollbackRevisionID, false)
		if err != nil {
			return nil, err
		}
		if target == nil {
			return nil, fmt.Errorf("%w: rollback target %d", ErrReportingProposalNotFound, in.RollbackRevisionID)
		}
		if target.Status != ReportingProposalStatusApproved {
			return nil, fmt.Errorf("%w: rollback target %d has status %q", ErrReportingProposalNotApproved, target.ID, target.Status)
		}
		if target.ContentDigest != env.RollbackTarget.ContentDigest {
			return nil, fmt.Errorf("%w: rollback target %d content digest", ErrReportingProposalDigestMismatch, target.ID)
		}
	}

	rawDigest := reportingProposalJSONDigest(in.ProposalJSON)
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO reporting_proposals
		(company_id, proposal_id, kind, content_digest, proposal_digest, proposal_json,
		 proposal_json_digest, evaluation_id, rollback_revision_id, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT DO NOTHING
		RETURNING id`,
		companyID, env.ID, env.Kind, env.ContentDigest, env.ProposalDigest, string(in.ProposalJSON),
		rawDigest, in.EvaluationID, in.RollbackRevisionID, caller.Subject).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		// Idempotent re-save, or a conflicting row. Compare every persisted
		// field; identical input returns the existing row.
		existing, loadErr := loadReportingProposalByDigest(ctx, tx, companyID, env.ProposalDigest)
		if loadErr != nil {
			return nil, loadErr
		}
		if existing == nil {
			existing, loadErr = loadReportingProposalByProposalID(ctx, tx, companyID, env.ID)
			if loadErr != nil {
				return nil, loadErr
			}
		}
		if existing == nil {
			return nil, fmt.Errorf("%w: proposal digest %s", ErrReportingProposalConflict, env.ProposalDigest)
		}
		if string(existing.ProposalJSON) != string(in.ProposalJSON) ||
			existing.ContentDigest != env.ContentDigest ||
			existing.ProposalJSONDigest != rawDigest ||
			existing.EvaluationID != in.EvaluationID ||
			existing.RollbackRevisionID != in.RollbackRevisionID {
			return nil, fmt.Errorf("%w: proposal %d", ErrReportingProposalConflict, existing.ID)
		}
		return existing, tx.Commit()
	}
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: save proposal: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetReportingProposal(ctx, companyID, id)
}

func loadReportingProposalByDigest(ctx context.Context, q reportingProposalQueryer, companyID int64, digest string) (*ReportingProposal, error) {
	p, err := scanReportingProposal(q.QueryRowContext(ctx, `SELECT `+reportingProposalColumns+`
		FROM reporting_proposals WHERE company_id=$1 AND proposal_digest=$2`, companyID, digest))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func loadReportingProposalByProposalID(ctx context.Context, q reportingProposalQueryer, companyID int64, proposalID string) (*ReportingProposal, error) {
	if proposalID == "" {
		return nil, nil
	}
	p, err := scanReportingProposal(q.QueryRowContext(ctx, `SELECT `+reportingProposalColumns+`
		FROM reporting_proposals WHERE company_id=$1 AND proposal_id=$2`, companyID, proposalID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

// GetReportingProposal returns one company-scoped proposal, nil when it does not
// exist in this company. A row in another company is ErrReportingProposalCrossCompany.
func (d *DB) GetReportingProposal(ctx context.Context, companyID, proposalID int64) (*ReportingProposal, error) {
	return loadReportingProposal(ctx, d, companyID, proposalID, false)
}

// ListReportingProposals returns one company's proposals, newest first. Every
// row is integrity-checked; a tampered row fails the whole read rather than
// being silently returned.
func (d *DB) ListReportingProposals(ctx context.Context, companyID int64) ([]*ReportingProposal, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingProposalInvalid)
	}
	rows, err := d.QueryContext(ctx, `SELECT `+reportingProposalColumns+`
		FROM reporting_proposals WHERE company_id=$1 ORDER BY created_at DESC, id DESC`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ReportingProposal{}
	for rows.Next() {
		p, err := scanReportingProposal(rows)
		if err != nil {
			return out, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CurrentReportingProposal returns the company's active revision, or nil when
// the company is at baseline. The pointer and the row it names are both
// integrity-checked; a mismatch fails rather than returning a stale revision.
func (d *DB) CurrentReportingProposal(ctx context.Context, companyID int64) (*ReportingProposal, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingProposalInvalid)
	}
	cur, err := loadReportingProposalCurrent(ctx, d, companyID, false)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, nil
	}
	p, err := loadReportingProposal(ctx, d, companyID, cur.ProposalID, false)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("%w: current pointer names missing proposal %d", ErrReportingProposalTampered, cur.ProposalID)
	}
	if p.Status != ReportingProposalStatusApproved {
		return nil, fmt.Errorf("%w: current pointer names %s proposal %d", ErrReportingProposalTampered, p.Status, p.ID)
	}
	if p.ProposalDigest != cur.ProposalDigest {
		return nil, fmt.Errorf("%w: current pointer digest does not match proposal %d", ErrReportingProposalTampered, p.ID)
	}
	return p, nil
}

// DecideReportingProposal applies one owner decision atomically: eligibility
// check, status transition, company current-pointer update and append-only
// decision audit all commit together or not at all.
//
//   - approve: the pending proposal must be based on the expected current
//     revision (its rollback target), pass the callback, then becomes approved
//     and the pointer moves to it.
//   - reject: the pending proposal becomes rejected; the pointer does not move.
//   - rollback: the target must be the active revision's one-step rollback
//     target, already approved, pass the callback, and the pointer moves back
//     to it. A never-approved target is refused.
//
// The callback is mandatory for approve and rollback and runs inside the
// transaction.
func (d *DB) DecideReportingProposal(ctx context.Context, companyID int64, caller ReportingProposalCaller, req ReportingProposalDecisionRequest, eligibility ReportingProposalEligibilityCheck) (*ReportingProposalDecision, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingProposalInvalid)
	}
	if err := caller.requireOwner(); err != nil {
		return nil, err
	}
	if req.ProposalID <= 0 {
		return nil, fmt.Errorf("%w: proposal id must be positive", ErrReportingProposalInvalid)
	}
	if !reportingProposalActions[req.Action] {
		return nil, fmt.Errorf("%w: unknown action %q", ErrReportingProposalInvalid, req.Action)
	}
	if req.ExpectedCurrentID < 0 {
		return nil, fmt.Errorf("%w: expected current id must not be negative", ErrReportingProposalInvalid)
	}
	if req.ExpectedCurrentID == 0 {
		if strings.TrimSpace(req.ExpectedCurrentDigest) != "" {
			return nil, fmt.Errorf("%w: expected current digest set without an id", ErrReportingProposalInvalid)
		}
	} else if !validReportingProposalDigest(req.ExpectedCurrentDigest) {
		return nil, fmt.Errorf("%w: expected current digest must be 64 lowercase hex characters", ErrReportingProposalInvalid)
	}
	needsEligibility := req.Action == ReportingProposalActionApprove || req.Action == ReportingProposalActionRollback
	if needsEligibility && eligibility == nil {
		return nil, ErrReportingProposalEligibilityRequired
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to do if the commit succeeded

	// Serialize decisions per company. The pointer row lock below covers the
	// common case; this lock also covers the first activation, when no row
	// exists yet for FOR UPDATE to lock.
	lockKey := fmt.Sprintf("reporting_proposal:%d", companyID)
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, err
	}

	// Recheck the explicit company owner membership inside this transaction.
	// The request may have passed a request-time check, but a revocation or a
	// disabled account must veto the write, not race it.
	if _, err := CheckReportingOwnerTx(ctx, tx, companyID, caller.UserID); err != nil {
		return nil, err
	}

	current, err := loadReportingProposalCurrent(ctx, tx, companyID, true)
	if err != nil {
		return nil, err
	}
	expectedID := req.ExpectedCurrentID
	expectedDigest := req.ExpectedCurrentDigest
	switch {
	case current == nil && expectedID != 0:
		return nil, fmt.Errorf("%w: expected %d, company is at baseline", ErrReportingProposalStalePointer, expectedID)
	case current != nil && (current.ProposalID != expectedID || current.ProposalDigest != expectedDigest):
		return nil, fmt.Errorf("%w: expected %d/%s, actual %d/%s", ErrReportingProposalStalePointer,
			expectedID, expectedDigest, current.ProposalID, current.ProposalDigest)
	}

	subject, err := loadReportingProposal(ctx, tx, companyID, req.ProposalID, true)
	if err != nil {
		return nil, err
	}
	if subject == nil {
		return nil, fmt.Errorf("%w: proposal %d", ErrReportingProposalNotFound, req.ProposalID)
	}

	var active *ReportingProposal
	if current != nil {
		active, err = loadReportingProposal(ctx, tx, companyID, current.ProposalID, false)
		if err != nil {
			return nil, err
		}
		if active == nil {
			return nil, fmt.Errorf("%w: current pointer names missing proposal %d", ErrReportingProposalTampered, current.ProposalID)
		}
	}

	previousID := int64(0)
	if current != nil {
		previousID = current.ProposalID
	}
	resultingID := previousID

	switch req.Action {
	case ReportingProposalActionReject:
		if subject.Status != ReportingProposalStatusPending {
			return nil, fmt.Errorf("%w: proposal %d is %s", ErrReportingProposalNotPending, subject.ID, subject.Status)
		}
		res, err := tx.ExecContext(ctx, `UPDATE reporting_proposals SET status=$1 WHERE id=$2 AND status=$3`,
			ReportingProposalStatusRejected, subject.ID, ReportingProposalStatusPending)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, fmt.Errorf("%w: proposal %d", ErrReportingProposalNotPending, subject.ID)
		}

	case ReportingProposalActionApprove:
		if subject.Status != ReportingProposalStatusPending {
			return nil, fmt.Errorf("%w: proposal %d is %s", ErrReportingProposalNotPending, subject.ID, subject.Status)
		}
		if subject.RollbackRevisionID != expectedID {
			return nil, fmt.Errorf("%w: proposal is based on %d, expected current is %d",
				ErrReportingProposalRollbackMismatch, subject.RollbackRevisionID, expectedID)
		}
		if subject.RollbackRevisionID > 0 {
			target, err := loadReportingProposal(ctx, tx, companyID, subject.RollbackRevisionID, false)
			if err != nil {
				return nil, err
			}
			if target == nil {
				return nil, fmt.Errorf("%w: rollback target %d", ErrReportingProposalNotFound, subject.RollbackRevisionID)
			}
			if target.Status != ReportingProposalStatusApproved {
				return nil, fmt.Errorf("%w: rollback target %d is %s", ErrReportingProposalNotApproved, target.ID, target.Status)
			}
			if target.ContentDigest != subject.RollbackContentDigest {
				return nil, fmt.Errorf("%w: rollback target %d content", ErrReportingProposalDigestMismatch, target.ID)
			}
		}
		if err := checkReportingProposalEvaluation(ctx, tx, subject); err != nil {
			return nil, err
		}
		if err := eligibility(ctx, tx, ReportingProposalEligibility{
			CompanyID: companyID, Action: req.Action, Proposal: subject, Active: active, Current: current,
		}); err != nil {
			return nil, err
		}
		res, err := tx.ExecContext(ctx, `UPDATE reporting_proposals SET status=$1 WHERE id=$2 AND status=$3`,
			ReportingProposalStatusApproved, subject.ID, ReportingProposalStatusPending)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, fmt.Errorf("%w: proposal %d", ErrReportingProposalNotPending, subject.ID)
		}
		if err := moveReportingProposalCurrent(ctx, tx, companyID, expectedID, expectedDigest, subject, caller.Subject); err != nil {
			return nil, err
		}
		if err := ClearReportingRestoreStateTx(ctx, tx, companyID); err != nil {
			return nil, err
		}
		resultingID = subject.ID

	case ReportingProposalActionRollback:
		if subject.Status != ReportingProposalStatusApproved {
			return nil, fmt.Errorf("%w: proposal %d is %s", ErrReportingProposalNotApproved, subject.ID, subject.Status)
		}
		if current == nil {
			return nil, fmt.Errorf("%w: no active revision to roll back", ErrReportingProposalRollbackUnavailable)
		}
		if active.RollbackRevisionID != subject.ID {
			return nil, fmt.Errorf("%w: active revision %d rolls back to %d, not %d",
				ErrReportingProposalRollbackUnavailable, active.ID, active.RollbackRevisionID, subject.ID)
		}
		if active.RollbackContentDigest != subject.ContentDigest {
			return nil, fmt.Errorf("%w: active revision %d rollback digest does not match %d",
				ErrReportingProposalDigestMismatch, active.ID, subject.ID)
		}
		if err := checkReportingProposalEvaluation(ctx, tx, subject); err != nil {
			return nil, err
		}
		if err := eligibility(ctx, tx, ReportingProposalEligibility{
			CompanyID: companyID, Action: req.Action, Proposal: subject, Active: active, Current: current,
		}); err != nil {
			return nil, err
		}
		if err := moveReportingProposalCurrent(ctx, tx, companyID, expectedID, expectedDigest, subject, caller.Subject); err != nil {
			return nil, err
		}
		// If the restored revision has a retained asset bundle, remember the
		// explicit restore so generation uses that verified bundle even when
		// local skill files have drifted. Legacy revisions without a bundle keep
		// the Phase 6 rollback behavior.
		var bundleID int64
		berr := tx.QueryRowContext(ctx, `SELECT pb.bundle_id FROM reporting_proposal_bundles pb
			JOIN reporting_asset_bundles b ON b.id=pb.bundle_id
			WHERE pb.proposal_id=$1 AND b.company_id=$2`, subject.ID, companyID).Scan(&bundleID)
		if berr == nil {
			if err := SetReportingRestoreStateTx(ctx, tx, companyID, bundleID, subject.ID, caller.Subject); err != nil {
				return nil, err
			}
		} else if !errors.Is(berr, sql.ErrNoRows) {
			return nil, berr
		}
		resultingID = subject.ID
	}

	dec := &ReportingProposalDecision{
		CompanyID:             companyID,
		ProposalID:            subject.ID,
		Action:                req.Action,
		DecidedBy:             caller.Subject,
		Reason:                strings.TrimSpace(req.Reason),
		ExpectedCurrentID:     expectedID,
		ExpectedCurrentDigest: expectedDigest,
		PreviousCurrentID:     previousID,
		ResultingCurrentID:    resultingID,
		ProposalDigest:        subject.ProposalDigest,
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO reporting_proposal_decisions
		(company_id, proposal_id, action, decided_by, reason, expected_current_id,
		 expected_current_digest, previous_current_id, resulting_current_id, proposal_digest)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING id, created_at`,
		dec.CompanyID, dec.ProposalID, dec.Action, dec.DecidedBy, dec.Reason, dec.ExpectedCurrentID,
		dec.ExpectedCurrentDigest, dec.PreviousCurrentID, dec.ResultingCurrentID, dec.ProposalDigest).
		Scan(&dec.ID, &dec.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: record decision: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return dec, nil
}

// ReportingBaselineEligibilityCheck is the transactional callback required to
// restore the retained initial baseline. It runs inside the rollback lock with
// the active revision and current pointer and must verify the active proposal,
// current rubric and the retained baseline bundle.
type ReportingBaselineEligibilityCheck func(ctx context.Context, tx *sql.Tx, active *ReportingProposal, current *ReportingProposalCurrent) error

// ReportingBaselineDecision is the append-only audit of restoring the retained
// initial baseline (there is no target proposal row).
type ReportingBaselineDecision struct {
	ID                     int64
	CompanyID              int64
	PreviousProposalID     int64
	PreviousProposalDigest string
	BaselineBundleID       int64
	BaselineBundleDigest   string
	DecidedBy              string
	Reason                 string
	ExpectedCurrentID      int64
	ExpectedCurrentDigest  string
	CreatedAt              time.Time
}

// RollbackReportingProposalToBaseline atomically restores the retained initial
// baseline: the active revision must have been based on baseline (rollback
// target 0), the current pointer must match the expected id/digest, the callback
// must verify the retained baseline bundle, and the pointer removal, restore
// state and baseline decision commit together.
func (d *DB) RollbackReportingProposalToBaseline(ctx context.Context, companyID int64, caller ReportingProposalCaller, req ReportingProposalDecisionRequest, eligibility ReportingBaselineEligibilityCheck) (*ReportingBaselineDecision, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingProposalInvalid)
	}
	if err := caller.requireOwner(); err != nil {
		return nil, err
	}
	if req.ExpectedCurrentID <= 0 || !validReportingProposalDigest(req.ExpectedCurrentDigest) {
		return nil, fmt.Errorf("%w: expected current id and digest are required", ErrReportingProposalInvalid)
	}
	if eligibility == nil {
		return nil, ErrReportingProposalEligibilityRequired
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	lockKey := fmt.Sprintf("reporting_proposal:%d", companyID)
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, err
	}
	if _, err := CheckReportingOwnerTx(ctx, tx, companyID, caller.UserID); err != nil {
		return nil, err
	}
	current, err := loadReportingProposalCurrent(ctx, tx, companyID, true)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("%w: company %d is already at baseline", ErrReportingProposalRollbackUnavailable, companyID)
	}
	if current.ProposalID != req.ExpectedCurrentID || current.ProposalDigest != req.ExpectedCurrentDigest {
		return nil, fmt.Errorf("%w: expected %d/%s, actual %d/%s", ErrReportingProposalStalePointer,
			req.ExpectedCurrentID, req.ExpectedCurrentDigest, current.ProposalID, current.ProposalDigest)
	}
	active, err := loadReportingProposal(ctx, tx, companyID, current.ProposalID, true)
	if err != nil {
		return nil, err
	}
	if active == nil {
		return nil, fmt.Errorf("%w: current pointer names missing proposal %d", ErrReportingProposalTampered, current.ProposalID)
	}
	if active.Status != ReportingProposalStatusApproved {
		return nil, fmt.Errorf("%w: active proposal %d is %s", ErrReportingProposalNotApproved, active.ID, active.Status)
	}
	if active.RollbackRevisionID != 0 {
		return nil, fmt.Errorf("%w: active revision %d rolls back to %d, not baseline",
			ErrReportingProposalRollbackUnavailable, active.ID, active.RollbackRevisionID)
	}
	if err := eligibility(ctx, tx, active, current); err != nil {
		return nil, err
	}
	baseline, err := LoadReportingBaselineBundle(ctx, tx, companyID)
	if err != nil {
		return nil, err
	}
	if baseline == nil {
		return nil, fmt.Errorf("%w: retained baseline bundle is missing", ErrReportingAssetIntegrity)
	}
	if baseline.Manifest.Kind != ReportingAssetKindBaseline || baseline.CompanyID != companyID {
		return nil, fmt.Errorf("%w: baseline bundle %d is not a baseline for company %d", ErrReportingAssetIntegrity, baseline.ID, companyID)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM reporting_proposal_current
		WHERE company_id=$1 AND proposal_id=$2 AND proposal_digest=$3`,
		companyID, current.ProposalID, current.ProposalDigest)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, fmt.Errorf("%w: company %d pointer changed concurrently", ErrReportingProposalStalePointer, companyID)
	}
	if err := SetReportingRestoreStateTx(ctx, tx, companyID, baseline.ID, 0, caller.Subject); err != nil {
		return nil, err
	}
	dec := &ReportingBaselineDecision{
		CompanyID: companyID, PreviousProposalID: active.ID, PreviousProposalDigest: active.ProposalDigest,
		BaselineBundleID: baseline.ID, BaselineBundleDigest: baseline.ManifestDigest,
		DecidedBy: caller.Subject, Reason: strings.TrimSpace(req.Reason),
		ExpectedCurrentID: req.ExpectedCurrentID, ExpectedCurrentDigest: req.ExpectedCurrentDigest,
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO reporting_baseline_restore_decisions
		(company_id, previous_proposal_id, previous_proposal_digest, baseline_bundle_id,
		 decided_by, reason, expected_current_id, expected_current_digest)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING id, created_at`,
		dec.CompanyID, dec.PreviousProposalID, dec.PreviousProposalDigest, dec.BaselineBundleID,
		dec.DecidedBy, dec.Reason, dec.ExpectedCurrentID, dec.ExpectedCurrentDigest).
		Scan(&dec.ID, &dec.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: record baseline restore: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return dec, nil
}

// moveReportingProposalCurrent writes the pointer only if it still matches the
// expected state. A mismatch is a stale-pointer failure, so a concurrent
// decision can never be silently overwritten.
func moveReportingProposalCurrent(ctx context.Context, tx *sql.Tx, companyID, expectedID int64, expectedDigest string, target *ReportingProposal, actor string) error {
	if expectedID == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO reporting_proposal_current
			(company_id, proposal_id, proposal_digest, updated_by)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (company_id) DO NOTHING`,
			companyID, target.ID, target.ProposalDigest, actor)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fmt.Errorf("%w: company %d gained a current revision concurrently", ErrReportingProposalStalePointer, companyID)
		}
		return nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE reporting_proposal_current
		SET proposal_id=$3, proposal_digest=$4, updated_by=$5, updated_at=now()
		WHERE company_id=$1 AND proposal_id=$2 AND proposal_digest=$6`,
		companyID, expectedID, target.ID, target.ProposalDigest, actor, expectedDigest)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("%w: company %d pointer changed concurrently", ErrReportingProposalStalePointer, companyID)
	}
	return nil
}
