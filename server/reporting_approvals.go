package server

// Reporting proposals and owner approval (Phase 6 of
// docs/hermes-inspired-self-improvement-plan.md §§ 9, 13).
//
// This is the HTTP surface over db/reporting_proposals.go and
// internal/reportlearning/proposal.go. Every route is company-scoped by the
// explicit ?company_id= audience and gated by AuthorizeReportingOwner, not by
// RBAC: a token must be a verified named human session whose account the
// company's reporting_owners row names. The legacy shared login, agent
// identities and ordinary report:read/report:write operators are denied even
// when RBAC enforcement is off.
//
// Trust rules:
//   - the proposal body is declarative only; its company comes from the
//     authorized request, never from the payload;
//   - the evaluation reference (digest, rubric, identities, calibration,
//     status, hard gates) is re-derived from the persisted evaluation, never
//     accepted from the client;
//   - rollback and parent revisions are loaded and checked, so an unknown,
//     unapproved or cross-company target is rejected;
//   - every supporting feedback id is resolved against the persisted feedback
//     row, its snapshot and the task's single operator-approved company, so
//     missing, withdrawn, invalid or cross-company support vetoes activation
//     (the reviewer's free text is never read back into an error);
//   - ContentDigest/ProposalDigest are recomputed from the canonical model, so
//     a client cannot assert its own digest binding;
//   - on approve/rollback the same checks run again inside the decision
//     transaction (verifyReportingProposal + CheckReportingOwnerTx), together
//     with the exact expected current pointer, persisted evaluation and
//     proposal/asset digests;
//   - a missing or withdrawn evaluation (no evidence, failed gate, stale
//     status) vetoes activation instead of being treated as "not yet".
//
// Nothing here is wired to report generation. No route returns learned
// guidance to a renderer; approving a row only moves the Phase 6 pointer.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/server/perm"
)

const (
	// maxReportingProposalBody matches the storage layer's 4 MiB proposal JSON
	// ceiling so a body that passes HTTP cannot then fail persistence.
	maxReportingProposalBody = 4 << 20
	// maxReportingProposalID bounds the informational model id that is stored
	// as proposal_id; it is never an authority.
	maxReportingProposalID = 256
	// maxReportingDecisionReason bounds the audit reason. The column is TEXT,
	// but a decision note is a sentence, not a document.
	maxReportingDecisionReason = 4000
)

// ErrReportingProposalNotEligible means the persisted evaluation behind a
// proposal is missing evidence, failed a gate, is blocked, or its stored
// bindings disagree with the proposal. Activation and rollback fail closed.
var ErrReportingProposalNotEligible = errors.New("reporting proposal: persisted evaluation is not eligible")

// ErrReportingProposalUnknownSource means a referenced evaluation, baseline
// evaluation, parent revision or rollback revision does not exist in this
// company. A source that cannot be verified is never treated as absent-and-safe.
var ErrReportingProposalUnknownSource = errors.New("reporting proposal: referenced source is unknown or withdrawn")

var (
	// errReportingProposalBadRequest is malformed transport input (JSON, body
	// size, id form). It maps to 400.
	errReportingProposalBadRequest = errors.New("reporting proposal: invalid request")
	// errReportingProposalRejected is a well-formed request the model refuses
	// (declarative rules, digests, unsafe content). It maps to 422.
	errReportingProposalRejected = errors.New("reporting proposal: rejected")
)

// registerReportingApprovalRoutes installs the owner-only proposal and decision
// routes. Every route carries perm.Authenticated for the session check; the
// owner membership check is done by the handler itself so it stays independent
// of RBAC.
func (s *Server) registerReportingApprovalRoutes(mux *apiMux) {
	s.handle(mux, "POST /api/reporting/proposals", perm.Authenticated, s.reportingProposalCreate)
	s.handle(mux, "GET /api/reporting/proposals", perm.Authenticated, s.reportingProposalList)
	s.handle(mux, "GET /api/reporting/proposals/{id}", perm.Authenticated, s.reportingProposalDetail)
	s.handle(mux, "POST /api/reporting/proposals/{id}/approve", perm.Authenticated,
		s.reportingProposalDecide(db.ReportingProposalActionApprove))
	s.handle(mux, "POST /api/reporting/proposals/{id}/reject", perm.Authenticated,
		s.reportingProposalDecide(db.ReportingProposalActionReject))
	s.handle(mux, "POST /api/reporting/proposals/{id}/rollback", perm.Authenticated,
		s.reportingProposalDecide(db.ReportingProposalActionRollback))
	s.handle(mux, "POST /api/reporting/rollback/baseline", perm.Authenticated, s.reportingBaselineRollback)
}

// ---------------------------------------------------------------------------
// Reusable verification (Phase 7 read checks call this directly)
// ---------------------------------------------------------------------------

// verifyReportingProposal re-derives the declarative model from the stored
// exact bytes and binds it to the persisted evaluation. It is the one check
// used both by the decision transaction and by Phase 7 before guidance is read.
//
// q must be the caller's transaction for a decision, so the evidence and the
// decision share one snapshot; *db.DB is correct for read-only diagnostics.
//
// A nil error means the proposal is structurally intact, its ContentDigest and
// ProposalDigest (which cover ReviewedAssetDigests) are correct, the persisted
// evaluation exists in the same company and is eligible, and every evaluation
// binding the proposal claims matches the persisted row. Any returned error
// vetoes activation and excludes the revision from reads.
func verifyReportingProposal(ctx context.Context, q db.EvaluationEligibilityQuerier, p *db.ReportingProposal) (*reportlearning.Proposal, error) {
	if q == nil || p == nil {
		return nil, fmt.Errorf("%w: nil querier or proposal", db.ErrReportingProposalInvalid)
	}
	// The storage layer re-checks this too, but the helper must be safe on a
	// hand-built value (for example a Phase 7 row loaded by another query).
	if got := reportingProposalBytesDigest(p.ProposalJSON); got != p.ProposalJSONDigest {
		return nil, fmt.Errorf("%w: proposal %d JSON digest is %s, stored %s",
			db.ErrReportingProposalTampered, p.ID, got, p.ProposalJSONDigest)
	}
	prop, err := decodeReportingProposalModel(p.ProposalJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: proposal %d: %v", db.ErrReportingProposalTampered, p.ID, err)
	}
	// Validate includes VerifyDigests, which recomputes both model digests over
	// the canonical content (changes, formats, locales) and the whole proposal
	// (including ReviewedAssetDigests and EvaluationRef).
	if err := prop.Validate(); err != nil {
		return nil, fmt.Errorf("%w: proposal %d: %v", db.ErrReportingProposalTampered, p.ID, err)
	}
	if prop.CompanyID != p.CompanyID || prop.ID != p.ProposalID || string(prop.Kind) != p.Kind ||
		prop.ContentDigest != p.ContentDigest || prop.ProposalDigest != p.ProposalDigest ||
		prop.Evaluation.EvaluationID != p.EvaluationID ||
		prop.RollbackTarget.RevisionID != p.RollbackRevisionID {
		return nil, fmt.Errorf("%w: proposal %d JSON metadata disagrees with the stored row",
			db.ErrReportingProposalTampered, p.ID)
	}
	if err := verifyReportingProposalEvaluation(ctx, q, p, prop); err != nil {
		return nil, err
	}
	if err := verifyReportingProposalSources(ctx, q, p, prop); err != nil {
		return nil, err
	}
	if err := (&Server{}).verifyReportingProposalAssetBundle(ctx, q, p.CompanyID, p, prop); err != nil {
		return nil, err
	}
	return prop, nil
}

