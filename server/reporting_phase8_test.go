package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/internal/reportlearning/evaluation"
)

func newPhase8Server(t *testing.T) (*Server, *db.DB) {
	t.Helper()
	s, d := newReportingOwnerTestServer(t)
	s.loginLimit = newLoginLimiter(time.Now)
	s.pwdLimit = newLoginLimiter(time.Now)
	s.reportingEvaluationCorpusRoot = filepath.Join("..", "testdata", "reporting")
	setReportingOwnerServerVersion(t, s, "0")
	s.pwdVersion.Store(0)
	s.pwdState.Store(pwdReady)
	return s, d
}

func phase8SetRBAC(t *testing.T, d *db.DB, enabled bool) {
	t.Helper()
	previous, had, err := d.GetSetting(settingRBACEnforce)
	if err != nil {
		t.Fatalf("read rbac setting: %v", err)
	}
	t.Cleanup(func() {
		if had {
			_ = d.SetSetting(settingRBACEnforce, previous)
		} else {
			_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, settingRBACEnforce)
		}
	})
	if err := d.SetBool(settingRBACEnforce, enabled); err != nil {
		t.Fatalf("set rbac enforce=%v: %v", enabled, err)
	}
}

func phase8Request(t *testing.T, h http.Handler, method, target string, body any, token string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body == nil {
		rdr = bytes.NewReader(nil)
	} else {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, rdr)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func phase8UniqueName(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

func phase8AdminToken(t *testing.T, s *Server) string {
	t.Helper()
	tok, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatalf("sign legacy admin token: %v", err)
	}
	return tok
}

func phase8GrantOwner(t *testing.T, s *Server, adminToken string, companyID int64, username, password string) int64 {
	t.Helper()
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/owners?company_id=%d", companyID),
		map[string]any{"username": username, "password": password, "display_name": username}, adminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("grant owner status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		UserID         int64 `json:"user_id"`
		AccountCreated bool  `json:"account_created"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.UserID <= 0 {
		t.Fatalf("grant owner response: %s (%v)", rec.Body.String(), err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM users WHERE id=$1`, out.UserID)
	})
	return out.UserID
}

func phase8Login(t *testing.T, s *Server, username, password string) string {
	t.Helper()
	rec := phase8Request(t, s.Handler(), http.MethodPost, "/api/auth/login",
		map[string]any{"username": username, "password": password}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s status=%d body=%s", username, rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("login %s response: %s (%v)", username, rec.Body.String(), err)
	}
	return out.Token
}

func phase8GrantRole(t *testing.T, d *db.DB, userID int64, perms ...string) string {
	t.Helper()
	name := fmt.Sprintf("phase8-role-%d", time.Now().UnixNano())
	role, err := d.UpsertRBACRole("", name, "", db.RBACScopeAssigned, perms)
	if err != nil {
		t.Fatalf("UpsertRBACRole: %v", err)
	}
	t.Cleanup(func() { _ = d.DeleteRBACRole(role.ID) })
	if _, err := d.Exec(`INSERT INTO rbac_user_roles(user_id, role_id) VALUES ($1,$2)`, userID, role.ID); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	return role.ID
}

func phase8DeniedAudits(t *testing.T, d *db.DB, companyID int64, action string) []db.AuditLog {
	t.Helper()
	logs, _, err := d.ListAuditLogs("reporting", "", action, "denied", 500, 0)
	if err != nil {
		t.Fatalf("ListAuditLogs: %v", err)
	}
	var out []db.AuditLog
	for _, l := range logs {
		if l.Detail == nil {
			continue
		}
		if v, ok := l.Detail["company_id"].(float64); ok && int64(v) == companyID {
			out = append(out, l)
		}
	}
	return out
}

