package server

// Phase 6 server API tests: owner-only company scope, server-derived evaluation
// bindings, exact-pointer decisions, activation/rollback and fail-closed
// verification. These run against the configured PostgreSQL test database and
// skip cleanly when it is unavailable, like the rest of the server tests.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/internal/reportlearning/evaluation"
)

const (
	reportingApprovalSubject  = "subject:report-author"
	reportingApprovalReviewer = "reviewer:independent"
)

func reportingApprovalHex(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

func reportingApprovalRubric(seed string) string {
	r := evaluation.DefaultRubric
	return r.Revision + "@sha256:" + r.Digest()
}

// seedReportingApprovalFeedback persists a synthetic but real supporting
// feedback record: a task scoped to the given operator-approved companies, the
// report snapshot it was recorded against, and the feedback row itself. Tests
// link this id instead of a made-up one, so snapshot/task-company verification
// runs against persisted state. Cleanup removes the snapshot (cascading the
// feedback), the task and its exploration.
func seedReportingApprovalFeedback(t *testing.T, d *db.DB, companyIDs []int64) reportlearning.ProposalFeedback {
	t.Helper()
	task, err := d.CreateTaskWithOptions("reporting approval feedback", "support a reporting proposal",
		db.TaskCreateOptions{CompanyIDs: companyIDs})
	if err != nil {
		t.Fatalf("create feedback task: %v", err)
	}
	var snapshotID int64
	t.Cleanup(func() {
		if snapshotID > 0 {
			_, _ = d.Exec(`DELETE FROM report_snapshots WHERE id=$1`, snapshotID)
		}
		_, _ = d.Exec(`DELETE FROM report_feedback WHERE task_id=$1`, fmt.Sprint(task.ID))
		_, _ = d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)
	})
	snapshotID, err = d.SaveReportSnapshot(db.ReportSnapshot{
		TaskID:       fmt.Sprint(task.ID),
		BundleDigest: reportingApprovalHex(fmt.Sprintf("feedback-snapshot:%d:%d", task.ID, len(companyIDs))),
		Bundle:       []byte(`{}`),
		Locale:       "en-US",
	})
	if err != nil {
		t.Fatalf("SaveReportSnapshot: %v", err)
	}
	id, err := d.SaveReportFeedback(db.ReportFeedback{
		SnapshotID: snapshotID,
		TaskID:     fmt.Sprint(task.ID),
		Reviewer:   "reviewer:feedback-fixture",
		Source:     db.FeedbackSourceHuman,
		Category:   db.FeedbackCategoryClarity,
		Verdict:    "4",
		Reason:     "The summary should name the exact count.",
		Correction: "State three high-severity issues.",
	})
	if err != nil {
		t.Fatalf("SaveReportFeedback: %v", err)
	}
	return reportlearning.ProposalFeedback{
		ID:         id,
		SnapshotID: snapshotID,
		Category:   db.FeedbackCategoryClarity,
		Summary:    "Reviewer asked for clearer wording.",
	}
}

// newReportingApprovalFeedback seeds one feedback row for a company and returns
// the sanitized link a proposal carries.
func newReportingApprovalFeedback(t *testing.T, d *db.DB, companyID int64) reportlearning.ProposalFeedback {
	t.Helper()
	return seedReportingApprovalFeedback(t, d, []int64{companyID})
}

// newReportingApprovalEvaluation persists an eligible evaluation: scored,
// calibrated, with criterion results and complete gate evidence. owner_approval
// stays pending, exactly as Phase 5 writes it.
func newReportingApprovalEvaluation(t *testing.T, d *db.DB, companyID int64, contentDigest string) (int64, string, string, string) {
	t.Helper()
	revision := reportingApprovalRubric(fmt.Sprintf("%d:%s", companyID, contentDigest[:8]))
	subject := reportingApprovalSubject + ":" + contentDigest[:6]
	reviewer := reportingApprovalReviewer + ":" + contentDigest[6:12]
	ctx := context.Background()
	id, err := d.SaveEvaluation(ctx, db.EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    contentDigest,
		RubricRevision:   revision,
		SubjectIdentity:  subject,
		ReviewerIdentity: reviewer,
		Calibration:      db.EvaluationCalibrationPassed,
		Status:           db.EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation: %v", err)
	}
	criteria := []db.CriterionResultRow{{CriterionID: "accuracy", CasesTotal: 2, CasesPassed: 2, CasesFailed: 0}}
	if err := d.SaveCriterionResults(ctx, id, criteria); err != nil {
		t.Fatalf("SaveCriterionResults: %v", err)
	}
	controls := make([]db.EvaluationControl, 0, len(db.EvaluationIndependentGateIDs())+1)
	for _, gate := range db.EvaluationIndependentGateIDs() {
		controls = append(controls, db.EvaluationControl{ID: gate, State: db.EvaluationControlPass, Detail: "pass"})
	}
	controls = append(controls, db.EvaluationControl{
		ID: db.EvaluationGateOwnerApproval, State: db.EvaluationControlPending, Detail: "owner decision pending",
	})
	ev := db.EvaluationEvidence{
		SchemaVersion:     db.EvaluationEvidenceSchemaVersion,
		CompanyID:         companyID,
		ContentDigest:     contentDigest,
		RubricRevision:    revision,
		RubricHash:        evaluation.DefaultRubric.Digest(),
		CandidateRevision: "candidate-r1",
		CandidateAsset:    "summaries/executive-summary.md",
		SubjectIdentity:   subject,
		ReviewerIdentity:  reviewer,
		Corpus: db.EvaluationCorpusEvidence{
			ID:     "corpus-phase6",
			Digest: reportingApprovalHex("corpus:" + contentDigest[:8]),
			Cases:  2,
		},
		Controls: controls,
		Criteria: []db.EvaluationCriterionTotal{
			{CriterionID: "accuracy", CasesTotal: 2, CasesPassed: 2, CasesFailed: 0},
		},
	}
	if err := d.AttachEvaluationEvidence(ctx, companyID, id, ev); err != nil {
		t.Fatalf("AttachEvaluationEvidence: %v", err)
	}
	return id, revision, subject, reviewer
}