// verifyReportingProposalEvaluation requires the persisted evaluation to be
// eligible and to match every binding the proposal asserts. CheckEvaluationEligibility
// is the fail-closed evidence read: missing/partial evidence is an error and a
// complete-but-failing evaluation is Eligible=false with reasons.
func verifyReportingProposalEvaluation(ctx context.Context, q db.EvaluationEligibilityQuerier, p *db.ReportingProposal, prop *reportlearning.Proposal) error {
	elig, err := db.CheckEvaluationEligibility(ctx, q, p.CompanyID, p.EvaluationID)
	if err != nil {
		return fmt.Errorf("%w: evaluation %d: %v", ErrReportingProposalNotEligible, p.EvaluationID, err)
	}
	if !elig.Eligible {
		return fmt.Errorf("%w: evaluation %d: %s", ErrReportingProposalNotEligible,
			p.EvaluationID, strings.Join(elig.Reasons, "; "))
	}
	rec, err := loadReportingEvaluationRecord(ctx, q, p.CompanyID, p.EvaluationID)
	if err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("%w: evaluation %d", ErrReportingProposalUnknownSource, p.EvaluationID)
	}
	if rec.RubricRevision != currentReportingRubricRevision() {
		return fmt.Errorf("%w: evaluation %d rubric revision is no longer current", ErrReportingProposalNotEligible, p.EvaluationID)
	}
	if err := verifyEvaluationBindsProposal(ctx, q, p.CompanyID, rec, prop); err != nil {
		return err
	}
	if rec.RubricRevision != prop.Evaluation.RubricRevision ||
		rec.SubjectIdentity != prop.Evaluation.SubjectIdentity ||
		rec.ReviewerIdentity != prop.Evaluation.ReviewerIdentity ||
		rec.Calibration != prop.Evaluation.Calibration ||
		rec.Status != prop.Evaluation.Status {
		return fmt.Errorf("%w: evaluation %d bindings disagree with the proposal",
			db.ErrReportingProposalEvaluationMismatch, p.EvaluationID)
	}
	if rec.SubjectIdentity == rec.ReviewerIdentity {
		return fmt.Errorf("%w: evaluation %d is self-reviewed", db.ErrReportingProposalEvaluationMismatch, p.EvaluationID)
	}
	if prop.Evaluation.BaselineEvalID < 0 {
		return fmt.Errorf("%w: negative baseline evaluation id", db.ErrReportingProposalEvaluationMismatch)
	}
	if prop.Evaluation.BaselineEvalID > 0 {
		if prop.Evaluation.BaselineEvalID == p.EvaluationID {
			return fmt.Errorf("%w: baseline evaluation equals candidate evaluation %d",
				db.ErrReportingProposalEvaluationMismatch, p.EvaluationID)
		}
		base, err := loadReportingEvaluationRecord(ctx, q, p.CompanyID, prop.Evaluation.BaselineEvalID)
		if err != nil {
			return err
		}
		if base == nil {
			return fmt.Errorf("%w: baseline evaluation %d", ErrReportingProposalUnknownSource, prop.Evaluation.BaselineEvalID)
		}
		baselineEligibility, checkErr := db.CheckEvaluationEligibility(ctx, q, base.CompanyID, base.ID)
		if checkErr != nil || !baselineEligibility.Eligible {
			return fmt.Errorf("%w: incomplete baseline evidence", ErrReportingProposalNotEligible)
		}
		if base.Status != db.EvaluationStatusScored || base.Calibration != db.EvaluationCalibrationPassed ||
			base.SubjectIdentity == base.ReviewerIdentity || base.RubricRevision != currentReportingRubricRevision() {
			return fmt.Errorf("%w: baseline evaluation %d is not a valid baseline",
				db.ErrReportingProposalEvaluationMismatch, prop.Evaluation.BaselineEvalID)
		}
	}
	return nil
}

// verifyReportingProposalSources checks the sources the proposal names. A
// rollback target must still be an approved revision with the exact content
// digest the proposal bound; a parent must be approved with its bound digest;
// every supporting feedback id must still resolve to a valid feedback row whose
// snapshot and task company agree with this proposal. Anything unknown,
// rejected, withdrawn or altered is a stale source.
func verifyReportingProposalSources(ctx context.Context, q db.EvaluationEligibilityQuerier, p *db.ReportingProposal, prop *reportlearning.Proposal) error {
	if prop.RollbackTarget.RevisionID > 0 {
		if prop.RollbackTarget.RevisionID == p.ID {
			return fmt.Errorf("%w: proposal %d names itself as rollback target",
				db.ErrReportingProposalRollbackMismatch, p.ID)
		}
		target, err := loadReportingProposalRow(ctx, q, p.CompanyID, prop.RollbackTarget.RevisionID)
		if err != nil {
			return err
		}
		if target == nil {
			return fmt.Errorf("%w: rollback revision %d", ErrReportingProposalUnknownSource, prop.RollbackTarget.RevisionID)
		}
		if target.Status != db.ReportingProposalStatusApproved {
			return fmt.Errorf("%w: rollback revision %d is %s",
				db.ErrReportingProposalNotApproved, target.ID, target.Status)
		}
		if target.ContentDigest != prop.RollbackTarget.ContentDigest {
			return fmt.Errorf("%w: rollback revision %d content digest disagrees with the proposal",
				db.ErrReportingProposalDigestMismatch, target.ID)
		}
	} else if strings.TrimSpace(prop.RollbackTarget.ReleaseRef) == "" {
		return fmt.Errorf("%w: baseline rollback target has no release reference", db.ErrReportingProposalInvalid)
	}
	if prop.ParentRevisionID != nil {
		parentID := *prop.ParentRevisionID
		if parentID <= 0 {
			return fmt.Errorf("%w: parent revision id must be positive", db.ErrReportingProposalInvalid)
		}
		parent, err := loadReportingProposalRow(ctx, q, p.CompanyID, parentID)
		if err != nil {
			return err
		}
		if parent == nil {
			return fmt.Errorf("%w: parent revision %d", ErrReportingProposalUnknownSource, parentID)
		}
		if parent.Status != db.ReportingProposalStatusApproved {
			return fmt.Errorf("%w: parent revision %d is %s",
				db.ErrReportingProposalNotApproved, parent.ID, parent.Status)
		}
		if parent.ContentDigest != prop.ParentDigest {
			return fmt.Errorf("%w: parent revision %d content digest disagrees with the proposal",
				db.ErrReportingProposalDigestMismatch, parent.ID)
		}
	}
	if _, err := verifyReportingProposalFeedback(ctx, q, p.CompanyID, prop.Feedback); err != nil {
		return err
	}
	return nil
}

// reportingFeedbackRow is the persisted metadata a proposal may not override:
// the snapshot the feedback was recorded against, the task that generated it,
// and the category/verdict pair that makes it valid support.
type reportingFeedbackRow struct {
	SnapshotID     int64
	TaskID         string
	Category       string
	Verdict        string
	SnapshotTaskID string
}

// loadReportingFeedbackRow reads one feedback row together with its snapshot's
// task. The reviewer's free text (reason, correction) is deliberately not
// selected: verification needs the binding, never the words.
func loadReportingFeedbackRow(ctx context.Context, q reportingProposalRowQuerier, id int64) (*reportingFeedbackRow, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: feedback id must be positive", db.ErrReportingProposalInvalid)
	}
	out := &reportingFeedbackRow{}
	err := q.QueryRowContext(ctx, `SELECT f.snapshot_id, f.task_id, f.category, f.verdict, s.task_id
		FROM report_feedback f
		JOIN report_snapshots s ON s.id = f.snapshot_id
		WHERE f.id=$1`, id).
		Scan(&out.SnapshotID, &out.TaskID, &out.Category, &out.Verdict, &out.SnapshotTaskID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: load feedback %d: %w", id, err)
	}
	return out, nil
}

