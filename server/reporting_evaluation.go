package server

// Owner-started independent evaluation workflow (Phase 8B).
//
// POST /api/reporting/evaluations?company_id=<id> takes a reporting proposal
// draft with no evaluation reference, validates and binds its references,
// freezes its canonical bytes plus the rubric, held-out corpus, server-owned
// reviewer identity and comparison controls, and runs calibration and all 100
// held-out cases through the independent reviewer. Baseline and candidate
// evaluations are persisted with their evidence, then compared with the shared
// evaluation input id and separate output digests. A stable run id (keyed by
// company + idempotency key) makes retries return the same result and rejects a
// changed draft under the same key.
//
// GET /api/reporting/evaluations/{id}?company_id=<id> returns the run status,
// both evaluation records, their gates/criteria, and the persisted comparison.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/internal/reportlearning/evaluation"
	"github.com/blackdragon/blackdragon/server/perm"
)

const (
	maxReportingEvaluationBody   = 4 << 20
	maxReportingEvaluationKey    = 256
	maxReportingEvaluationField  = 512
	maxReportingEvaluationReason = 2048
	reportingEvaluationDeadline  = 2 * time.Minute
)

type reportingEvaluationControlsRequest struct {
	FixtureID      string `json:"fixture_id"`
	SubjectConfig  string `json:"subject_config"`
	ResourceBudget string `json:"resource_budget"`
	Seed           *int64 `json:"seed"`
	Renderer       string `json:"renderer"`
}

type reportingEvaluationRequest struct {
	IdempotencyKey      string                             `json:"idempotency_key"`
	Draft               reportlearning.Proposal            `json:"draft"`
	SubjectIdentity     string                             `json:"subject_identity,omitempty"`
	ImprovementTarget   string                             `json:"improvement_target"`
	AcceptableVariation string                             `json:"acceptable_variation"`
	Controls            reportingEvaluationControlsRequest `json:"controls"`
}

func (s *Server) registerReportingEvaluationRoutes(mux *apiMux) {
	s.handle(mux, "POST /api/reporting/evaluations", perm.Authenticated, s.reportingEvaluationStart)
	s.handle(mux, "GET /api/reporting/evaluations/{id}", perm.Authenticated, s.reportingEvaluationGet)
}

func (s *Server) reportingReviewerForEvaluation() evaluation.ReportReviewer {
	if s != nil && s.reportingReviewer != nil {
		return s.reportingReviewer
	}
	return evaluation.DeterministicReviewer{}
}

func (s *Server) reportingCorpusRootPath() string {
	if s != nil && strings.TrimSpace(s.reportingEvaluationCorpusRoot) != "" {
		return strings.TrimSpace(s.reportingEvaluationCorpusRoot)
	}
	if env := strings.TrimSpace(os.Getenv("BLACKDRAGON_REPORT_EVALUATION_CORPUS")); env != "" {
		return env
	}
	return filepath.Join("testdata", "reporting")
}

func decodeReportingEvaluationRequest(w http.ResponseWriter, r *http.Request) (reportingEvaluationRequest, error) {
	var req reportingEvaluationRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportingEvaluationBody))
	if err != nil {
		return req, errors.New("invalid evaluation request body")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, errors.New("invalid evaluation request document")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return req, errors.New("trailing data after evaluation request")
	}
	return req, nil
}

func reportingEvaluationTextField(name, value string, max int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	if len(value) > max || strings.ContainsAny(value, "\r\n\t") {
		return "", fmt.Errorf("%s is invalid", name)
	}
	return value, nil
}

func reportingEvaluationControls(c reportingEvaluationControlsRequest, reviewerIdentity string) (evaluation.Controls, error) {
	trim := func(name, v string) (string, error) {
		v = strings.TrimSpace(v)
		if len(v) > maxReportingEvaluationField || strings.ContainsAny(v, "\r\n\t") {
			return "", fmt.Errorf("controls.%s is invalid", name)
		}
		return v, nil
	}
	var out evaluation.Controls
	var err error
	if out.FixtureID, err = trim("fixture_id", c.FixtureID); err != nil {
		return out, err
	}
	if out.SubjectConfig, err = trim("subject_config", c.SubjectConfig); err != nil {
		return out, err
	}
	if out.ResourceBudget, err = trim("resource_budget", c.ResourceBudget); err != nil {
		return out, err
	}
	if out.Renderer, err = trim("renderer", c.Renderer); err != nil {
		return out, err
	}
	if c.Seed != nil {
		seed := *c.Seed
		out.Seed = &seed
	}
	// The reviewer identity is server-owned, never client-supplied.
	out.Judge = reviewerIdentity
	return out, nil
}