// reportingApprovalBaseProposal builds a valid declarative proposal with the
// content digest already computed. The caller supplies the persisted feedback
// links and evaluation binding (the evaluation must be scored against that
// content digest).
func reportingApprovalBaseProposal(companyID int64, rollback *db.ReportingProposal, feedback []reportlearning.ProposalFeedback) reportlearning.Proposal {
	p := reportlearning.Proposal{
		ID:        fmt.Sprintf("prop-%d", time.Now().UnixNano()),
		CompanyID: companyID,
		Kind:      reportlearning.ProposalKindSummary,
		Title:     "Clearer executive summary",
		Rationale: "Clarifies wording after reviewer feedback.",
		Changes: []reportlearning.ProposalChange{{
			Target:  "summaries/executive-summary.md",
			Section: db.MemorySectionExecutiveSummary,
			Locale:  "en-US",
			Before:  "The assessment found several issues.\n",
			After:   "The assessment found three high-severity issues.\n",
		}},
		Formats:  []string{"md"},
		Locales:  []string{"en-US"},
		Feedback: feedback,
		ReviewedAssetDigests: map[string]string{
			"summaries/executive-summary.md": reportingApprovalHex("asset:" + fmt.Sprint(companyID)),
		},
		RollbackTarget: reportlearning.RollbackTarget{
			ContentDigest: reportingApprovalHex("baseline:" + fmt.Sprint(companyID)),
			ReleaseRef:    "release-baseline",
		},
	}
	p.ContentDigest = p.ComputeContentDigest()
	if rollback != nil {
		p.ParentRevisionID = &rollback.ID
		p.ParentDigest = rollback.ContentDigest
		p.RollbackTarget = reportlearning.RollbackTarget{
			RevisionID:    rollback.ID,
			ContentDigest: rollback.ContentDigest,
		}
	}
	return p
}

// newReportingApprovalProposal builds a fully eligible proposal: evaluation
// created for the proposal content, bindings filled from persisted state, then
// NewProposal canonicalizes and validates.
func newReportingApprovalProposal(t *testing.T, d *db.DB, companyID int64, rollback *db.ReportingProposal) reportlearning.Proposal {
	t.Helper()
	p := reportingApprovalBaseProposal(companyID, rollback,
		[]reportlearning.ProposalFeedback{newReportingApprovalFeedback(t, d, companyID)})
	evalID, revision, subject, reviewer := newReportingApprovalEvaluation(t, d, companyID, p.ContentDigest)
	p.Evaluation = reportlearning.EvaluationRef{
		EvaluationID:     evalID,
		ContentDigest:    p.ContentDigest,
		RubricRevision:   revision,
		SubjectIdentity:  subject,
		ReviewerIdentity: reviewer,
		Calibration:      db.EvaluationCalibrationPassed,
		Status:           db.EvaluationStatusScored,
		HardGatesPassed:  true,
	}
	bound, err := reportlearning.NewProposal(p)
	if err != nil {
		t.Fatalf("NewProposal: %v", err)
	}
	return bound
}

func reportingApprovalAuthor() db.ReportingProposalCaller {
	return db.ReportingProposalCaller{Subject: "author@example.test", Kind: db.ReportingProposalCallerHuman, Authenticated: true}
}

func saveReportingApprovalProposal(t *testing.T, d *db.DB, companyID int64, p reportlearning.Proposal) *db.ReportingProposal {
	t.Helper()
	payload, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal proposal: %v", err)
	}
	stored, err := d.SaveReportingProposal(context.Background(), companyID, reportingApprovalAuthor(),
		db.ReportingProposalInput{
			ProposalJSON:       payload,
			ContentDigest:      p.ContentDigest,
			ProposalDigest:     p.ProposalDigest,
			EvaluationID:       p.Evaluation.EvaluationID,
			RollbackRevisionID: p.RollbackTarget.RevisionID,
		})
	if err != nil {
		t.Fatalf("SaveReportingProposal: %v", err)
	}
	return stored
}