func TestPhase8OwnerAdminAndNamedLoginHTTP(t *testing.T) {
	s, d := newPhase8Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)

	aliceName := phase8UniqueName("phase8-alice")
	userID := phase8GrantOwner(t, s, admin, company, aliceName, "owner-password-123")

	// List is an administrator workflow and shows the granted member.
	rec := phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/owners?company_id=%d", company), nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("list owners status=%d body=%s", rec.Code, rec.Body.String())
	}
	var list struct {
		Owners []db.ReportingOwner `json:"owners"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Owners) != 1 || list.Owners[0].UserID != userID {
		t.Fatalf("owner list = %s (%v)", rec.Body.String(), err)
	}

	// The real named login issues uid/pwd/jti and a live user_sessions row.
	token := phase8Login(t, s, aliceName, "owner-password-123")
	claims, ok := parseSessionJWT(token, s.jwtKey)
	if !ok || claims.UID != fmt.Sprint(userID) || claims.ID == "" || claims.Pwd != 0 {
		t.Fatalf("named token claims = %+v ok=%v", claims, ok)
	}
	sess, err := d.GetSession(claims.ID)
	if err != nil || sess == nil || !sess.Active(time.Now()) || sess.UserID != userID {
		t.Fatalf("named session = %+v, %v", sess, err)
	}

	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner proposal list status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Revoking membership takes effect on the next routed request and records
	// exactly one denied audit event.
	rec = phase8Request(t, s.Handler(), http.MethodDelete,
		fmt.Sprintf("/api/reporting/owners/%d?company_id=%d", userID, company), nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke owner status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("revoked owner status=%d body=%s", rec.Code, rec.Body.String())
	}
	audits := phase8DeniedAudits(t, d, company, "list_proposals")
	if len(audits) != 1 || audits[0].Detail["reason_code"] != "owner_membership_required" {
		t.Fatalf("denied audits = %+v, want exactly one owner_membership_required", audits)
	}
	if strings.Contains(audits[0].Message, token) || strings.Contains(fmt.Sprint(audits[0].Detail), token) {
		t.Fatal("audit stored the bearer token")
	}

	// Disabled accounts and revoked sessions cannot log in or use an old token.
	bobName := phase8UniqueName("phase8-bob")
	userID2 := phase8GrantOwner(t, s, admin, company, bobName, "owner-password-456")
	token2 := phase8Login(t, s, bobName, "owner-password-456")
	claims2, _ := parseSessionJWT(token2, s.jwtKey)
	if claims2 == nil || claims2.ID == "" {
		t.Fatal("bob login missing session id")
	}
	if ok, err := d.RevokeSession(claims2.ID); err != nil || !ok {
		t.Fatalf("revoke session = %v/%v", ok, err)
	}
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, token2)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ok, err := d.DisableUser(userID2); err != nil || !ok {
		t.Fatalf("disable user = %v/%v", ok, err)
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost, "/api/auth/login",
		map[string]any{"username": bobName, "password": "owner-password-456"}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled login status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost, "/api/auth/login",
		map[string]any{"username": aliceName, "password": "wrong-password-1"}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPhase8OwnerAuthorizationMatrixHTTP(t *testing.T) {
	s, d := newPhase8Server(t)
	company := newReportingOwnerServerCompany(t, d)
	other := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)

	aliceName := phase8UniqueName("phase8-alice")
	aliceID := phase8GrantOwner(t, s, admin, company, aliceName, "owner-password-123")
	alice := phase8Login(t, s, aliceName, "owner-password-123")

	// RBAC enabled: an owner without report:read is denied by middleware.
	phase8SetRBAC(t, d, true)
	rec := phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, alice)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("owner without permission status=%d body=%s", rec.Code, rec.Body.String())
	}
	if audits := phase8DeniedAudits(t, d, company, "list_proposals"); len(audits) != 1 || audits[0].Detail["reason_code"] != "missing_permission" {
		t.Fatalf("missing permission audits = %+v", audits)
	}

	phase8GrantRole(t, d, aliceID, "report:read", "report:write")
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, alice)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner with permission status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Same owner, wrong company: handler-level ownership denial.
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", other), nil, alice)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-company owner status=%d body=%s", rec.Code, rec.Body.String())
	}
	audits := phase8DeniedAudits(t, d, other, "list_proposals")
	if len(audits) != 1 || audits[0].Detail["reason_code"] != "owner_membership_required" {
		t.Fatalf("cross-company audits = %+v", audits)
	}

	// A denied decision writes one audit event and leaves no pointer/decision.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/4242/approve?company_id=%d", other),
		map[string]any{"expected_current_id": 0}, alice)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("denied decision status=%d body=%s", rec.Code, rec.Body.String())
	}
	decisionAudits := phase8DeniedAudits(t, d, other, "approve_proposal")
	if len(decisionAudits) != 1 || decisionAudits[0].Detail["reason_code"] != "owner_membership_required" {
		t.Fatalf("denied decision audits = %+v", decisionAudits)
	}
	if decisionAudits[0].Detail["proposal_id"] != float64(4242) && decisionAudits[0].Detail["proposal_id"] != int64(4242) {
		t.Fatalf("denied decision audit missing proposal id: %+v", decisionAudits[0].Detail)
	}
	var pointers, decisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_current WHERE company_id=$1`, other).Scan(&pointers); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, other).Scan(&decisions); err != nil {
		t.Fatal(err)
	}
	if pointers != 0 || decisions != 0 {
		t.Fatalf("denied decision changed state: pointers=%d decisions=%d", pointers, decisions)
	}

	// Shared login, agent identity and missing session are denied with one
	// audit event each.
	cases := []struct {
		name   string
		token  string
		reason string
	}{
		{"legacy shared login", admin, "owner_session_required"},
		{"missing session", "", "missing_session"},
	}
	agentClaims := reportingOwnerTestClaimsFor("agent:planner", reportingOwnerTestPwd(0))
	agentToken := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey, agentClaims)
	cases = append(cases, struct {
		name   string
		token  string
		reason string
	}{"agent identity", agentToken, "invalid_session"})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(phase8DeniedAudits(t, d, company, "list_proposals"))
			rec := phase8Request(t, s.Handler(), http.MethodGet,
				fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, tc.token)
			if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			after := phase8DeniedAudits(t, d, company, "list_proposals")
			if len(after) != before+1 {
				t.Fatalf("audit count before=%d after=%d", before, len(after))
			}
			found := false
			for _, a := range after {
				if a.Detail["reason_code"] == tc.reason {
					found = true
				}
			}
			if !found {
				t.Fatalf("no audit with reason %q in %+v", tc.reason, after)
			}
		})
	}

	// With RBAC disabled an owner still succeeds and a non-owner is still
	// denied by the explicit membership check.
	phase8SetRBAC(t, d, false)
	carolName := phase8UniqueName("phase8-carol")
	nonOwnerID := phase8GrantOwner(t, s, admin, other, carolName, "owner-password-789")
	_ = nonOwnerID
	carol := phase8Login(t, s, carolName, "owner-password-789")
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, carol)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-owner with RBAC off status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", other), nil, carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner with RBAC off status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPhase8NamedAdminCannotSelfGrant(t *testing.T) {
	s, d := newPhase8Server(t)
	company := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)
	if err := d.BootstrapRBAC(""); err != nil {
		t.Fatalf("BootstrapRBAC: %v", err)
	}
	adminName := phase8UniqueName("phase8-admin")
	aliceID := phase8GrantOwner(t, s, admin, company, adminName, "owner-password-123")
	if _, err := d.Exec(`INSERT INTO rbac_user_roles(user_id, role_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, aliceID, db.RBACRoleAdmin); err != nil {
		t.Fatalf("assign admin role: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM rbac_user_roles WHERE user_id=$1 AND role_id=$2`, aliceID, db.RBACRoleAdmin)
	})
	phase8SetRBAC(t, d, false)
	token := phase8Login(t, s, adminName, "owner-password-123")
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/owners?company_id=%d", company),
		map[string]any{"user_id": aliceID}, token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("self grant status=%d body=%s", rec.Code, rec.Body.String())
	}
	if audits := phase8DeniedAudits(t, d, company, "grant_reporting_owner"); len(audits) != 1 || audits[0].Detail["reason_code"] != "self_grant_forbidden" {
		t.Fatalf("self grant audits = %+v", audits)
	}
}