func reportingEvaluationTextChanges(draft reportlearning.Proposal) []evaluation.TextChange {
	out := make([]evaluation.TextChange, 0, len(draft.Changes))
	for _, ch := range draft.Changes {
		out = append(out, evaluation.TextChange{Before: ch.Before, After: ch.After})
	}
	return out
}

func (s *Server) reportingEvaluationStart(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	owner, ok := s.requireReportingOwner(w, r, companyID)
	if !ok {
		return
	}
	req, err := decodeReportingEvaluationRequest(w, r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	key := strings.TrimSpace(req.IdempotencyKey)
	if key == "" || len(key) > maxReportingEvaluationKey {
		writeErr(w, 400, "idempotency_key must be 1..256 bytes")
		return
	}
	if req.Draft.CompanyID != 0 && req.Draft.CompanyID != companyID {
		writeErr(w, 403, "draft audience does not match the authorized company")
		return
	}
	req.Draft.CompanyID = companyID
	if len(req.Draft.ID) > maxReportingProposalID {
		writeErr(w, 400, "proposal id is too long")
		return
	}
	if req.Draft.Evaluation != (reportlearning.EvaluationRef{}) {
		writeErr(w, 422, "an evaluation draft must not contain an evaluation reference")
		return
	}
	reviewer := s.reportingReviewerForEvaluation()
	reviewerID := strings.TrimSpace(reviewer.Identity())
	if reviewerID == "" || len(reviewerID) > maxReportingEvaluationField || strings.ContainsAny(reviewerID, "\r\n\t") {
		writeErr(w, 503, "no independent reviewer is available")
		return
	}
	subject, err := reportingEvaluationTextField("subject_identity", req.SubjectIdentity, maxReportingEvaluationField)
	if err != nil {
		if strings.TrimSpace(req.SubjectIdentity) == "" {
			subject = "owner:" + owner.Username
		} else {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if subject == reviewerID {
		s.auditReportingDenial(r, "self_review_rejected")
		writeErr(w, 422, "subject and reviewer identities must be distinct")
		return
	}
	if len([]rune(subject)) > maxReportingEvaluationField || strings.ContainsAny(subject, "\r\n\t") {
		writeErr(w, 400, "subject_identity is invalid")
		return
	}
	target, err := reportingEvaluationTextField("improvement_target", req.ImprovementTarget, maxReportingEvaluationReason)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	variation, err := reportingEvaluationTextField("acceptable_variation", req.AcceptableVariation, maxReportingEvaluationReason)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	controls, err := reportingEvaluationControls(req.Controls, reviewerID)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.bindReportingDraftFields(r.Context(), companyID, &req.Draft); err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	normalized, err := reportlearning.NewProposalDraft(req.Draft)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	draftBytes, err := normalized.CanonicalDraftBytes()
	if err != nil {
		writeErr(w, 500, "cannot freeze evaluation draft")
		return
	}
	draftDigest := reportingProposalBytesDigest(draftBytes)

	allFixtures, err := evaluation.LoadFixtures(s.reportingCorpusRootPath())
	if err != nil {
		writeErr(w, 503, "evaluation corpus is unavailable")
		return
	}
	heldout := allFixtures.HeldoutFixtures()
	if len(heldout.Fixtures) != 100 {
		writeErr(w, 503, "evaluation corpus is incomplete")
		return
	}
	baselineReports := evaluation.BaselineReports(heldout)
	candidateReports := evaluation.CandidateReports(heldout, reportingEvaluationTextChanges(normalized))
	baselineDigest, err := evaluation.CorpusOutputDigest(heldout, baselineReports)
	if err != nil {
		writeErr(w, 503, "evaluation corpus is invalid")
		return
	}
	candidateDigest, err := evaluation.CorpusOutputDigest(heldout, candidateReports)
	if err != nil {
		writeErr(w, 503, "evaluation corpus is invalid")
		return
	}
	rubric := evaluation.DefaultRubric
	rubricHash := rubric.Digest()
	rubricRevision := rubric.Revision + "@sha256:" + rubricHash
	controlsJSON, err := json.Marshal(controls)
	if err != nil {
		writeErr(w, 500, "cannot encode evaluation controls")
		return
	}
	inputID := evaluation.EvaluationInputID(normalized.ContentDigest, baselineDigest, rubricRevision, reviewerID)
	run, created, err := s.m.pg.CreateOrGetEvaluationRun(r.Context(), db.EvaluationRunInput{
		CompanyID:             companyID,
		IdempotencyKey:        key,
		DraftJSON:             draftBytes,
		DraftDigest:           draftDigest,
		ContentDigest:         normalized.ContentDigest,
		EvaluationInputID:     inputID,
		BaselineOutputDigest:  baselineDigest,
		CandidateOutputDigest: candidateDigest,
		RubricRevision:        rubricRevision,
		RubricHash:            rubricHash,
		CorpusID:              evaluation.HeldoutCorpusID,
		CorpusDigest:          baselineDigest,
		CorpusCases:           len(heldout.Fixtures),
		ReviewerIdentity:      reviewerID,
		SubjectIdentity:       subject,
		Controls:              controlsJSON,
		ImprovementTarget:     target,
		AcceptableVariation:   variation,
		CreatedBy:             owner.Username,
	})
	if err != nil {
		switch {
		case errors.Is(err, db.ErrEvaluationSelfReview):
			s.auditReportingDenial(r, "self_review_rejected")
			writeErr(w, 422, "subject and reviewer identities must be distinct")
		case errors.Is(err, db.ErrEvaluationRunConflict):
			writeErr(w, 409, "idempotency_key was already used with different frozen inputs")
		case errors.Is(err, db.ErrEvaluationRunInvalid):
			writeErr(w, 400, err.Error())
		default:
			writeErr(w, 500, "cannot start reporting evaluation")
		}
		return
	}
	if created {
		ctx, cancel := context.WithTimeout(r.Context(), reportingEvaluationDeadline)
		defer cancel()
		run, err = s.executeReportingEvaluation(ctx, run, reviewer, allFixtures, baselineReports, candidateReports)
		if err != nil {
			writeErr(w, 500, "reporting evaluation failed")
			return
		}
		view, verr := s.reportingEvaluationView(r.Context(), companyID, run)
		if verr != nil {
			writeErr(w, 500, "cannot load reporting evaluation result")
			return
		}
		writeJSON(w, 201, view)
		return
	}
	view, verr := s.reportingEvaluationView(r.Context(), companyID, run)
	if verr != nil {
		writeErr(w, 500, "cannot load reporting evaluation result")
		return
	}
	writeJSON(w, 200, view)
}

// executeReportingEvaluation runs the deterministic workflow and persists both
// evaluations, their evidence, the comparison and the final run status. Every
// outcome that is an evaluation result (blocked, unavailable, failed) is
// persisted; only infrastructure/persistence errors are returned to the HTTP
// layer.
func (s *Server) executeReportingEvaluation(ctx context.Context, run *db.EvaluationRun, reviewer evaluation.ReportReviewer, allFixtures evaluation.FixtureSet, baselineReports, candidateReports [][]byte) (*db.EvaluationRun, error) {
	result, evalErr := evaluation.EvaluateCorpus(reviewer, evaluation.DefaultRubric, allFixtures, baselineReports, candidateReports)
	if evalErr != nil {
		calibration := result.Calibration.State
		if !db.ValidEvaluationCalibration(calibration) {
			calibration = db.EvaluationCalibrationUnknown
		}
		status := db.EvaluationRunStatusUnavailable
		reason := "reviewer_unavailable"
		if errors.Is(evalErr, evaluation.ErrObservationInvalid) || errors.Is(evalErr, evaluation.ErrEvidencePassCondition) {
			status = db.EvaluationRunStatusBlocked
			reason = "criteria_invalid"
		} else if !errors.Is(evalErr, evaluation.ErrReviewerUnavailable) {
			status = db.EvaluationRunStatusFailed
			reason = "evaluation_failed"
		}
		evalStatus := db.EvaluationStatusUnavailable
		if status == db.EvaluationRunStatusBlocked {
			evalStatus = db.EvaluationStatusBlocked
		} else if status == db.EvaluationRunStatusFailed {
			evalStatus = db.EvaluationStatusFailed
		}
		id, saveErr := s.m.pg.SaveEvaluation(ctx, db.EvaluationRecord{
			CompanyID:        run.CompanyID,
			ContentDigest:    run.CandidateOutputDigest,
			RubricRevision:   run.RubricRevision,
			SubjectIdentity:  run.SubjectIdentity,
			ReviewerIdentity: run.ReviewerIdentity,
			Calibration:      calibration,
			Status:           evalStatus,
		})
		if saveErr != nil {
			updated, uerr := s.failReportingEvaluationRun(ctx, run, db.EvaluationRunStatusFailed, calibration, "persistence_failed", nil, nil, saveErr)
			if uerr != nil {
				return nil, uerr
			}
			return updated, saveErr
		}
		updated, uerr := s.failReportingEvaluationRun(ctx, run, status, calibration, reason, nil, &id, nil)
		if uerr != nil {
			return nil, uerr
		}
		return updated, nil
	}

	calibration := result.Calibration.State
	if !db.ValidEvaluationCalibration(calibration) {
		calibration = db.EvaluationCalibrationUnknown
	}
	baselineStatus := db.EvaluationStatusScored
	candidateStatus := db.EvaluationStatusScored
	runStatus := db.EvaluationRunStatusScored
	reason := ""
	if calibration != db.EvaluationCalibrationPassed {
		if calibration == db.EvaluationCalibrationFailed {
			baselineStatus, candidateStatus, runStatus, reason = db.EvaluationStatusBlocked, db.EvaluationStatusBlocked, db.EvaluationRunStatusBlocked, "calibration_failed"
		} else {
			baselineStatus, candidateStatus, runStatus, reason = db.EvaluationStatusUnavailable, db.EvaluationStatusUnavailable, db.EvaluationRunStatusUnavailable, "calibration_unknown"
		}
	} else {
		for _, g := range result.Gates.Gates[:7] {
			switch g.State {
			case evaluation.GateFail:
				candidateStatus, runStatus, reason = db.EvaluationStatusBlocked, db.EvaluationRunStatusBlocked, "hard_gate_failed"
			case evaluation.GateUnknown:
				if runStatus == db.EvaluationRunStatusScored {
					candidateStatus, runStatus, reason = db.EvaluationStatusUnavailable, db.EvaluationRunStatusUnavailable, "hard_gate_unavailable"
				}
			}
		}
	}

	controls := evaluation.Controls{}
	if err := json.Unmarshal(run.Controls, &controls); err != nil {
		controls = evaluation.Controls{Judge: run.ReviewerIdentity}
	}
	controls.Judge = run.ReviewerIdentity

	baselineSpec := evaluation.CorpusEvaluationSpec{
		CompanyID:         run.CompanyID,
		Rubric:            evaluation.DefaultRubric,
		SubjectIdentity:   run.SubjectIdentity,
		ReviewerIdentity:  run.ReviewerIdentity,
		CandidateAsset:    "heldout-baseline",
		CandidateRevision: "baseline@" + run.ContentDigest,
		OutputDigest:      result.Baseline.OutputDigest,
		Calibration:       calibration,
		Status:            baselineStatus,
		CorpusID:          result.CorpusID,
		CorpusDigest:      result.CorpusDigest,
		CorpusCases:       result.Cases,
		Gates:             result.Baseline.Gates,
		Criteria:          result.Baseline.Criteria,
	}
	baselineID, err := evaluation.PersistCorpusEvaluation(ctx, s.m.pg, baselineSpec)
	if err != nil {
		updated, uerr := s.failReportingEvaluationRun(ctx, run, db.EvaluationRunStatusFailed, calibration, "persistence_failed", nil, nil, err)
		if uerr != nil {
			return nil, uerr
		}
		return updated, err
	}
	candidateSpec := evaluation.CorpusEvaluationSpec{
		CompanyID:         run.CompanyID,
		Rubric:            evaluation.DefaultRubric,
		SubjectIdentity:   run.SubjectIdentity,
		ReviewerIdentity:  run.ReviewerIdentity,
		CandidateAsset:    "reporting-draft",
		CandidateRevision: "draft@" + run.DraftDigest,
		OutputDigest:      result.Candidate.OutputDigest,
		Calibration:       calibration,
		Status:            candidateStatus,
		CorpusID:          result.CorpusID,
		CorpusDigest:      result.CorpusDigest,
		CorpusCases:       result.Cases,
		Gates:             result.Gates,
		Criteria:          result.Candidate.Criteria,
	}
	candidateID, err := evaluation.PersistCorpusEvaluation(ctx, s.m.pg, candidateSpec)
	if err != nil {
		updated, uerr := s.failReportingEvaluationRun(ctx, run, db.EvaluationRunStatusFailed, calibration, "persistence_failed", &baselineID, nil, err)
		if uerr != nil {
			return nil, uerr
		}
		return updated, err
	}
	// Link both evaluations to the run before persisting the paired comparison:
	// the storage layer verifies explicit pairs against this run row.
	if err := s.m.pg.UpdateEvaluationRun(ctx, run.CompanyID, run.ID, db.EvaluationRunResult{
		Calibration:           calibration,
		Status:                runStatus,
		ReasonCode:            reason,
		BaselineEvaluationID:  &baselineID,
		CandidateEvaluationID: &candidateID,
	}); err != nil {
		return nil, err
	}

	baselineEval := evaluation.Evaluation{
		ID:                baselineID,
		CompanyID:         run.CompanyID,
		ContentDigest:     result.Baseline.OutputDigest,
		RubricRevision:    run.RubricRevision,
		EvaluationInputID: run.EvaluationInputID,
		OutputDigest:      result.Baseline.OutputDigest,
		Controls:          controls,
		Criteria:          evaluation.CriterionResultRows(result.Baseline.Criteria),
	}
	candidateEval := evaluation.Evaluation{
		ID:                candidateID,
		CompanyID:         run.CompanyID,
		ContentDigest:     result.Candidate.OutputDigest,
		RubricRevision:    run.RubricRevision,
		EvaluationInputID: run.EvaluationInputID,
		OutputDigest:      result.Candidate.OutputDigest,
		Controls:          controls,
		Criteria:          evaluation.CriterionResultRows(result.Candidate.Criteria),
	}
	cmp, err := evaluation.Compare(baselineEval, candidateEval)
	if err != nil {
		updated, uerr := s.failReportingEvaluationRun(ctx, run, db.EvaluationRunStatusFailed, calibration, "comparison_failed", &baselineID, &candidateID, err)
		if uerr != nil {
			return nil, uerr
		}
		return updated, err
	}
	if err := cmp.Persist(ctx, s.m.pg); err != nil {
		updated, uerr := s.failReportingEvaluationRun(ctx, run, db.EvaluationRunStatusFailed, calibration, "comparison_persistence_failed", &baselineID, &candidateID, err)
		if uerr != nil {
			return nil, uerr
		}
		return updated, err
	}
	// The run row was linked before the comparison write; reload the final
	// state (including completed_at).
	return s.m.pg.GetEvaluationRun(ctx, run.CompanyID, run.ID)
}

func (s *Server) failReportingEvaluationRun(ctx context.Context, run *db.EvaluationRun, status, calibration, reason string, baselineID, candidateID *int64, cause error) (*db.EvaluationRun, error) {
	res := db.EvaluationRunResult{
		Calibration:           calibration,
		Status:                status,
		ReasonCode:            reason,
		BaselineEvaluationID:  baselineID,
		CandidateEvaluationID: candidateID,
	}
	if err := s.m.pg.UpdateEvaluationRun(ctx, run.CompanyID, run.ID, res); err != nil {
		if cause != nil {
			return nil, cause
		}
		return nil, err
	}
	updated, err := s.m.pg.GetEvaluationRun(ctx, run.CompanyID, run.ID)
	if err != nil {
		return nil, err
	}
	if cause != nil {
		return updated, cause
	}
	return updated, nil
}

func (s *Server) reportingEvaluationGet(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireReportingOwner(w, r, companyID); !ok {
		return
	}
	rawID := strings.TrimSpace(r.PathValue("id"))
	id, err := parseInt64Strict(rawID)
	if err != nil || id <= 0 {
		writeErr(w, 400, "evaluation id must be a positive integer")
		return
	}
	run, err := s.m.pg.GetEvaluationRun(r.Context(), companyID, id)
	if err != nil {
		writeErr(w, 500, "cannot load reporting evaluation")
		return
	}
	if run == nil {
		writeErr(w, 404, "no such evaluation in this company")
		return
	}
	view, err := s.reportingEvaluationView(r.Context(), companyID, run)
	if err != nil {
		writeErr(w, 500, "cannot load reporting evaluation result")
		return
	}
	writeJSON(w, 200, view)
}

func parseInt64Strict(raw string) (int64, error) {
	if raw == "" {
		return 0, fmt.Errorf("empty")
	}
	var n int64
	_, err := fmt.Sscan(raw, &n)
	if err != nil {
		return 0, err
	}
	// Reject non-canonical forms such as "12x", " 12", "1e3".
	if fmt.Sprint(n) != raw {
		return 0, fmt.Errorf("not canonical")
	}
	return n, nil
}

type reportingEvaluationCriterionView struct {
	CriterionID      string `json:"criterion_id"`
	CasesTotal       int    `json:"cases_total"`
	CasesPassed      int    `json:"cases_passed"`
	CasesFailed      int    `json:"cases_failed"`
	FirstRunFailures int    `json:"first_run_failures"`
	FailureDetail    string `json:"failure_detail,omitempty"`
}

type reportingEvaluationSideView struct {
	Role              string                             `json:"role"`
	EvaluationID      int64                              `json:"evaluation_id"`
	Status            string                             `json:"status"`
	Calibration       string                             `json:"calibration"`
	ContentDigest     string                             `json:"content_digest"`
	RubricRevision    string                             `json:"rubric_revision"`
	SubjectIdentity   string                             `json:"subject_identity"`
	ReviewerIdentity  string                             `json:"reviewer_identity"`
	CandidateAsset    string                             `json:"candidate_asset,omitempty"`
	CandidateRevision string                             `json:"candidate_revision,omitempty"`
	Corpus            *db.EvaluationCorpusEvidence       `json:"corpus,omitempty"`
	Gates             []db.EvaluationControl             `json:"gates"`
	Criteria          []reportingEvaluationCriterionView `json:"criteria"`
	EvidencePresent   bool                               `json:"evidence_present"`
}

type reportingEvaluationComparisonView struct {
	CriterionID           string `json:"criterion_id"`
	BaselinePassed        int    `json:"baseline_passed"`
	CandidatePassed       int    `json:"candidate_passed"`
	CasesTotal            int    `json:"cases_total"`
	RenderingErrors       int    `json:"rendering_errors"`
	FallbackCount         int    `json:"fallback_count"`
	PersistenceFailures   int    `json:"persistence_failures"`
	EvaluationInputID     string `json:"evaluation_input_id,omitempty"`
	BaselineOutputDigest  string `json:"baseline_output_digest,omitempty"`
	CandidateOutputDigest string `json:"candidate_output_digest,omitempty"`
}

func (s *Server) reportingEvaluationSideView(ctx context.Context, companyID int64, role string, evaluationID *int64) (*reportingEvaluationSideView, error) {
	if evaluationID == nil || *evaluationID <= 0 {
		return nil, nil
	}
	rec, criteria, err := s.m.pg.GetEvaluation(ctx, *evaluationID)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.CompanyID != companyID {
		return nil, nil
	}
	view := &reportingEvaluationSideView{
		Role:             role,
		EvaluationID:     rec.ID,
		Status:           rec.Status,
		Calibration:      rec.Calibration,
		ContentDigest:    rec.ContentDigest,
		RubricRevision:   rec.RubricRevision,
		SubjectIdentity:  rec.SubjectIdentity,
		ReviewerIdentity: rec.ReviewerIdentity,
		Gates:            []db.EvaluationControl{},
		Criteria:         []reportingEvaluationCriterionView{},
	}
	for _, row := range criteria {
		view.Criteria = append(view.Criteria, reportingEvaluationCriterionView{
			CriterionID:      row.CriterionID,
			CasesTotal:       row.CasesTotal,
			CasesPassed:      row.CasesPassed,
			CasesFailed:      row.CasesFailed,
			FirstRunFailures: row.FirstRunFailures,
			FailureDetail:    row.FailureDetail,
		})
	}
	ev, err := s.m.pg.GetEvaluationEvidence(ctx, companyID, rec.ID)
	if err != nil {
		return nil, err
	}
	if ev != nil {
		view.EvidencePresent = true
		view.Gates = append(view.Gates, ev.Controls...)
		view.CriteriaAsset(ev)
	}
	return view, nil
}

// CriteriaAsset attaches the non-criteria evidence bindings to the side view.
func (v *reportingEvaluationSideView) CriteriaAsset(ev *db.EvaluationEvidence) {
	if v == nil || ev == nil {
		return
	}
	corpus := ev.Corpus
	v.Corpus = &corpus
	v.CandidateAsset = ev.CandidateAsset
	v.CandidateRevision = ev.CandidateRevision
}

func (s *Server) reportingEvaluationView(ctx context.Context, companyID int64, run *db.EvaluationRun) (map[string]any, error) {
	if run == nil {
		return nil, errors.New("nil evaluation run")
	}
	baseline, err := s.reportingEvaluationSideView(ctx, companyID, "baseline", run.BaselineEvaluationID)
	if err != nil {
		return nil, err
	}
	candidate, err := s.reportingEvaluationSideView(ctx, companyID, "candidate", run.CandidateEvaluationID)
	if err != nil {
		return nil, err
	}
	comparisons := []reportingEvaluationComparisonView{}
	if run.BaselineEvaluationID != nil && run.CandidateEvaluationID != nil {
		rows, err := s.m.pg.ListEvaluationComparisonRows(ctx, *run.BaselineEvaluationID, *run.CandidateEvaluationID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			comparisons = append(comparisons, reportingEvaluationComparisonView{
				CriterionID:           row.CriterionID,
				BaselinePassed:        row.BaselinePassed,
				CandidatePassed:       row.CandidatePassed,
				CasesTotal:            row.CasesTotal,
				RenderingErrors:       row.RenderingErrors,
				FallbackCount:         row.FallbackCount,
				PersistenceFailures:   row.PersistenceFailures,
				EvaluationInputID:     row.EvaluationInputID,
				BaselineOutputDigest:  row.BaselineOutputDigest,
				CandidateOutputDigest: row.CandidateOutputDigest,
			})
		}
	}
	var evaluationID int64
	if run.CandidateEvaluationID != nil {
		evaluationID = *run.CandidateEvaluationID
	}
	var controls any = map[string]any{}
	if len(run.Controls) > 0 {
		var decoded map[string]any
		if json.Unmarshal(run.Controls, &decoded) == nil {
			controls = decoded
		}
	}
	return map[string]any{
		"id":                      run.ID,
		"run_id":                  run.ID,
		"company_id":              run.CompanyID,
		"idempotency_key":         run.IdempotencyKey,
		"status":                  run.Status,
		"calibration":             run.Calibration,
		"reason_code":             run.ReasonCode,
		"draft_digest":            run.DraftDigest,
		"content_digest":          run.ContentDigest,
		"evaluation_input_id":     run.EvaluationInputID,
		"baseline_output_digest":  run.BaselineOutputDigest,
		"candidate_output_digest": run.CandidateOutputDigest,
		"rubric_revision":         run.RubricRevision,
		"rubric_hash":             run.RubricHash,
		"corpus":                  map[string]any{"id": run.CorpusID, "digest": run.CorpusDigest, "cases": run.CorpusCases},
		"reviewer_identity":       run.ReviewerIdentity,
		"subject_identity":        run.SubjectIdentity,
		"controls":                controls,
		"improvement_target":      run.ImprovementTarget,
		"acceptable_variation":    run.AcceptableVariation,
		"created_by":              run.CreatedBy,
		"created_at":              run.CreatedAt,
		"updated_at":              run.UpdatedAt,
		"completed_at":            run.CompletedAt,
		"evaluation_id":           evaluationID,
		"baseline_evaluation_id":  run.BaselineEvaluationID,
		"candidate_evaluation_id": run.CandidateEvaluationID,
		"baseline":                baseline,
		"candidate":               candidate,
		"comparison":              comparisons,
	}, nil
}