func reportingApprovalToken(t *testing.T, s *Server, uid string) string {
	t.Helper()
	return signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(uid, reportingOwnerTestPwd(3)))
}

func reportingApprovalRequest(t *testing.T, method, target string, body any, token string, pathValues map[string]string) *http.Request {
	t.Helper()
	var rdr io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, target, rdr)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range pathValues {
		r.SetPathValue(k, v)
	}
	return r
}

func reportingApprovalSetRBACOff(t *testing.T, d *db.DB) {
	t.Helper()
	previous, hadPrevious, err := d.GetSetting(settingRBACEnforce)
	if err != nil {
		t.Fatalf("read rbac setting: %v", err)
	}
	t.Cleanup(func() {
		if hadPrevious {
			_ = d.SetSetting(settingRBACEnforce, previous)
			return
		}
		if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, settingRBACEnforce); err != nil {
			t.Errorf("cleanup rbac setting: %v", err)
		}
	})
	if err := d.SetBool(settingRBACEnforce, false); err != nil {
		t.Fatalf("disable rbac enforcement: %v", err)
	}
}

func reportingApprovalNewOwner(t *testing.T, d *db.DB, companyID int64) (*db.User, string) {
	t.Helper()
	user := newReportingOwnerServerUser(t, d)
	if err := d.AddReportingOwner(context.Background(), companyID, user.ID); err != nil {
		t.Fatalf("add reporting owner: %v", err)
	}
	return user, fmt.Sprint(user.ID)
}