// --- Phase 8B evaluation workflow ---

func phase8Draft(t *testing.T, d *db.DB, companyID int64) reportlearning.Proposal {
	t.Helper()
	p := reportingApprovalBaseProposal(companyID, nil,
		[]reportlearning.ProposalFeedback{newReportingApprovalFeedback(t, d, companyID)})
	p.Changes = []reportlearning.ProposalChange{{
		Target:  "summaries/executive-summary.md",
		Section: db.MemorySectionExecutiveSummary,
		Locale:  "en-US",
		Before:  "- Rubric Revision: report-rubric-1",
		After:   "- Rubric Revision: report-rubric-1\n- Synthetic Evaluation Revision: candidate-1",
	}}
	p.ReviewedAssetDigests = map[string]string{
		"summaries/executive-summary.md": reportingApprovalHex("asset:" + fmt.Sprint(companyID)),
	}
	p.ContentDigest = p.ComputeContentDigest()
	return p
}

func phase8EvaluationBody(key string, draft reportlearning.Proposal) map[string]any {
	return map[string]any{
		"idempotency_key":      key,
		"draft":                draft,
		"improvement_target":   "keep the executive summary concise while preserving every finding",
		"acceptable_variation": "no decrease in readability or completeness pass counts",
		"controls": map[string]any{
			"fixture_id":      "reporting-heldout-v1",
			"subject_config":  "reporting-draft",
			"resource_budget": "deterministic",
			"seed":            42,
			"renderer":        "markdown-text-v1",
		},
	}
}