// reportingFeedbackCompany resolves a task's single operator-approved company.
// It mirrors db.ReportTaskAudience: zero or several company scope rows are
// ambiguous, and only approved_by_operator rows count, so an agent or auto
// scope never widens a proposal's audience. A non-numeric task id has no
// readable scope.
func reportingFeedbackCompany(ctx context.Context, q db.EvaluationEligibilityQuerier, taskID string) (*int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(taskID), 10, 64)
	if err != nil || id <= 0 {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT company_id FROM task_scope
		WHERE task_id=$1 AND kind='company' AND company_id IS NOT NULL AND approved_by_operator=true
		ORDER BY id`, id)
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: load feedback task scope: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var companyID int64
		if err := rows.Scan(&companyID); err != nil {
			return nil, fmt.Errorf("reporting proposal: load feedback task scope: %w", err)
		}
		ids = append(ids, companyID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reporting proposal: load feedback task scope: %w", err)
	}
	if len(ids) != 1 {
		return nil, nil
	}
	return &ids[0], nil
}

// verifyReportingProposalFeedback checks every linked feedback id against the
// persisted row, its snapshot and the generating task's unambiguous
// operator-approved company. It returns the canonical links (snapshot id and
// category taken from the persisted row) so the create path can bind them
// instead of trusting the client.
//
// A missing row is a withdrawn source; a row whose snapshot/task disagree, whose
// category/verdict pair is invalid, or whose task company is missing, ambiguous
// or different from companyID is denied. Errors name only the feedback id, never
// the reviewer's text.
func verifyReportingProposalFeedback(ctx context.Context, q db.EvaluationEligibilityQuerier, companyID int64, items []reportlearning.ProposalFeedback) ([]reportlearning.ProposalFeedback, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: at least one supporting feedback id is required", errReportingProposalRejected)
	}
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", db.ErrReportingProposalInvalid)
	}
	out := make([]reportlearning.ProposalFeedback, len(items))
	copy(out, items)
	seen := make(map[int64]bool, len(items))
	for i := range out {
		item := &out[i]
		if item.ID <= 0 {
			return nil, fmt.Errorf("%w: feedback id must be positive", errReportingProposalRejected)
		}
		if seen[item.ID] {
			return nil, fmt.Errorf("%w: duplicate feedback id %d", errReportingProposalRejected, item.ID)
		}
		seen[item.ID] = true
		if item.SnapshotID < 0 {
			return nil, fmt.Errorf("%w: negative snapshot id for feedback %d", errReportingProposalRejected, item.ID)
		}
		if item.Category != "" && !db.ValidFeedbackCategory(item.Category) {
			return nil, fmt.Errorf("%w: unknown feedback category %q", errReportingProposalRejected, item.Category)
		}

		row, err := loadReportingFeedbackRow(ctx, q, item.ID)
		if err != nil {
			return nil, err
		}
		if row == nil {
			// Deleted or never existed: indistinguishable by design.
			return nil, fmt.Errorf("%w: feedback %d", ErrReportingProposalUnknownSource, item.ID)
		}
		if !db.ValidFeedbackCategory(row.Category) || !db.ValidFeedbackCategoryFor(row.Category, row.Verdict) {
			return nil, fmt.Errorf("%w: feedback %d has an invalid category/verdict", ErrReportingProposalUnknownSource, item.ID)
		}
		if strings.TrimSpace(row.TaskID) == "" || row.SnapshotTaskID != row.TaskID {
			return nil, fmt.Errorf("%w: feedback %d is not bound to one task snapshot", ErrReportingProposalUnknownSource, item.ID)
		}
		// A client-declared snapshot or category is a claim about the persisted
		// row, not an authority: it must either be absent or agree.
		if item.SnapshotID != 0 && item.SnapshotID != row.SnapshotID {
			return nil, fmt.Errorf("%w: feedback %d snapshot disagrees with the persisted record",
				db.ErrReportingProposalTampered, item.ID)
		}
		if item.Category != "" && item.Category != row.Category {
			return nil, fmt.Errorf("%w: feedback %d category disagrees with the persisted record",
				db.ErrReportingProposalTampered, item.ID)
		}
		audience, err := reportingFeedbackCompany(ctx, q, row.TaskID)
		if err != nil {
			return nil, err
		}
		if audience == nil {
			return nil, fmt.Errorf("%w: feedback %d task company is ambiguous", ErrReportingProposalUnknownSource, item.ID)
		}
		if *audience != companyID {
			// Never disclose the other company id in a request-visible error.
			return nil, fmt.Errorf("%w: feedback %d is outside this company", ErrReportingProposalUnknownSource, item.ID)
		}
		item.SnapshotID = row.SnapshotID
		item.Category = row.Category
	}
	return out, nil
}

type reportingProposalRowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// reportingProposalSourceRow is the subset of a revision that source
// verification needs.
type reportingProposalSourceRow struct {
	ID             int64
	CompanyID      int64
	Status         string
	ContentDigest  string
	ProposalDigest string
}

// loadReportingProposalRow reads only the fields source verification needs. A
// row in another company is reported as unknown rather than disclosed.
func loadReportingProposalRow(ctx context.Context, q reportingProposalRowQuerier, companyID, id int64) (*reportingProposalSourceRow, error) {
	if companyID <= 0 || id <= 0 {
		return nil, fmt.Errorf("%w: company and revision ids must be positive", db.ErrReportingProposalInvalid)
	}
	out := &reportingProposalSourceRow{}
	err := q.QueryRowContext(ctx, `SELECT id, company_id, status, content_digest, proposal_digest
		FROM reporting_proposals WHERE id=$1 AND company_id=$2`, id, companyID).
		Scan(&out.ID, &out.CompanyID, &out.Status, &out.ContentDigest, &out.ProposalDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: load revision %d: %w", id, err)
	}
	return out, nil
}

// loadReportingEvaluationRecord reads the fields the model binds but which
// CheckEvaluationEligibility does not return. It never widens company scope.
func loadReportingEvaluationRecord(ctx context.Context, q reportingProposalRowQuerier, companyID, evaluationID int64) (*db.EvaluationRecord, error) {
	if companyID <= 0 || evaluationID <= 0 {
		return nil, fmt.Errorf("%w: company and evaluation ids must be positive", db.ErrReportingProposalEvaluationMismatch)
	}
	rec := &db.EvaluationRecord{}
	err := q.QueryRowContext(ctx, `SELECT id, company_id, content_digest, rubric_revision,
		subject_identity, reviewer_identity, calibration, status
		FROM reporting_evaluations WHERE id=$1 AND company_id=$2`,
		evaluationID, companyID).Scan(&rec.ID, &rec.CompanyID, &rec.ContentDigest, &rec.RubricRevision,
		&rec.SubjectIdentity, &rec.ReviewerIdentity, &rec.Calibration, &rec.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: load evaluation %d: %w", evaluationID, err)
	}
	return rec, nil
}

func reportingProposalBytesDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// decodeReportingProposalModel is strict: a stored body must be exactly one
// JSON object with no unknown fields. The create path uses the same decoder, so
// arbitrary client JSON cannot be persisted and later reinterpreted.
func decodeReportingProposalModel(raw []byte) (*reportlearning.Proposal, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty proposal JSON", errReportingProposalBadRequest)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p reportlearning.Proposal
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("%w: %v", errReportingProposalBadRequest, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after proposal document", errReportingProposalBadRequest)
	}
	return &p, nil
}

// ---------------------------------------------------------------------------
// HTTP endpoints
// ---------------------------------------------------------------------------

// reportingProposalCreate persists one owner-authored proposal. The client
// supplies declarative changes plus the evaluation and rollback references; all
// authority-bearing fields are re-derived here.
func (s *Server) reportingProposalCreate(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	owner, ok := s.requireReportingOwner(w, r, companyID)
	if !ok {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportingProposalBody))
	if err != nil {
		writeErr(w, 400, "invalid proposal body")
		return
	}
	draft, err := decodeReportingProposalModel(raw)
	if err != nil {
		writeErr(w, 400, "invalid proposal document")
		return
	}
	if draft.CompanyID != 0 && draft.CompanyID != companyID {
		writeErr(w, 403, "proposal audience does not match the authorized company")
		return
	}
	draft.CompanyID = companyID
	if len(draft.ID) > maxReportingProposalID {
		writeErr(w, 400, "proposal id is too long")
		return
	}
	if err := s.bindReportingProposalDraft(r.Context(), companyID, draft); err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	bound, err := reportlearning.NewProposal(*draft)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	payload, err := json.Marshal(bound)
	if err != nil {
		writeErr(w, 500, "cannot encode proposal")
		return
	}
	p, err := s.m.pg.SaveReportingProposal(r.Context(), companyID, reportingOwnerCaller(owner),
		db.ReportingProposalInput{
			ProposalJSON:       payload,
			ContentDigest:      bound.ContentDigest,
			ProposalDigest:     bound.ProposalDigest,
			EvaluationID:       bound.Evaluation.EvaluationID,
			RollbackRevisionID: bound.RollbackTarget.RevisionID,
		})
	if err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	writeJSON(w, 201, reportingProposalViewOf(p, &bound))
}

// bindReportingDraftFields rewrites every authority-bearing draft field that
// does not depend on the evaluation: company-relative validation summary and
// digests, supporting feedback links, rollback target and parent revision. Both
// proposal creation and evaluation start use this one normalization so the
// frozen draft bytes are identical on both paths.
func (s *Server) bindReportingDraftFields(ctx context.Context, companyID int64, draft *reportlearning.Proposal) error {
	draft.CompanyID = companyID
	draft.ValidationSummary = nil
	draft.ContentDigest = ""
	draft.ProposalDigest = ""
	draft.ContentDigest = draft.ComputeContentDigest()

	// Supporting feedback is a link to persisted evidence, not declarative text:
	// resolve every id and bind the row's snapshot and category, so the client
	// cannot point a proposal at a missing, withdrawn or foreign record.
	feedback, err := verifyReportingProposalFeedback(ctx, s.m.pg, companyID, draft.Feedback)
	if err != nil {
		return err
	}
	draft.Feedback = feedback

	// The rollback target and parent are revisions, not client claims: load
	// them, require approval, and bind their stored content digest.
	if draft.RollbackTarget.RevisionID > 0 {
		target, err := s.m.pg.GetReportingProposal(ctx, companyID, draft.RollbackTarget.RevisionID)
		if err != nil {
			return err
		}
		if target == nil {
			return fmt.Errorf("%w: rollback revision %d", ErrReportingProposalUnknownSource, draft.RollbackTarget.RevisionID)
		}
		if target.Status != db.ReportingProposalStatusApproved {
			return fmt.Errorf("%w: rollback revision %d is %s",
				db.ErrReportingProposalNotApproved, target.ID, target.Status)
		}
		draft.RollbackTarget.ReleaseRef = ""
		draft.RollbackTarget.BundleDigest = ""
		draft.RollbackTarget.ContentDigest = target.ContentDigest
	} else if strings.TrimSpace(draft.RollbackTarget.ReleaseRef) == "" {
		return fmt.Errorf("%w: a baseline rollback target needs a release_ref", errReportingProposalRejected)
	}
	if draft.ParentRevisionID != nil {
		parent, err := s.m.pg.GetReportingProposal(ctx, companyID, *draft.ParentRevisionID)
		if err != nil {
			return err
		}
		if parent == nil {
			return fmt.Errorf("%w: parent revision %d", ErrReportingProposalUnknownSource, *draft.ParentRevisionID)
		}
		if parent.Status != db.ReportingProposalStatusApproved {
			return fmt.Errorf("%w: parent revision %d is %s",
				db.ErrReportingProposalNotApproved, parent.ID, parent.Status)
		}
		draft.ParentDigest = parent.ContentDigest
	}
	return nil
}

// bindReportingProposalDraft rewrites every authority-bearing field of a
// client-supplied proposal from persisted state. It does not trust the client's
// company, digests, evaluation status/identities, supporting feedback links,
// parent digest or rollback content digest.
func (s *Server) bindReportingProposalDraft(ctx context.Context, companyID int64, draft *reportlearning.Proposal) error {
	if draft.Evaluation.EvaluationID <= 0 {
		return fmt.Errorf("%w: an evaluation_id is required", errReportingProposalBadRequest)
	}
	if draft.Evaluation.BaselineEvalID < 0 {
		return fmt.Errorf("%w: baseline_eval_id must not be negative", errReportingProposalRejected)
	}
	if err := s.bindReportingDraftFields(ctx, companyID, draft); err != nil {
		return err
	}
	draft.Evaluation.ContentDigest = draft.ContentDigest

	elig, err := db.CheckEvaluationEligibility(ctx, s.m.pg, companyID, draft.Evaluation.EvaluationID)
	if err != nil {
		return fmt.Errorf("%w: evaluation %d: %v", ErrReportingProposalNotEligible, draft.Evaluation.EvaluationID, err)
	}
	rec, err := loadReportingEvaluationRecord(ctx, s.m.pg, companyID, draft.Evaluation.EvaluationID)
	if err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("%w: evaluation %d", ErrReportingProposalUnknownSource, draft.Evaluation.EvaluationID)
	}
	if err := verifyEvaluationBindsProposal(ctx, s.m.pg, companyID, rec, draft); err != nil {
		return err
	}
	if !elig.Eligible {
		return fmt.Errorf("%w: evaluation %d: %s", ErrReportingProposalNotEligible, rec.ID, strings.Join(elig.Reasons, "; "))
	}
	draft.Evaluation = reportlearning.EvaluationRef{
		EvaluationID:     rec.ID,
		BaselineEvalID:   draft.Evaluation.BaselineEvalID,
		ContentDigest:    draft.ContentDigest,
		RubricRevision:   rec.RubricRevision,
		SubjectIdentity:  rec.SubjectIdentity,
		ReviewerIdentity: rec.ReviewerIdentity,
		Calibration:      rec.Calibration,
		Status:           rec.Status,
		HardGatesPassed:  true,
	}
	if draft.Evaluation.BaselineEvalID > 0 {
		if draft.Evaluation.BaselineEvalID == rec.ID {
			return fmt.Errorf("%w: baseline evaluation equals candidate evaluation", errReportingProposalRejected)
		}
		base, err := loadReportingEvaluationRecord(ctx, s.m.pg, companyID, draft.Evaluation.BaselineEvalID)
		if err != nil {
			return err
		}
		if base == nil {
			return fmt.Errorf("%w: baseline evaluation %d", ErrReportingProposalUnknownSource, draft.Evaluation.BaselineEvalID)
		}
		baselineEligibility, checkErr := db.CheckEvaluationEligibility(ctx, s.m.pg, companyID, base.ID)
		if checkErr != nil || !baselineEligibility.Eligible {
			return fmt.Errorf("%w: incomplete baseline evidence", ErrReportingProposalNotEligible)
		}
		if base.Status != db.EvaluationStatusScored || base.Calibration != db.EvaluationCalibrationPassed ||
			base.SubjectIdentity == base.ReviewerIdentity || base.RubricRevision != currentReportingRubricRevision() {
			return fmt.Errorf("%w: baseline evaluation %d is not a valid baseline",
				db.ErrReportingProposalEvaluationMismatch, base.ID)
		}
	}
	return nil
}

// verifyEvaluationBindsProposal enforces the evaluated-content identity. A
// legacy evaluation carries the proposal content digest directly. A Phase 8
// corpus evaluation carries its candidate output digest and is paired to the
// frozen draft by its evaluation run: same company, completed scored run,
// exact draft bytes and content digest, and this evaluation as the candidate
// side. Editing any draft field breaks the binding.
func verifyEvaluationBindsProposal(ctx context.Context, q db.EvaluationRunQuerier, companyID int64, rec *db.EvaluationRecord, prop *reportlearning.Proposal) error {
	if rec == nil || prop == nil {
		return fmt.Errorf("%w: evaluation and proposal are required", db.ErrReportingProposalEvaluationMismatch)
	}
	if rec.ContentDigest == prop.ContentDigest && prop.Evaluation.ContentDigest == prop.ContentDigest {
		return nil
	}
	run, err := db.LookupEvaluationRunByCandidateEvaluation(ctx, q, companyID, rec.ID)
	if err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("%w: evaluation %d content digest %s does not match proposal content %s",
			db.ErrReportingProposalEvaluationMismatch, rec.ID, rec.ContentDigest, prop.ContentDigest)
	}
	if run.CompanyID != companyID || run.CandidateEvaluationID == nil || *run.CandidateEvaluationID != rec.ID ||
		run.ContentDigest != prop.ContentDigest || run.DraftDigest == "" {
		return fmt.Errorf("%w: evaluation run does not bind proposal content", db.ErrReportingProposalEvaluationMismatch)
	}
	draftBytes, err := prop.CanonicalDraftBytes()
	if err != nil {
		return fmt.Errorf("%w: %v", db.ErrReportingProposalEvaluationMismatch, err)
	}
	if got := reportingProposalBytesDigest(draftBytes); got != run.DraftDigest {
		return fmt.Errorf("%w: evaluation run froze a different draft", db.ErrReportingProposalEvaluationMismatch)
	}
	if run.Status != db.EvaluationRunStatusScored {
		return fmt.Errorf("%w: evaluation run status is %q", ErrReportingProposalNotEligible, run.Status)
	}
	if run.EvaluationInputID == "" || run.BaselineOutputDigest == "" || run.CandidateOutputDigest != rec.ContentDigest {
		return fmt.Errorf("%w: evaluation run pairing identity is incomplete", db.ErrReportingProposalEvaluationMismatch)
	}
	return nil
}

// reportingProposalList returns one company's proposal summaries and the active
// pointer. Both are owner-only.
func (s *Server) reportingProposalList(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireReportingOwner(w, r, companyID); !ok {
		return
	}
	list, err := s.m.pg.ListReportingProposals(r.Context(), companyID)
	if err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	views := make([]reportingProposalView, 0, len(list))
	for _, p := range list {
		var model *reportlearning.Proposal
		if decoded, derr := decodeReportingProposalModel(p.ProposalJSON); derr == nil && decoded.Validate() == nil {
			model = decoded
		}
		views = append(views, *reportingProposalViewOf(p, model))
	}
	current, err := s.reportingCurrentPointer(r.Context(), companyID)
	if err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"company_id": companyID,
		"proposals":  views,
		"current":    reportingProposalCurrentView(current),
	})
}

// reportingProposalDetail returns the review screen: declarative diff, the
// persisted evaluation and its evidence, the owner decision history and the
// rollback target. A verification failure is reported alongside the data (it
// blocks approval) rather than hidden.
func (s *Server) reportingProposalDetail(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireReportingOwner(w, r, companyID); !ok {
		return
	}
	id, ok := reportingProposalID(w, r)
	if !ok {
		return
	}
	p, err := s.m.pg.GetReportingProposal(r.Context(), companyID, id)
	if err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	if p == nil {
		writeErr(w, 404, "no such proposal")
		return
	}
	model, verifyErr := decodeReportingProposalModel(p.ProposalJSON)
	if verifyErr == nil {
		verifyErr = model.Validate()
	}
	out := map[string]any{
		"proposal": reportingProposalViewOf(p, model),
	}
	if verifyErr == nil {
		diff, derr := model.RenderDiff()
		if derr != nil {
			verifyErr = derr
		} else {
			out["diff"] = diff
			if built, berr := model.BuildDiff(); berr == nil {
				out["diff_stats"] = built.Stats
				out["changes"] = built.Changes
			}
		}
	}
	if verifyErr != nil {
		out["verification_error"] = verifyErr.Error()
	} else if _, err := verifyReportingProposal(r.Context(), s.m.pg, p); err != nil {
		out["verification_error"] = err.Error()
	} else {
		out["verified"] = true
	}

	// Evaluation and evidence are diagnostics for the owner; a missing or
	// failed evaluation is shown, not turned into a 500.
	if rec, criteria, gerr := s.m.pg.GetEvaluation(r.Context(), p.EvaluationID); gerr == nil && rec != nil && rec.CompanyID == companyID {
		out["evaluation"] = rec
		out["criteria"] = criteria
	} else if gerr != nil {
		out["evaluation_error"] = gerr.Error()
	}
	if evidence, gerr := s.m.pg.GetEvaluationEvidence(r.Context(), companyID, p.EvaluationID); gerr == nil {
		if evidence != nil {
			out["evidence"] = evidence
		}
	} else {
		out["evidence_error"] = gerr.Error()
	}
	if elig, gerr := db.CheckEvaluationEligibility(r.Context(), s.m.pg, companyID, p.EvaluationID); gerr == nil {
		out["eligibility"] = elig
	} else {
		out["eligibility"] = db.EvaluationEligibility{
			EvaluationID: p.EvaluationID,
			CompanyID:    companyID,
			Eligible:     false,
			Reasons:      []string{gerr.Error()},
		}
	}

	history, err := s.reportingProposalHistory(r.Context(), companyID, p.ID)
	if err != nil {
		writeErr(w, 500, "cannot load decision history")
		return
	}
	out["history"] = history

	current, err := s.reportingCurrentPointer(r.Context(), companyID)
	if err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	out["current"] = reportingProposalCurrentView(current)

	if model != nil && model.RollbackTarget.RevisionID > 0 {
		if target, terr := s.m.pg.GetReportingProposal(r.Context(), companyID, model.RollbackTarget.RevisionID); terr == nil && target != nil {
			out["rollback_target"] = reportingProposalViewOf(target, nil)
		}
	} else if model != nil {
		out["rollback_target"] = map[string]any{
			"revision_id":    0,
			"release_ref":    model.RollbackTarget.ReleaseRef,
			"content_digest": model.RollbackTarget.ContentDigest,
		}
	}

	// Phase 10A review detail: Git/review binding, retained bundle manifest,
	// paired baseline/candidate results, explicit gate reasons and feedback
	// lineage. All are read-only diagnostics for the owner and never change
	// eligibility or the decision result.
	if bundle, berr := s.m.pg.GetReportingProposalBundle(r.Context(), companyID, p.ID); berr == nil && bundle != nil {
		out["asset_bundle"] = reportingAssetBundleView(bundle)
	} else if berr != nil {
		out["asset_bundle_error"] = berr.Error()
	}
	if model != nil && model.RollbackTarget.RevisionID == 0 {
		if baseline, berr := s.m.pg.GetReportingBaselineBundle(r.Context(), companyID); berr == nil && baseline != nil {
			out["baseline_bundle"] = reportingAssetBundleView(baseline)
		} else if berr != nil {
			out["baseline_bundle_error"] = berr.Error()
		}
	}
	paired := []reportingEvaluationComparisonView{}
	if model != nil && model.Evaluation.BaselineEvalID > 0 && p.EvaluationID > 0 {
		if rows, rerr := s.m.pg.ListEvaluationComparisonRows(r.Context(), model.Evaluation.BaselineEvalID, p.EvaluationID); rerr == nil {
			for _, row := range rows {
				paired = append(paired, reportingEvaluationComparisonView{
					CriterionID: row.CriterionID, BaselinePassed: row.BaselinePassed,
					CandidatePassed: row.CandidatePassed, CasesTotal: row.CasesTotal,
					RenderingErrors: row.RenderingErrors, FallbackCount: row.FallbackCount,
					PersistenceFailures:   row.PersistenceFailures,
					EvaluationInputID:     row.EvaluationInputID,
					BaselineOutputDigest:  row.BaselineOutputDigest,
					CandidateOutputDigest: row.CandidateOutputDigest,
				})
			}
		} else {
			out["paired_results_error"] = rerr.Error()
		}
	}
	out["paired_results"] = paired
	if run, rerr := db.LookupEvaluationRunByCandidateEvaluation(r.Context(), s.m.pg, companyID, p.EvaluationID); rerr == nil && run != nil {
		out["evaluation_run"] = map[string]any{
			"id": run.ID, "status": run.Status, "calibration": run.Calibration,
			"reason_code": run.ReasonCode, "rubric_revision": run.RubricRevision,
			"rubric_hash": run.RubricHash, "corpus_id": run.CorpusID,
			"corpus_digest": run.CorpusDigest, "corpus_cases": run.CorpusCases,
			"reviewer_identity": run.ReviewerIdentity, "subject_identity": run.SubjectIdentity,
			"evaluation_input_id":     run.EvaluationInputID,
			"baseline_output_digest":  run.BaselineOutputDigest,
			"candidate_output_digest": run.CandidateOutputDigest,
			"improvement_target":      run.ImprovementTarget,
			"acceptable_variation":    run.AcceptableVariation,
			"controls":                run.Controls,
			"created_by":              run.CreatedBy, "created_at": run.CreatedAt,
			"completed_at": run.CompletedAt,
		}
	}
	lineage := []reportlearning.ProposalFeedback{}
	if model != nil && len(model.Feedback) > 0 {
		lineage = model.Feedback
	}
	out["feedback_lineage"] = lineage
	gateReasons := []map[string]any{}
	if elig, ok := out["eligibility"].(db.EvaluationEligibility); ok {
		for _, reason := range elig.Reasons {
			gateReasons = append(gateReasons, map[string]any{"source": "eligibility", "state": "failed", "detail": reason})
		}
	}
	if ev, ok := out["evidence"].(*db.EvaluationEvidence); ok && ev != nil {
		for _, control := range ev.Controls {
			if strings.EqualFold(control.State, "pass") {
				continue
			}
			gateReasons = append(gateReasons, map[string]any{
				"source": "gate", "id": control.ID, "state": control.State, "detail": control.Detail,
			})
		}
	}
	out["gate_reasons"] = gateReasons
	if verr, ok := out["verification_error"]; ok {
		out["verification_state"] = "failed"
		_ = verr
	} else if elig, ok := out["eligibility"].(db.EvaluationEligibility); ok && !elig.Eligible {
		out["verification_state"] = "unavailable"
	} else {
		out["verification_state"] = "verified"
	}
	writeJSON(w, 200, out)
}

func reportingAssetBundleView(b *db.ReportingAssetBundle) map[string]any {
	if b == nil {
		return nil
	}
	return map[string]any{
		"id":                         b.ID,
		"kind":                       b.Kind,
		"manifest_digest":            b.ManifestDigest,
		"parent_bundle_id":           b.ParentBundleID,
		"proposal_id":                b.ProposalID,
		"git_revision":               b.Manifest.GitRevision,
		"git_review_digest":          b.Manifest.GitReviewDigest,
		"evaluation_id":              b.Manifest.EvaluationID,
		"evaluation_run_id":          b.Manifest.EvaluationRunID,
		"evaluation_input_id":        b.Manifest.EvaluationInputID,
		"evaluation_content_digest":  b.Manifest.EvaluationContentDigest,
		"evaluation_evidence_digest": b.Manifest.EvaluationEvidenceDigest,
		"rubric_revision":            b.Manifest.RubricRevision,
		"rubric_hash":                b.Manifest.RubricHash,
		"corpus_id":                  b.Manifest.CorpusID,
		"corpus_digest":              b.Manifest.CorpusDigest,
		"controls_digest":            b.Manifest.ControlsDigest,
		"locales":                    b.Manifest.Locales,
		"formats":                    b.Manifest.Formats,
		"assets":                     b.Manifest.Assets,
		"created_by":                 b.CreatedBy,
		"created_at":                 b.CreatedAt,
	}
}

// reportingProposalDecide returns the handler for one decision action. The
// action comes from the route, never from the body; the body may carry only the
// exact expected pointer (optimistic concurrency token) and an audit reason.
func (s *Server) reportingProposalDecide(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		companyID, ok := reportingCompanyID(w, r)
		if !ok {
			return
		}
		owner, ok := s.requireReportingOwner(w, r, companyID)
		if !ok {
			return
		}
		if action == db.ReportingProposalActionRollback && strings.TrimSpace(r.PathValue("id")) == "0" {
			s.reportingBaselineRollbackForOwner(w, r, companyID, owner)
			return
		}
		id, ok := reportingProposalID(w, r)
		if !ok {
			return
		}
		req, err := decodeReportingDecisionRequest(w, r)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}

		caller := reportingOwnerCaller(owner)
		var eligibility db.ReportingProposalEligibilityCheck
		if action != db.ReportingProposalActionReject {
			eligibility = func(ctx context.Context, tx *sql.Tx, check db.ReportingProposalEligibility) error {
				// Re-bind the live owner inside the decision transaction. db
				// also does this before the callback; doing it here keeps the
				// server's own eligibility pass self-contained for Phase 7.
				if _, err := RecheckReportingOwnerTx(ctx, tx, companyID, owner.UserID); err != nil {
					return err
				}
				prop, err := verifyReportingProposal(ctx, tx, check.Proposal)
				if err != nil {
					s.recordReportingDecisionIntegrity(ctx, companyID, check.Proposal, err, owner.Username)
					return err
				}
				if err := reportingProposalImprovementEvidence(ctx, tx, companyID, check.Proposal, prop); err != nil {
					s.recordReportingDecisionIntegrity(ctx, companyID, check.Proposal, err, owner.Username)
					return err
				}
				if action == db.ReportingProposalActionApprove {
					if err := s.ensureReportingProposalBundleTx(ctx, tx, companyID, check.Proposal, prop, owner.Username); err != nil {
						s.recordReportingDecisionIntegrity(ctx, companyID, check.Proposal, err, owner.Username)
						return err
					}
					return nil
				}
				if err := s.verifyRollbackTargetBundleTx(ctx, tx, companyID, check.Proposal, prop); err != nil {
					s.recordReportingDecisionIntegrity(ctx, companyID, check.Proposal, err, owner.Username)
					return err
				}
				return nil
			}
		}
		decision, err := s.m.pg.DecideReportingProposal(r.Context(), companyID, caller,
			db.ReportingProposalDecisionRequest{
				ProposalID:            id,
				Action:                action,
				ExpectedCurrentID:     req.ExpectedCurrentID,
				ExpectedCurrentDigest: req.ExpectedCurrentDigest,
				Reason:                req.Reason,
			}, eligibility)
		if err != nil {
			s.auditReportingDenial(r, reportingProposalErrorReason(err))
			s.writeReportingProposalError(w, err)
			return
		}
		current, err := s.reportingCurrentPointer(r.Context(), companyID)
		if err != nil {
			s.writeReportingProposalError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{
			"decision": decisionView(decision),
			"current":  reportingProposalCurrentView(current),
		})
	}
}

// ---------------------------------------------------------------------------
// Request/response helpers
// ---------------------------------------------------------------------------

func reportingCompanyID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("company_id"))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "company_id must be a positive integer")
		return 0, false
	}
	return id, true
}

func reportingProposalID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "proposal id must be a positive integer")
		return 0, false
	}
	return id, true
}

// requireReportingOwner applies AuthorizeReportingOwner and maps its errors to
// the HTTP status an operator sees. It is independent of RBAC by construction.
func (s *Server) requireReportingOwner(w http.ResponseWriter, r *http.Request, companyID int64) (*db.ReportingOwner, bool) {
	owner, err := s.AuthorizeReportingOwner(r, companyID)
	switch {
	case err == nil:
		return owner, true
	case errors.Is(err, ErrReportingOwnerUnavailable):
		s.auditReportingDenial(r, "owner_state_unavailable")
		writeErr(w, 503, "reporting owner state is unavailable")
	case errors.Is(err, ErrReportingOwnerSession), errors.Is(err, ErrReportingOwnerPasswordVersion):
		s.auditReportingDenial(r, "owner_session_required")
		writeErr(w, 401, "a verified named-user session is required")
	case errors.Is(err, db.ErrReportingOwnerNotMember), errors.Is(err, db.ErrReportingOwnerIneligible),
		errors.Is(err, db.ErrReportingOwnerInvalid):
		s.auditReportingDenial(r, "owner_membership_required")
		writeErr(w, 403, "reporting owner authorization required")
	default:
		s.auditReportingDenial(r, "owner_check_failed")
		writeErr(w, 500, "cannot verify reporting owner")
	}
	return nil, false
}

// reportingProposalErrorReason maps a storage/model refusal to a bounded audit
// reason code. The audit never records the raw error (which may include ids).
func reportingProposalErrorReason(err error) string {
	switch {
	case errors.Is(err, errReportingProposalBadRequest), errors.Is(err, db.ErrReportingProposalInvalid):
		return "invalid_request"
	case errors.Is(err, errReportingProposalRejected):
		return "proposal_rejected"
	case errors.Is(err, db.ErrReportingProposalStalePointer):
		return "stale_pointer"
	case errors.Is(err, db.ErrReportingProposalNotPending):
		return "not_pending"
	case errors.Is(err, db.ErrReportingProposalNotApproved):
		return "not_approved"
	case errors.Is(err, db.ErrReportingProposalRollbackUnavailable):
		return "rollback_unavailable"
	case errors.Is(err, db.ErrReportingProposalRollbackMismatch):
		return "rollback_mismatch"
	case errors.Is(err, db.ErrReportingProposalEvaluationMismatch):
		return "evaluation_mismatch"
	case errors.Is(err, db.ErrReportingProposalDigestMismatch):
		return "digest_mismatch"
	case errors.Is(err, db.ErrReportingProposalTampered), errors.Is(err, db.ErrReportingAssetIntegrity):
		return "integrity_failed"
	case errors.Is(err, db.ErrReportingProposalConflict):
		return "proposal_conflict"
	case errors.Is(err, ErrReportingProposalUnknownSource):
		return "unknown_source"
	case errors.Is(err, ErrReportingProposalNotEligible):
		return "evaluation_not_eligible"
	case errors.Is(err, db.ErrReportingProposalNotFound), errors.Is(err, db.ErrReportingProposalCrossCompany):
		return "not_found"
	case errors.Is(err, db.ErrReportingProposalUnauthenticated), errors.Is(err, db.ErrReportingProposalOwnerRequired),
		errors.Is(err, db.ErrReportingOwnerNotMember), errors.Is(err, db.ErrReportingOwnerIneligible):
		return "owner_required"
	default:
		return "decision_failed"
	}
}

func reportingOwnerCaller(owner *db.ReportingOwner) db.ReportingProposalCaller {
	return db.ReportingProposalCaller{
		UserID:        owner.UserID,
		Subject:       owner.Username,
		Kind:          db.ReportingProposalCallerHuman,
		Authenticated: true,
	}
}

type reportingDecisionRequest struct {
	ExpectedCurrentID     int64  `json:"expected_current_id"`
	ExpectedCurrentDigest string `json:"expected_current_digest"`
	Reason                string `json:"reason"`
}

func decodeReportingDecisionRequest(w http.ResponseWriter, r *http.Request) (reportingDecisionRequest, error) {
	var req reportingDecisionRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			// An empty body asks for the baseline expectation and no reason.
			return req, nil
		}
		return req, errors.New("invalid JSON body")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return req, errors.New("trailing data after decision document")
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if len(req.Reason) > maxReportingDecisionReason {
		return req, errors.New("decision reason is too long")
	}
	if req.ExpectedCurrentID < 0 {
		return req, errors.New("expected_current_id must not be negative")
	}
	req.ExpectedCurrentDigest = strings.TrimSpace(req.ExpectedCurrentDigest)
	if req.ExpectedCurrentID == 0 {
		if req.ExpectedCurrentDigest != "" {
			return req, errors.New("expected_current_digest requires expected_current_id")
		}
	} else if len(req.ExpectedCurrentDigest) != 64 {
		return req, errors.New("expected_current_digest must be 64 lowercase hex characters")
	}
	return req, nil
}

// writeReportingProposalError maps the storage/model error vocabulary to HTTP.
// Stale pointers, closed proposals and unverified sources are conflicts (409);
// malformed input is 400; model rejection is 422.
func (s *Server) writeReportingProposalError(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, errReportingProposalBadRequest),
		errors.Is(err, db.ErrReportingProposalInvalid):
		writeErr(w, 400, err.Error())
	case errors.Is(err, errReportingProposalRejected):
		writeErr(w, 422, err.Error())
	case errors.Is(err, db.ErrReportingProposalNotFound),
		errors.Is(err, db.ErrReportingProposalCrossCompany):
		writeErr(w, 404, "no such proposal in this company")
	case errors.Is(err, ErrReportingProposalUnknownSource),
		errors.Is(err, ErrReportingProposalNotEligible),
		errors.Is(err, db.ErrReportingProposalStalePointer),
		errors.Is(err, db.ErrReportingProposalNotPending),
		errors.Is(err, db.ErrReportingProposalNotApproved),
		errors.Is(err, db.ErrReportingProposalRollbackUnavailable),
		errors.Is(err, db.ErrReportingProposalRollbackMismatch),
		errors.Is(err, db.ErrReportingProposalDigestMismatch),
		errors.Is(err, db.ErrReportingProposalEvaluationMismatch),
		errors.Is(err, db.ErrReportingProposalTampered),
		errors.Is(err, db.ErrReportingAssetIntegrity),
		errors.Is(err, db.ErrReportingProposalConflict):
		writeErr(w, 409, err.Error())
	case errors.Is(err, db.ErrReportingProposalUnauthenticated),
		errors.Is(err, db.ErrReportingProposalOwnerRequired),
		errors.Is(err, db.ErrReportingOwnerNotMember),
		errors.Is(err, db.ErrReportingOwnerIneligible):
		writeErr(w, 403, "reporting owner authorization required")
	default:
		writeErr(w, 500, "reporting proposal operation failed")
	}
}

// ---------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------

type reportingProposalView struct {
	ID                    int64                          `json:"id"`
	CompanyID             int64                          `json:"company_id"`
	ProposalID            string                         `json:"proposal_id,omitempty"`
	Kind                  string                         `json:"kind"`
	Status                string                         `json:"status"`
	ContentDigest         string                         `json:"content_digest"`
	ProposalDigest        string                         `json:"proposal_digest"`
	EvaluationID          int64                          `json:"evaluation_id"`
	RollbackRevisionID    int64                          `json:"rollback_revision_id"`
	RollbackContentDigest string                         `json:"rollback_content_digest"`
	CreatedBy             string                         `json:"created_by"`
	CreatedAt             time.Time                      `json:"created_at"`
	Title                 string                         `json:"title,omitempty"`
	Rationale             string                         `json:"rationale,omitempty"`
	Formats               []string                       `json:"formats,omitempty"`
	Locales               []string                       `json:"locales,omitempty"`
	Proposal              *reportlearning.Proposal       `json:"proposal,omitempty"`
	AssetDigests          map[string]string              `json:"reviewed_asset_digests,omitempty"`
	Evaluation            *reportlearning.EvaluationRef  `json:"evaluation_ref,omitempty"`
	RollbackTarget        *reportlearning.RollbackTarget `json:"rollback_target_ref,omitempty"`
}

func reportingProposalViewOf(p *db.ReportingProposal, model *reportlearning.Proposal) *reportingProposalView {
	if p == nil {
		return nil
	}
	v := &reportingProposalView{
		ID:                    p.ID,
		CompanyID:             p.CompanyID,
		ProposalID:            p.ProposalID,
		Kind:                  p.Kind,
		Status:                p.Status,
		ContentDigest:         p.ContentDigest,
		ProposalDigest:        p.ProposalDigest,
		EvaluationID:          p.EvaluationID,
		RollbackRevisionID:    p.RollbackRevisionID,
		RollbackContentDigest: p.RollbackContentDigest,
		CreatedBy:             p.CreatedBy,
		CreatedAt:             p.CreatedAt,
	}
	if model != nil {
		v.Title = model.Title
		v.Rationale = model.Rationale
		v.Formats = model.Formats
		v.Locales = model.Locales
		// The full document is returned on create/detail. It is declarative
		// content the owner is reviewing, not operational guidance.
		v.Proposal = model
		v.AssetDigests = model.ReviewedAssetDigests
		v.Evaluation = &model.Evaluation
		v.RollbackTarget = &model.RollbackTarget
	}
	return v
}

type reportingCurrentView struct {
	CompanyID      int64     `json:"company_id"`
	ProposalID     int64     `json:"proposal_id"`
	ProposalDigest string    `json:"proposal_digest"`
	UpdatedBy      string    `json:"updated_by"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func reportingProposalCurrentView(c *db.ReportingProposalCurrent) *reportingCurrentView {
	if c == nil {
		return nil
	}
	return &reportingCurrentView{
		CompanyID:      c.CompanyID,
		ProposalID:     c.ProposalID,
		ProposalDigest: c.ProposalDigest,
		UpdatedBy:      c.UpdatedBy,
		UpdatedAt:      c.UpdatedAt,
	}
}

type reportingDecisionView struct {
	ID                    int64     `json:"id"`
	CompanyID             int64     `json:"company_id"`
	ProposalID            int64     `json:"proposal_id"`
	Action                string    `json:"action"`
	DecidedBy             string    `json:"decided_by"`
	Reason                string    `json:"reason,omitempty"`
	ExpectedCurrentID     int64     `json:"expected_current_id"`
	ExpectedCurrentDigest string    `json:"expected_current_digest,omitempty"`
	PreviousCurrentID     int64     `json:"previous_current_id"`
	ResultingCurrentID    int64     `json:"resulting_current_id"`
	ProposalDigest        string    `json:"proposal_digest"`
	CreatedAt             time.Time `json:"created_at"`
}

func decisionView(d *db.ReportingProposalDecision) *reportingDecisionView {
	if d == nil {
		return nil
	}
	return &reportingDecisionView{
		ID:                    d.ID,
		CompanyID:             d.CompanyID,
		ProposalID:            d.ProposalID,
		Action:                d.Action,
		DecidedBy:             d.DecidedBy,
		Reason:                d.Reason,
		ExpectedCurrentID:     d.ExpectedCurrentID,
		ExpectedCurrentDigest: d.ExpectedCurrentDigest,
		PreviousCurrentID:     d.PreviousCurrentID,
		ResultingCurrentID:    d.ResultingCurrentID,
		ProposalDigest:        d.ProposalDigest,
		CreatedAt:             d.CreatedAt,
	}
}

// reportingCurrentPointer reads the company's active-revision pointer with the
// audit fields the db accessor does not return. Nil means the company is at
// baseline. It is display data; the decision transaction re-reads and locks the
// pointer itself.
func (s *Server) reportingCurrentPointer(ctx context.Context, companyID int64) (*db.ReportingProposalCurrent, error) {
	var c db.ReportingProposalCurrent
	err := s.m.pg.QueryRowContext(ctx, `SELECT company_id, proposal_id, proposal_digest, updated_by, updated_at
		FROM reporting_proposal_current WHERE company_id=$1`, companyID).
		Scan(&c.CompanyID, &c.ProposalID, &c.ProposalDigest, &c.UpdatedBy, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting proposal: load current pointer: %w", err)
	}
	return &c, nil
}

// reportingProposalHistory reads the append-only decision log for one proposal.
// The log is created by db.DecideReportingProposal in the same transaction as
// the pointer change, so this is the authoritative owner history.
func (s *Server) reportingProposalHistory(ctx context.Context, companyID, proposalID int64) ([]reportingDecisionView, error) {
	rows, err := s.m.pg.QueryContext(ctx, `SELECT id, company_id, proposal_id, action, decided_by,
		reason, expected_current_id, expected_current_digest, previous_current_id,
		resulting_current_id, proposal_digest, created_at
		FROM reporting_proposal_decisions
		WHERE company_id=$1 AND proposal_id=$2
		ORDER BY created_at DESC, id DESC`, companyID, proposalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []reportingDecisionView{}
	for rows.Next() {
		var d db.ReportingProposalDecision
		if err := rows.Scan(&d.ID, &d.CompanyID, &d.ProposalID, &d.Action, &d.DecidedBy,
			&d.Reason, &d.ExpectedCurrentID, &d.ExpectedCurrentDigest, &d.PreviousCurrentID,
			&d.ResultingCurrentID, &d.ProposalDigest, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, *decisionView(&d))
	}
	return out, rows.Err()
}