func TestReportingProposalEndpointsDenyLegacyAgentAndNonOwner(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	reportingApprovalSetRBACOff(t, d)
	company := newReportingOwnerServerCompany(t, d)
	user := newReportingOwnerServerUser(t, d)

	legacy, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatalf("sign legacy token: %v", err)
	}
	agent := reportingApprovalToken(t, s, "agent:planner")
	ordinary := reportingApprovalToken(t, s, fmt.Sprint(user.ID))

	target := fmt.Sprintf("/api/reporting/proposals?company_id=%d", company)
	for _, tc := range []struct {
		name  string
		token string
		want  int
	}{
		{"legacy shared login", legacy, 401},
		{"agent identity", agent, 401},
		{"non-owner human with RBAC off", ordinary, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.reportingProposalList(w, reportingApprovalRequest(t, http.MethodGet, target, nil, tc.token, nil))
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
		})
	}

	if err := d.AddReportingOwner(context.Background(), company, user.ID); err != nil {
		t.Fatalf("grant owner: %v", err)
	}
	w := httptest.NewRecorder()
	s.reportingProposalList(w, reportingApprovalRequest(t, http.MethodGet, target, nil, ordinary, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("owner list status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

func TestReportingProposalCreateDerivesBindingsFromPersistedEvaluation(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	company := newReportingOwnerServerCompany(t, d)
	ownerUser, uid := reportingApprovalNewOwner(t, d, company)
	token := reportingApprovalToken(t, s, uid)

	model := newReportingApprovalProposal(t, d, company, nil)
	raw, err := json.Marshal(model)
	if err != nil {
		t.Fatalf("marshal model: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal model: %v", err)
	}
	// Everything below is a client lie the server must overwrite.
	body["content_digest"] = strings.Repeat("a", 64)
	body["proposal_digest"] = strings.Repeat("b", 64)
	body["rollback_target"].(map[string]any)["content_digest"] = strings.Repeat("c", 64)
	body["evaluation"].(map[string]any)["content_digest"] = strings.Repeat("d", 64)
	eval := body["evaluation"].(map[string]any)
	eval["reviewer_identity"] = "client:claimed-reviewer"
	eval["rubric_revision"] = "client-claimed-rubric"
	eval["calibration"] = db.EvaluationCalibrationFailed
	eval["status"] = db.EvaluationStatusBlocked
	eval["hard_gates_passed"] = false

	target := fmt.Sprintf("/api/reporting/proposals?company_id=%d", company)
	w := httptest.NewRecorder()
	s.reportingProposalCreate(w, reportingApprovalRequest(t, http.MethodPost, target, body, token, nil))
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.ID <= 0 {
		t.Fatalf("create response = %s (%v)", w.Body.String(), err)
	}
	stored, err := d.GetReportingProposal(context.Background(), company, created.ID)
	if err != nil || stored == nil {
		t.Fatalf("GetReportingProposal = %+v, %v", stored, err)
	}
	var got reportlearning.Proposal
	if err := json.Unmarshal(stored.ProposalJSON, &got); err != nil {
		t.Fatalf("decode stored proposal: %v", err)
	}
	if got.CompanyID != company {
		t.Errorf("stored company = %d, want %d", got.CompanyID, company)
	}
	if got.ContentDigest != stored.ContentDigest || got.ContentDigest != got.ComputeContentDigest() {
		t.Errorf("stored content digest = %q (row %q), want recomputed", got.ContentDigest, stored.ContentDigest)
	}
	if got.ProposalDigest != stored.ProposalDigest || got.ProposalDigest != got.ComputeProposalDigest() {
		t.Errorf("stored proposal digest = %q (row %q), want recomputed", got.ProposalDigest, stored.ProposalDigest)
	}
	if got.Evaluation.ReviewerIdentity != model.Evaluation.ReviewerIdentity {
		t.Errorf("reviewer = %q, want persisted %q", got.Evaluation.ReviewerIdentity, model.Evaluation.ReviewerIdentity)
	}
	if got.Evaluation.RubricRevision != model.Evaluation.RubricRevision {
		t.Errorf("rubric = %q, want persisted %q", got.Evaluation.RubricRevision, model.Evaluation.RubricRevision)
	}
	if got.Evaluation.Calibration != db.EvaluationCalibrationPassed || got.Evaluation.Status != db.EvaluationStatusScored {
		t.Errorf("evaluation status = %q/%q, want persisted passed/scored",
			got.Evaluation.Calibration, got.Evaluation.Status)
	}
	if !got.Evaluation.HardGatesPassed {
		t.Errorf("hard_gates_passed = false, want true from persisted evidence")
	}
	if len(got.Feedback) != 1 || got.Feedback[0].SnapshotID != model.Feedback[0].SnapshotID ||
		got.Feedback[0].Category != model.Feedback[0].Category || got.Feedback[0].ID != model.Feedback[0].ID {
		t.Errorf("stored feedback = %+v, want persisted %+v", got.Feedback, model.Feedback)
	}
	if stored.CreatedBy != ownerUser.Username {
		t.Errorf("created_by = %q, want live owner %q", stored.CreatedBy, ownerUser.Username)
	}

	// Content changed after the evaluation scored it: the evaluation no longer
	// covers this content, so creation is refused rather than bound to a stale
	// score.
	stale := newReportingApprovalProposal(t, d, company, nil)
	staleRaw, err := json.Marshal(stale)
	if err != nil {
		t.Fatalf("marshal stale model: %v", err)
	}
	var staleBody map[string]any
	if err := json.Unmarshal(staleRaw, &staleBody); err != nil {
		t.Fatalf("unmarshal stale model: %v", err)
	}
	changes := staleBody["changes"].([]any)
	changes[0].(map[string]any)["after"] = "Changed after the evaluation was recorded.\n"
	w = httptest.NewRecorder()
	s.reportingProposalCreate(w, reportingApprovalRequest(t, http.MethodPost, target, staleBody, token, nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("stale content create status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}

	// An unknown evaluation id is rejected, not treated as "not yet".
	unknown := newReportingApprovalProposal(t, d, company, nil)
	unknown.Evaluation.EvaluationID = 1 << 50
	unknown.ProposalDigest = unknown.ComputeProposalDigest()
	w = httptest.NewRecorder()
	s.reportingProposalCreate(w, reportingApprovalRequest(t, http.MethodPost, target, unknown, token, nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("unknown evaluation create status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}

	// Supporting feedback must exist and belong to this company. An id with no
	// persisted row is denied at create rather than stored as unverifiable.
	missingFeedback := newReportingApprovalProposal(t, d, company, nil)
	missingFeedback.Feedback = []reportlearning.ProposalFeedback{{
		ID: 1 << 50, SnapshotID: 1, Category: db.FeedbackCategoryClarity, Summary: "No such feedback.",
	}}
	missingFeedback.ProposalDigest = missingFeedback.ComputeProposalDigest()
	w = httptest.NewRecorder()
	s.reportingProposalCreate(w, reportingApprovalRequest(t, http.MethodPost, target, missingFeedback, token, nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("missing feedback create status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}

	otherCompany := newReportingOwnerServerCompany(t, d)
	crossFeedback := newReportingApprovalProposal(t, d, company, nil)
	crossFeedback.Feedback = []reportlearning.ProposalFeedback{newReportingApprovalFeedback(t, d, otherCompany)}
	crossFeedback.ProposalDigest = crossFeedback.ComputeProposalDigest()
	w = httptest.NewRecorder()
	s.reportingProposalCreate(w, reportingApprovalRequest(t, http.MethodPost, target, crossFeedback, token, nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("cross-company feedback create status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}

	// A feedback link may not claim a snapshot the persisted row never had:
	// the link is a reference to stored evidence, not a place to assert facts.
	lyingFeedback := newReportingApprovalProposal(t, d, company, nil)
	lyingFeedback.Feedback[0].SnapshotID++
	lyingFeedback.ProposalDigest = lyingFeedback.ComputeProposalDigest()
	w = httptest.NewRecorder()
	s.reportingProposalCreate(w, reportingApprovalRequest(t, http.MethodPost, target, lyingFeedback, token, nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("lying feedback snapshot create status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
}

func TestReportingProposalApproveRejectRollbackAndStalePointer(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	company := newReportingOwnerServerCompany(t, d)
	_, uid := reportingApprovalNewOwner(t, d, company)
	token := reportingApprovalToken(t, s, uid)
	ctx := context.Background()

	first := saveReportingApprovalProposal(t, d, company, newReportingApprovalProposal(t, d, company, nil))
	target := fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", first.ID, company)

	// Approve the baseline revision: the expected pointer is 0/empty.
	w := httptest.NewRecorder()
	s.reportingProposalDecide(db.ReportingProposalActionApprove)(w,
		reportingApprovalRequest(t, http.MethodPost, target,
			map[string]any{"expected_current_id": 0, "reason": "baseline approved"}, token,
			map[string]string{"id": fmt.Sprint(first.ID)}))
	if w.Code != http.StatusOK {
		t.Fatalf("approve first status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != first.ID {
		t.Fatalf("current after first approval = %+v, %v; want %d", current, err, first.ID)
	}

	// A revision based on the active one.
	secondModel := newReportingApprovalProposal(t, d, company, current)
	second := saveReportingApprovalProposal(t, d, company, secondModel)
	w = httptest.NewRecorder()
	s.reportingProposalDecide(db.ReportingProposalActionApprove)(w,
		reportingApprovalRequest(t, http.MethodPost,
			fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", second.ID, company),
			map[string]any{
				"expected_current_id":     current.ID,
				"expected_current_digest": current.ProposalDigest,
				"reason":                  "second revision approved",
			}, token, map[string]string{"id": fmt.Sprint(second.ID)}))
	if w.Code != http.StatusOK {
		t.Fatalf("approve second status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// A stale expected pointer is a conflict and must not move the pointer or
	// write a decision.
	beforeDecisions := reportingApprovalDecisionCount(t, d, company, first.ID)
	w = httptest.NewRecorder()
	s.reportingProposalDecide(db.ReportingProposalActionRollback)(w,
		reportingApprovalRequest(t, http.MethodPost,
			fmt.Sprintf("/api/reporting/proposals/%d/rollback?company_id=%d", first.ID, company),
			map[string]any{
				"expected_current_id":     0,
				"expected_current_digest": "",
			}, token, map[string]string{"id": fmt.Sprint(first.ID)}))
	if w.Code != http.StatusConflict {
		t.Fatalf("stale rollback status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if after := reportingApprovalDecisionCount(t, d, company, first.ID); after != beforeDecisions {
		t.Fatalf("stale rollback wrote %d decisions, want none", after-beforeDecisions)
	}
	if moved, err := d.CurrentReportingProposal(ctx, company); err != nil || moved == nil || moved.ID != second.ID {
		t.Fatalf("current after stale rollback = %+v, %v; want %d", moved, err, second.ID)
	}

	// The one-step rollback restores the active revision's target.
	w = httptest.NewRecorder()
	s.reportingProposalDecide(db.ReportingProposalActionRollback)(w,
		reportingApprovalRequest(t, http.MethodPost,
			fmt.Sprintf("/api/reporting/proposals/%d/rollback?company_id=%d", first.ID, company),
			map[string]any{
				"expected_current_id":     second.ID,
				"expected_current_digest": second.ProposalDigest,
				"reason":                  "restore baseline-approved revision",
			}, token, map[string]string{"id": fmt.Sprint(first.ID)}))
	if w.Code != http.StatusOK {
		t.Fatalf("rollback status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	current, err = d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != first.ID {
		t.Fatalf("current after rollback = %+v, %v; want %d", current, err, first.ID)
	}

	// Detail exposes the diff, evaluation evidence and decision history.
	w = httptest.NewRecorder()
	s.reportingProposalDetail(w, reportingApprovalRequest(t, http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals/%d?company_id=%d", first.ID, company),
		nil, token, map[string]string{"id": fmt.Sprint(first.ID)}))
	if w.Code != http.StatusOK {
		t.Fatalf("detail status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if diff, _ := detail["diff"].(string); !strings.Contains(diff, "Proposal:") || !strings.Contains(diff, "+++ b/summaries/executive-summary.md") {
		t.Errorf("detail diff = %q, want rendered proposal diff", diff)
	}
	if detail["evidence"] == nil {
		t.Errorf("detail evidence missing")
	}
	if detail["verified"] != true {
		t.Errorf("detail verified = %v, want true (%v)", detail["verified"], detail["verification_error"])
	}
	history, _ := detail["history"].([]any)
	if len(history) != 2 {
		t.Errorf("history length = %d, want approve+rollback (2)", len(history))
	}

	// A fresh revision can be rejected; rejection never moves the pointer and a
	// rejected proposal can never be approved later.
	third := saveReportingApprovalProposal(t, d, company, newReportingApprovalProposal(t, d, company, current))
	w = httptest.NewRecorder()
	s.reportingProposalDecide(db.ReportingProposalActionReject)(w,
		reportingApprovalRequest(t, http.MethodPost,
			fmt.Sprintf("/api/reporting/proposals/%d/reject?company_id=%d", third.ID, company),
			map[string]any{
				"expected_current_id":     first.ID,
				"expected_current_digest": first.ProposalDigest,
				"reason":                  "declined",
			}, token, map[string]string{"id": fmt.Sprint(third.ID)}))
	if w.Code != http.StatusOK {
		t.Fatalf("reject status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if moved, err := d.CurrentReportingProposal(ctx, company); err != nil || moved == nil || moved.ID != first.ID {
		t.Fatalf("current after reject = %+v, %v; want %d", moved, err, first.ID)
	}
	w = httptest.NewRecorder()
	s.reportingProposalDecide(db.ReportingProposalActionApprove)(w,
		reportingApprovalRequest(t, http.MethodPost,
			fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", third.ID, company),
			map[string]any{
				"expected_current_id":     first.ID,
				"expected_current_digest": first.ProposalDigest,
			}, token, map[string]string{"id": fmt.Sprint(third.ID)}))
	if w.Code != http.StatusConflict {
		t.Fatalf("approve rejected status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
}

func reportingApprovalDecisionCount(t *testing.T, d *db.DB, companyID, proposalID int64) int {
	t.Helper()
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions
		WHERE company_id=$1 AND proposal_id=$2`, companyID, proposalID).Scan(&n); err != nil {
		t.Fatalf("count decisions: %v", err)
	}
	return n
}

// newReportingApprovalEvaluationWithoutEvidence persists a scored, calibrated
// evaluation with criterion results but no gate evidence: complete enough to
// look eligible at a glance, incomplete for Phase 6 by construction.
func newReportingApprovalEvaluationWithoutEvidence(t *testing.T, d *db.DB, companyID int64, contentDigest string) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := d.SaveEvaluation(ctx, db.EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    contentDigest,
		RubricRevision:   reportingApprovalRubric(fmt.Sprintf("noev:%d", companyID)),
		SubjectIdentity:  reportingApprovalSubject,
		ReviewerIdentity: reportingApprovalReviewer,
		Calibration:      db.EvaluationCalibrationPassed,
		Status:           db.EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation: %v", err)
	}
	if err := d.SaveCriterionResults(ctx, id, []db.CriterionResultRow{
		{CriterionID: "accuracy", CasesTotal: 2, CasesPassed: 2, CasesFailed: 0},
	}); err != nil {
		t.Fatalf("SaveCriterionResults: %v", err)
	}
	return id
}

func TestReportingProposalApprovalRejectsIneligibleAndWithdrawnEvaluation(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	company := newReportingOwnerServerCompany(t, d)
	_, uid := reportingApprovalNewOwner(t, d, company)
	token := reportingApprovalToken(t, s, uid)
	ctx := context.Background()

	approve := func(t *testing.T, proposalID int64) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		s.reportingProposalDecide(db.ReportingProposalActionApprove)(w,
			reportingApprovalRequest(t, http.MethodPost,
				fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", proposalID, company),
				map[string]any{"expected_current_id": 0}, token,
				map[string]string{"id": fmt.Sprint(proposalID)}))
		return w
	}

	// No evidence: an evaluation row and results exist, but eligibility fails
	// closed instead of treating the missing document as "not yet".
	noEvidenceModel := reportingApprovalBaseProposal(company, nil,
		[]reportlearning.ProposalFeedback{newReportingApprovalFeedback(t, d, company)})
	noEvidenceEval := newReportingApprovalEvaluationWithoutEvidence(t, d, company, noEvidenceModel.ContentDigest)
	noEvidenceModel.Evaluation = reportlearning.EvaluationRef{
		EvaluationID:     noEvidenceEval,
		ContentDigest:    noEvidenceModel.ContentDigest,
		RubricRevision:   reportingApprovalRubric(fmt.Sprintf("noev:%d", company)),
		SubjectIdentity:  reportingApprovalSubject,
		ReviewerIdentity: reportingApprovalReviewer,
		Calibration:      db.EvaluationCalibrationPassed,
		Status:           db.EvaluationStatusScored,
		HardGatesPassed:  true,
	}
	bound, err := reportlearning.NewProposal(noEvidenceModel)
	if err != nil {
		t.Fatalf("NewProposal(no evidence): %v", err)
	}
	noEvidence := saveReportingApprovalProposal(t, d, company, bound)
	if w := approve(t, noEvidence.ID); w.Code != http.StatusConflict {
		t.Fatalf("approve without evidence status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if moved, err := d.CurrentReportingProposal(ctx, company); err != nil || moved != nil {
		t.Fatalf("current after refused approval = %+v, %v; want baseline", moved, err)
	}
	if n := reportingApprovalDecisionCount(t, d, company, noEvidence.ID); n != 0 {
		t.Fatalf("refused approval wrote %d decisions", n)
	}

	// Withdrawn source: the evaluation is deleted after the proposal was
	// persisted. The decision transaction must refuse, not approve against a
	// source that no longer exists.
	withdrawnModel := newReportingApprovalProposal(t, d, company, nil)
	withdrawn := saveReportingApprovalProposal(t, d, company, withdrawnModel)
	if _, err := d.Exec(`DELETE FROM reporting_evaluations WHERE id=$1`, withdrawnModel.Evaluation.EvaluationID); err != nil {
		t.Fatalf("withdraw evaluation: %v", err)
	}
	if w := approve(t, withdrawn.ID); w.Code != http.StatusConflict {
		t.Fatalf("approve withdrawn source status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if moved, err := d.CurrentReportingProposal(ctx, company); err != nil || moved != nil {
		t.Fatalf("current after withdrawn approval = %+v, %v; want baseline", moved, err)
	}

	// Withdrawn supporting feedback: the evaluation is intact, but the linked
	// feedback row is gone. Approval must refuse rather than treat the support
	// as optional.
	feedbackWithdrawnModel := newReportingApprovalProposal(t, d, company, nil)
	feedbackWithdrawn := saveReportingApprovalProposal(t, d, company, feedbackWithdrawnModel)
	if _, err := d.Exec(`DELETE FROM report_feedback WHERE id=$1`, feedbackWithdrawnModel.Feedback[0].ID); err != nil {
		t.Fatalf("withdraw feedback: %v", err)
	}
	if w := approve(t, feedbackWithdrawn.ID); w.Code != http.StatusConflict {
		t.Fatalf("approve withdrawn feedback status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if moved, err := d.CurrentReportingProposal(ctx, company); err != nil || moved != nil {
		t.Fatalf("current after withdrawn feedback approval = %+v, %v; want baseline", moved, err)
	}
}

func TestVerifyReportingProposalBindsModelAndPersistedEvaluation(t *testing.T) {
	_, d := newReportingOwnerTestServer(t)
	company := newReportingOwnerServerCompany(t, d)
	ctx := context.Background()

	model := newReportingApprovalProposal(t, d, company, nil)
	stored := saveReportingApprovalProposal(t, d, company, model)
	got, err := verifyReportingProposal(ctx, d, stored)
	if err != nil {
		t.Fatalf("verifyReportingProposal: %v", err)
	}
	if got.ContentDigest != stored.ContentDigest || got.ProposalDigest != stored.ProposalDigest {
		t.Fatalf("verified model digests = %q/%q, row = %q/%q",
			got.ContentDigest, got.ProposalDigest, stored.ContentDigest, stored.ProposalDigest)
	}

	// A model that asserts a reviewer the persisted evaluation never had is
	// rejected even though the proposal digest is internally consistent.
	lying := newReportingApprovalProposal(t, d, company, nil)
	lying.Evaluation.ReviewerIdentity = "reviewer:client-claim"
	lying.ProposalDigest = lying.ComputeProposalDigest()
	bound, err := reportlearning.NewProposal(lying)
	if err != nil {
		t.Fatalf("NewProposal(lie): %v", err)
	}
	lyingStored := saveReportingApprovalProposal(t, d, company, bound)
	if _, err := verifyReportingProposal(ctx, d, lyingStored); !errors.Is(err, db.ErrReportingProposalEvaluationMismatch) {
		t.Fatalf("reviewer lie error = %v, want ErrReportingProposalEvaluationMismatch", err)
	}

	// An unknown baseline evaluation is an unknown source, not an optional one.
	unknownBase := newReportingApprovalProposal(t, d, company, nil)
	unknownBase.Evaluation.BaselineEvalID = 1 << 50
	unknownBase.ProposalDigest = unknownBase.ComputeProposalDigest()
	bound, err = reportlearning.NewProposal(unknownBase)
	if err != nil {
		t.Fatalf("NewProposal(unknown baseline): %v", err)
	}
	baseStored := saveReportingApprovalProposal(t, d, company, bound)
	if _, err := verifyReportingProposal(ctx, d, baseStored); !errors.Is(err, ErrReportingProposalUnknownSource) {
		t.Fatalf("unknown baseline error = %v, want ErrReportingProposalUnknownSource", err)
	}

	// A supporting feedback id with no persisted row is a withdrawn source, not
	// optional metadata, even though the proposal digest is self-consistent.
	missingFeedback := newReportingApprovalProposal(t, d, company, nil)
	missingFeedback.Feedback = []reportlearning.ProposalFeedback{{
		ID: 1 << 50, SnapshotID: 1, Category: db.FeedbackCategoryClarity, Summary: "No such feedback.",
	}}
	missingFeedback.ProposalDigest = missingFeedback.ComputeProposalDigest()
	bound, err = reportlearning.NewProposal(missingFeedback)
	if err != nil {
		t.Fatalf("NewProposal(missing feedback): %v", err)
	}
	if _, err := verifyReportingProposal(ctx, d, saveReportingApprovalProposal(t, d, company, bound)); !errors.Is(err, ErrReportingProposalUnknownSource) {
		t.Fatalf("missing feedback error = %v, want ErrReportingProposalUnknownSource", err)
	}

	// Supporting feedback from another company's task cannot lend support here.
	otherCompany := newReportingOwnerServerCompany(t, d)
	crossFeedback := newReportingApprovalProposal(t, d, company, nil)
	crossFeedback.Feedback = []reportlearning.ProposalFeedback{newReportingApprovalFeedback(t, d, otherCompany)}
	crossFeedback.ProposalDigest = crossFeedback.ComputeProposalDigest()
	bound, err = reportlearning.NewProposal(crossFeedback)
	if err != nil {
		t.Fatalf("NewProposal(cross-company feedback): %v", err)
	}
	if _, err := verifyReportingProposal(ctx, d, saveReportingApprovalProposal(t, d, company, bound)); !errors.Is(err, ErrReportingProposalUnknownSource) {
		t.Fatalf("cross-company feedback error = %v, want ErrReportingProposalUnknownSource", err)
	}

	// A task with several operator-approved companies is ambiguous; the source
	// cannot be attributed to one audience.
	ambiguousFeedback := newReportingApprovalProposal(t, d, company, nil)
	ambiguousFeedback.Feedback = []reportlearning.ProposalFeedback{
		seedReportingApprovalFeedback(t, d, []int64{company, otherCompany}),
	}
	ambiguousFeedback.ProposalDigest = ambiguousFeedback.ComputeProposalDigest()
	bound, err = reportlearning.NewProposal(ambiguousFeedback)
	if err != nil {
		t.Fatalf("NewProposal(ambiguous feedback): %v", err)
	}
	if _, err := verifyReportingProposal(ctx, d, saveReportingApprovalProposal(t, d, company, bound)); !errors.Is(err, ErrReportingProposalUnknownSource) {
		t.Fatalf("ambiguous feedback error = %v, want ErrReportingProposalUnknownSource", err)
	}

	// The stored model may not assert a snapshot or category the persisted
	// feedback does not have.
	snapshotLie := newReportingApprovalProposal(t, d, company, nil)
	snapshotLie.Feedback[0].SnapshotID++
	snapshotLie.ProposalDigest = snapshotLie.ComputeProposalDigest()
	bound, err = reportlearning.NewProposal(snapshotLie)
	if err != nil {
		t.Fatalf("NewProposal(snapshot lie): %v", err)
	}
	if _, err := verifyReportingProposal(ctx, d, saveReportingApprovalProposal(t, d, company, bound)); !errors.Is(err, db.ErrReportingProposalTampered) {
		t.Fatalf("snapshot lie error = %v, want ErrReportingProposalTampered", err)
	}

	categoryLie := newReportingApprovalProposal(t, d, company, nil)
	categoryLie.Feedback[0].Category = db.FeedbackCategoryAccuracy
	categoryLie.ProposalDigest = categoryLie.ComputeProposalDigest()
	bound, err = reportlearning.NewProposal(categoryLie)
	if err != nil {
		t.Fatalf("NewProposal(category lie): %v", err)
	}
	if _, err := verifyReportingProposal(ctx, d, saveReportingApprovalProposal(t, d, company, bound)); !errors.Is(err, db.ErrReportingProposalTampered) {
		t.Fatalf("category lie error = %v, want ErrReportingProposalTampered", err)
	}

	// A persisted category/verdict pair the vocabulary does not allow is not
	// valid support (the database CHECK admits the individual values).
	invalidVerdict := newReportingApprovalProposal(t, d, company, nil)
	invalidStored := saveReportingApprovalProposal(t, d, company, invalidVerdict)
	if _, err := d.Exec(`UPDATE report_feedback SET verdict='pass' WHERE id=$1`, invalidVerdict.Feedback[0].ID); err != nil {
		t.Fatalf("invalidate feedback verdict: %v", err)
	}
	if _, err := verifyReportingProposal(ctx, d, invalidStored); !errors.Is(err, ErrReportingProposalUnknownSource) {
		t.Fatalf("invalid verdict error = %v, want ErrReportingProposalUnknownSource", err)
	}

	// Withdrawal after storage: deleting the source row (as snapshot deletion
	// does by cascade) invalidates the proposal.
	withdrawnFeedback := newReportingApprovalProposal(t, d, company, nil)
	withdrawnStored := saveReportingApprovalProposal(t, d, company, withdrawnFeedback)
	if _, err := d.Exec(`DELETE FROM report_feedback WHERE id=$1`, withdrawnFeedback.Feedback[0].ID); err != nil {
		t.Fatalf("withdraw feedback: %v", err)
	}
	if _, err := verifyReportingProposal(ctx, d, withdrawnStored); !errors.Is(err, ErrReportingProposalUnknownSource) {
		t.Fatalf("withdrawn feedback error = %v, want ErrReportingProposalUnknownSource", err)
	}

	// A nil proposal never verifies.
	if _, err := verifyReportingProposal(ctx, d, nil); !errors.Is(err, db.ErrReportingProposalInvalid) {
		t.Fatalf("nil proposal error = %v, want ErrReportingProposalInvalid", err)
	}
}