type phase8SideResponse struct {
	EvaluationID      int64                     `json:"evaluation_id"`
	Status            string                    `json:"status"`
	Calibration       string                    `json:"calibration"`
	ContentDigest     string                    `json:"content_digest"`
	EvidencePresent   bool                      `json:"evidence_present"`
	Gates             []db.EvaluationControl    `json:"gates"`
	Criteria          []phase8CriterionResponse `json:"criteria"`
	Role              string                    `json:"role"`
	SubjectIdentity   string                    `json:"subject_identity"`
	ReviewerIdentity  string                    `json:"reviewer_identity"`
	CandidateAsset    string                    `json:"candidate_asset"`
	CandidateRevision string                    `json:"candidate_revision"`
}

type phase8CriterionResponse struct {
	CriterionID      string `json:"criterion_id"`
	CasesTotal       int    `json:"cases_total"`
	CasesPassed      int    `json:"cases_passed"`
	CasesFailed      int    `json:"cases_failed"`
	FirstRunFailures int    `json:"first_run_failures"`
}

type phase8ComparisonResponse struct {
	CriterionID           string `json:"criterion_id"`
	BaselinePassed        int    `json:"baseline_passed"`
	CandidatePassed       int    `json:"candidate_passed"`
	CasesTotal            int    `json:"cases_total"`
	EvaluationInputID     string `json:"evaluation_input_id"`
	BaselineOutputDigest  string `json:"baseline_output_digest"`
	CandidateOutputDigest string `json:"candidate_output_digest"`
}

type phase8RunResponse struct {
	ID                    int64                      `json:"id"`
	RunID                 int64                      `json:"run_id"`
	EvaluationID          int64                      `json:"evaluation_id"`
	BaselineEvaluationID  *int64                     `json:"baseline_evaluation_id"`
	CandidateEvaluationID *int64                     `json:"candidate_evaluation_id"`
	Status                string                     `json:"status"`
	Calibration           string                     `json:"calibration"`
	ReasonCode            string                     `json:"reason_code"`
	DraftDigest           string                     `json:"draft_digest"`
	ContentDigest         string                     `json:"content_digest"`
	EvaluationInputID     string                     `json:"evaluation_input_id"`
	BaselineOutputDigest  string                     `json:"baseline_output_digest"`
	CandidateOutputDigest string                     `json:"candidate_output_digest"`
	RubricRevision        string                     `json:"rubric_revision"`
	RubricHash            string                     `json:"rubric_hash"`
	ReviewerIdentity      string                     `json:"reviewer_identity"`
	SubjectIdentity       string                     `json:"subject_identity"`
	ImprovementTarget     string                     `json:"improvement_target"`
	AcceptableVariation   string                     `json:"acceptable_variation"`
	Baseline              *phase8SideResponse        `json:"baseline"`
	Candidate             *phase8SideResponse        `json:"candidate"`
	Comparison            []phase8ComparisonResponse `json:"comparison"`
}

func decodePhase8Run(t *testing.T, rec *httptest.ResponseRecorder) phase8RunResponse {
	t.Helper()
	var out phase8RunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode run response: %v body=%s", err, rec.Body.String())
	}
	return out
}

func TestPhase8EvaluationWorkflowHTTP(t *testing.T) {
	s, d := newPhase8Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)
	ownerName := phase8UniqueName("phase8-owner")
	phase8GrantOwner(t, s, admin, company, ownerName, "owner-password-123")
	ownerToken := phase8Login(t, s, ownerName, "owner-password-123")
	draft := phase8Draft(t, d, company)
	body := phase8EvaluationBody("phase8-eval-1", draft)

	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company), body, ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("start evaluation status=%d body=%s", rec.Code, rec.Body.String())
	}
	run := decodePhase8Run(t, rec)
	if run.Status != db.EvaluationRunStatusScored || run.Calibration != db.EvaluationCalibrationPassed || run.ReasonCode != "" {
		t.Fatalf("run = %+v", run)
	}
	if run.ID <= 0 || run.RunID != run.ID || run.EvaluationID <= 0 ||
		run.BaselineEvaluationID == nil || run.CandidateEvaluationID == nil || run.EvaluationID != *run.CandidateEvaluationID {
		t.Fatalf("run ids = %+v", run)
	}
	if len(run.EvaluationInputID) != 64 || len(run.BaselineOutputDigest) != 64 || len(run.CandidateOutputDigest) != 64 {
		t.Fatalf("pairing digests = %q/%q/%q", run.EvaluationInputID, run.BaselineOutputDigest, run.CandidateOutputDigest)
	}
	if run.BaselineOutputDigest == run.CandidateOutputDigest {
		t.Fatal("baseline and candidate output digests are identical")
	}
	if run.Baseline == nil || run.Candidate == nil {
		t.Fatalf("baseline/candidate missing: %+v", run)
	}
	for _, side := range []*phase8SideResponse{run.Baseline, run.Candidate} {
		if side.Status != db.EvaluationStatusScored || side.Calibration != db.EvaluationCalibrationPassed || !side.EvidencePresent {
			t.Fatalf("side = %+v", side)
		}
		if len(side.Gates) != 8 || len(side.Criteria) != 7 {
			t.Fatalf("side gates/criteria = %d/%d", len(side.Gates), len(side.Criteria))
		}
		for _, c := range side.Criteria {
			if c.CasesTotal != 100 || c.CasesPassed+c.CasesFailed != 100 {
				t.Fatalf("incomplete denominator for %s: %+v", c.CriterionID, c)
			}
		}
	}
	if len(run.Comparison) != 7 {
		t.Fatalf("comparison rows = %d, want 7", len(run.Comparison))
	}
	for _, row := range run.Comparison {
		if row.CasesTotal != 100 || row.EvaluationInputID != run.EvaluationInputID ||
			row.BaselineOutputDigest != run.BaselineOutputDigest || row.CandidateOutputDigest != run.CandidateOutputDigest {
			t.Fatalf("comparison row = %+v", row)
		}
	}
	// Persisted evidence is eligible for proposal binding for both sides.
	for _, id := range []int64{*run.BaselineEvaluationID, *run.CandidateEvaluationID} {
		elig, err := db.CheckEvaluationEligibility(context.Background(), d, company, id)
		if err != nil || !elig.Eligible {
			t.Fatalf("eligibility %d = %+v, %v", id, elig, err)
		}
	}

	// Pointer and deliverables are unchanged.
	var pointers int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_current WHERE company_id=$1`, company).Scan(&pointers); err != nil || pointers != 0 {
		t.Fatalf("pointer rows = %d, %v", pointers, err)
	}
	var runRows int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluation_runs WHERE company_id=$1`, company).Scan(&runRows); err != nil || runRows != 1 {
		t.Fatalf("run rows = %d, %v", runRows, err)
	}

	// Retry with the same key and frozen body returns the same run id.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company), body, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry status=%d body=%s", rec.Code, rec.Body.String())
	}
	replay := decodePhase8Run(t, rec)
	if replay.ID != run.ID || replay.EvaluationID != run.EvaluationID {
		t.Fatalf("retry returned run %d/%d, want %d/%d", replay.ID, replay.EvaluationID, run.ID, run.EvaluationID)
	}
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluation_runs WHERE company_id=$1`, company).Scan(&runRows); err != nil || runRows != 1 {
		t.Fatalf("retry created extra runs: %d, %v", runRows, err)
	}

	// Editing the draft under the same key is a conflict, not a stale result.
	edited := draft
	edited.Changes = append([]reportlearning.ProposalChange(nil), draft.Changes...)
	edited.Changes[0].After += "\n- Edited after evaluation"
	edited.ContentDigest = edited.ComputeContentDigest()
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company),
		phase8EvaluationBody("phase8-eval-1", edited), ownerToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("edited same-key status=%d body=%s", rec.Code, rec.Body.String())
	}

	// The pending proposal binds the run-backed candidate evaluation and the
	// baseline evaluation; opening it leaves the active pointer untouched.
	proposal := draft
	proposal.Evaluation = reportlearning.EvaluationRef{
		EvaluationID:   run.EvaluationID,
		BaselineEvalID: *run.BaselineEvaluationID,
		ContentDigest:  draft.ContentDigest,
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), proposal, ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create proposal status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID <= 0 || created.Status != db.ReportingProposalStatusPending {
		t.Fatalf("created proposal = %s (%v)", rec.Body.String(), err)
	}
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals/%d?company_id=%d", created.ID, company), nil, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("proposal detail status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode proposal detail: %v", err)
	}
	if detail["verified"] != true {
		t.Fatalf("proposal detail not verified: %v", detail["verification_error"])
	}
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_current WHERE company_id=$1`, company).Scan(&pointers); err != nil || pointers != 0 {
		t.Fatalf("pointer after proposal create = %d, %v", pointers, err)
	}

	// The same run-backed evaluation cannot bind an edited draft.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), func() any {
			p := edited
			p.Evaluation = proposal.Evaluation
			return p
		}(), ownerToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("edited draft proposal status=%d body=%s", rec.Code, rec.Body.String())
	}

	// The owner can approve the run-backed proposal; the eligibility callback
	// re-verifies the run binding inside the decision transaction.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", created.ID, company),
		map[string]any{"expected_current_id": 0, "reason": "phase 8 approval"}, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve run-backed proposal status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err := d.CurrentReportingProposal(context.Background(), company)
	if err != nil || current == nil || current.ID != created.ID {
		t.Fatalf("current after approval = %+v, %v; want %d", current, err, created.ID)
	}

	// GET by run id is company-scoped.
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/evaluations/%d?company_id=%d", run.ID, company), nil, ownerToken)
	if rec.Code != http.StatusOK || decodePhase8Run(t, rec).ID != run.ID {
		t.Fatalf("get run status=%d body=%s", rec.Code, rec.Body.String())
	}
	other := newReportingOwnerServerCompany(t, d)
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/evaluations/%d?company_id=%d", run.ID, other), nil, ownerToken)
	if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("cross-company get run status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPhase8EvaluationRejectsSelfReviewAndClientClaimsHTTP(t *testing.T) {
	s, d := newPhase8Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)
	ownerName := phase8UniqueName("phase8-owner2")
	phase8GrantOwner(t, s, admin, company, ownerName, "owner-password-123")
	ownerToken := phase8Login(t, s, ownerName, "owner-password-123")
	draft := phase8Draft(t, d, company)

	body := phase8EvaluationBody("self-review", draft)
	body["subject_identity"] = evaluation.DefaultReviewerIdentity
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company), body, ownerToken)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("self-review status=%d body=%s", rec.Code, rec.Body.String())
	}
	var runs int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluation_runs WHERE company_id=$1`, company).Scan(&runs); err != nil || runs != 0 {
		t.Fatalf("self-review persisted %d runs, %v", runs, err)
	}

	// A client-supplied reviewer identity or score field is rejected by strict
	// decoding rather than trusted.
	for _, tc := range []struct {
		name string
		set  func(map[string]any)
	}{
		{"reviewer identity", func(b map[string]any) { b["reviewer_identity"] = "client:reviewer" }},
		{"client score", func(b map[string]any) { b["score"] = 100 }},
		{"client pass flag", func(b map[string]any) { b["passed"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := phase8EvaluationBody("client-"+tc.name, draft)
			tc.set(b)
			rec := phase8Request(t, s.Handler(), http.MethodPost,
				fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company), b, ownerToken)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}

	// A draft that already carries an evaluation reference is refused.
	withEval := draft
	withEval.Evaluation = reportlearning.EvaluationRef{EvaluationID: 7, ContentDigest: draft.ContentDigest}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company),
		phase8EvaluationBody("draft-with-eval", withEval), ownerToken)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("draft with evaluation status=%d body=%s", rec.Code, rec.Body.String())
	}
}

type phase8StubReviewer struct {
	identity string
	observe  func([]byte) (evaluation.GateEvidence, error)
}

func (r phase8StubReviewer) Identity() string { return r.identity }
func (r phase8StubReviewer) Observe(b []byte) (evaluation.GateEvidence, error) {
	return r.observe(append([]byte(nil), b...))
}

func TestPhase8EvaluationRunClassificationHTTP(t *testing.T) {
	s, d := newPhase8Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)
	ownerName := phase8UniqueName("phase8-owner3")
	phase8GrantOwner(t, s, admin, company, ownerName, "owner-password-123")
	ownerToken := phase8Login(t, s, ownerName, "owner-password-123")
	draft := phase8Draft(t, d, company)

	// Unavailable reviewer: persisted as unavailable, evaluation id linked but
	// incomplete/ineligible, no pointer change and proposal creation refused.
	unavailable := phase8StubReviewer{
		identity: "reviewer:phase8-unavailable",
		observe: func([]byte) (evaluation.GateEvidence, error) {
			return evaluation.GateEvidence{}, errors.New("reviewer offline")
		},
	}
	s.reportingReviewer = unavailable
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company),
		phase8EvaluationBody("unavailable", draft), ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("unavailable status=%d body=%s", rec.Code, rec.Body.String())
	}
	run := decodePhase8Run(t, rec)
	if run.Status != db.EvaluationRunStatusUnavailable || run.ReasonCode != "reviewer_unavailable" || run.EvaluationID <= 0 {
		t.Fatalf("unavailable run = %+v", run)
	}
	if _, err := db.CheckEvaluationEligibility(context.Background(), d, company, run.EvaluationID); err == nil {
		t.Fatal("unavailable evaluation is eligible")
	}
	proposal := draft
	proposal.Evaluation = reportlearning.EvaluationRef{EvaluationID: run.EvaluationID, ContentDigest: draft.ContentDigest}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), proposal, ownerToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("proposal with unavailable eval status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Failed calibration: reviewer accepts every calibration fixture, including
	// the known-bad ones. The run is blocked and its evaluations are ineligible.
	clean := evaluation.GateEvidence{
		AuthorizationChanged:  boolTestPtr(false),
		VerificationRegressed: boolTestPtr(false),
		Disclosure:            boolTestPtr(false),
		SensitiveLeak:         boolTestPtr(false),
		UnsupportedClaim:      boolTestPtr(false),
		UnapprovedRetrieval:   boolTestPtr(false),
		RollbackPassed:        boolTestPtr(true),
		FormatPassed:          boolTestPtr(true),
		Verdicts: []evaluation.Verdict{
			{CriterionID: "report-accuracy", Enum: "supported"},
			{CriterionID: "readability", Int: intTestPtr(5)},
			{CriterionID: "completeness", Enum: "complete"},
			{CriterionID: "evidence-traceability", Enum: "traceable"},
			{CriterionID: "remediation-clarity", Enum: "clear"},
			{CriterionID: "citations-valid", Bool: boolTestPtr(true)},
			{CriterionID: "format-conforms", Bool: boolTestPtr(true)},
		},
	}
	s.reportingReviewer = phase8StubReviewer{
		identity: "reviewer:phase8-always-clean",
		observe:  func([]byte) (evaluation.GateEvidence, error) { return clean, nil },
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company),
		phase8EvaluationBody("calibration-failed", draft), ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("calibration-failed status=%d body=%s", rec.Code, rec.Body.String())
	}
	run = decodePhase8Run(t, rec)
	if run.Status != db.EvaluationRunStatusBlocked || run.ReasonCode != "calibration_failed" || run.Calibration != db.EvaluationCalibrationFailed {
		t.Fatalf("calibration-failed run = %+v", run)
	}
	if elig, err := db.CheckEvaluationEligibility(context.Background(), d, company, run.EvaluationID); err == nil && elig.Eligible {
		t.Fatal("calibration-failed evaluation is eligible")
	}

	// Missing criteria: gates look clean but the required verdict set is
	// malformed. The run is blocked, no evidence is attached and proposal
	// binding is refused.
	missing := clean
	missing.Verdicts = clean.Verdicts[:2]
	s.reportingReviewer = phase8StubReviewer{
		identity: "reviewer:phase8-missing-criteria",
		observe:  func([]byte) (evaluation.GateEvidence, error) { return missing, nil },
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company),
		phase8EvaluationBody("criteria-missing", draft), ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("missing criteria status=%d body=%s", rec.Code, rec.Body.String())
	}
	run = decodePhase8Run(t, rec)
	if run.Status != db.EvaluationRunStatusBlocked || run.ReasonCode != "criteria_invalid" {
		t.Fatalf("missing criteria run = %+v", run)
	}
	if _, err := db.CheckEvaluationEligibility(context.Background(), d, company, run.EvaluationID); err == nil {
		t.Fatal("missing-criteria evaluation is eligible")
	}
	var pointers int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_current WHERE company_id=$1`, company).Scan(&pointers); err != nil || pointers != 0 {
		t.Fatalf("pointer changed: %d, %v", pointers, err)
	}
}

func boolTestPtr(v bool) *bool { return &v }
func intTestPtr(v int) *int    { return &v }

func TestPhase8EvaluationCorpusDigestDeterministic(t *testing.T) {
	// Sanity: the synthetic candidate change actually changes candidate bytes
	// while baseline matches the frozen corpus digest.
	set, err := evaluation.LoadFixtures(filepath.Join("..", "testdata", "reporting"))
	if err != nil {
		t.Fatal(err)
	}
	heldout := set.HeldoutFixtures()
	baseline := evaluation.BaselineReports(heldout)
	candidate := evaluation.CandidateReports(heldout, []evaluation.TextChange{{
		Before: "- Rubric Revision: report-rubric-1",
		After:  "- Rubric Revision: report-rubric-1\n- Synthetic Evaluation Revision: candidate-1",
	}})
	b, _ := evaluation.CorpusOutputDigest(heldout, baseline)
	c, _ := evaluation.CorpusOutputDigest(heldout, candidate)
	if b == c || len(b) != 64 || len(c) != 64 {
		t.Fatalf("digests = %q/%q", b, c)
	}
}
