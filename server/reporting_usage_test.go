package server

// Phase 7 server tests: the best-effort usage recorder (default off, no
// unscoped rows), owner-only company-scoped statistics and the bounded,
// read-only maintenance preview. They run against the configured PostgreSQL
// test database and skip cleanly when it is unavailable, like the rest of the
// server API tests.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// newReportingUsageTestApprovedProposal creates and activates one eligible
// proposal for the company, returning the stored row. The server's own
// verification is used as the transactional eligibility callback.
func newReportingUsageTestApprovedProposal(t *testing.T, d *db.DB, companyID int64) (*db.ReportingProposal, *db.User) {
	t.Helper()
	owner, _ := reportingApprovalNewOwner(t, d, companyID)
	model := newReportingApprovalProposal(t, d, companyID, nil)
	stored := saveReportingApprovalProposal(t, d, companyID, model)
	caller := db.ReportingProposalCaller{
		UserID:        owner.ID,
		Subject:       owner.Username,
		Kind:          db.ReportingProposalCallerHuman,
		Authenticated: true,
	}
	if _, err := d.DecideReportingProposal(context.Background(), companyID, caller,
		db.ReportingProposalDecisionRequest{
			ProposalID: stored.ID,
			Action:     db.ReportingProposalActionApprove,
		}, func(ctx context.Context, tx *sql.Tx, check db.ReportingProposalEligibility) error {
			_, err := verifyReportingProposal(ctx, tx, check.Proposal)
			return err
		}); err != nil {
		t.Fatalf("approve proposal: %v", err)
	}
	return stored, owner
}

func TestRecordReportingUsageHelperDefaultOffAndMissingAudience(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	company := newReportingOwnerServerCompany(t, d)
	ctx := context.Background()
	count := func() int {
		t.Helper()
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1`, company).Scan(&n); err != nil {
			t.Fatalf("count usage: %v", err)
		}
		return n
	}

	// With the process mode off (the default), even a caller passing an active
	// per-generation mode writes nothing: emergency disable is absolute.
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "off")
	s.recordReportingUsage(ctx, company, 0, "task-global-off", "observe", "observed", "", "")
	if got := count(); got != 0 {
		t.Fatalf("usage rows with process mode off = %d, want 0", got)
	}

	// Enable a non-off process mode for the remaining recorder cases.
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "approved")

	// Off, empty and unknown per-generation modes record nothing.
	for _, mode := range []string{"off", "", "bogus"} {
		s.recordReportingUsage(ctx, company, 0, "task-off", mode, "observed", "", "")
	}
	// A missing audience is skipped rather than written as an unscoped row.
	s.recordReportingUsage(ctx, 0, 0, "task-no-company", "observe", "observed", "", "")
	// Invalid outcome/mode pairing is refused by the store; the helper logs and
	// moves on.
	s.recordReportingUsage(ctx, company, 0, "task-bad-outcome", "observe", "applied", "", "")
	s.recordReportingUsage(ctx, company, 0, "task-applied-no-proposal", "approved", "applied", "", "")
	if got := count(); got != 0 {
		t.Fatalf("usage rows after rejected calls = %d, want 0", got)
	}

	// A nil server and nil database are safe no-ops.
	var nilServer *Server
	nilServer.recordReportingUsage(ctx, company, 0, "task", "observe", "observed", "", "")
	(&Server{}).recordReportingUsage(ctx, company, 0, "task", "observe", "observed", "", "")

	s.recordReportingUsage(ctx, company, 0, "task\nobserve", "observe", "observed", "measurement", "")
	s.recordReportingUsage(ctx, company, 0, "task-shadow", "shadow", "shadow", "evaluated separately", "")
	s.recordReportingUsage(ctx, company, 0, "task-fallback", "approved", "fallback", "no_eligible_revision", "")
	if got := count(); got != 3 {
		t.Fatalf("usage rows = %d, want 3", got)
	}

	// Applied needs the approved proposal it consumed; the helper writes it.
	approved, _ := newReportingUsageTestApprovedProposal(t, d, company)
	s.recordReportingUsage(ctx, company, approved.ID, "task-applied", "approved", "applied", "consumed", approved.ProposalDigest)
	if got := count(); got != 4 {
		t.Fatalf("usage rows after applied = %d, want 4", got)
	}
	var storedDigest, storedOutcome, storedTask string
	if err := d.QueryRow(`SELECT proposal_digest, outcome, task_id FROM reporting_usage
		WHERE company_id=$1 AND outcome='applied'`, company).
		Scan(&storedDigest, &storedOutcome, &storedTask); err != nil {
		t.Fatalf("read applied usage: %v", err)
	}
	if storedDigest != approved.ProposalDigest || storedOutcome != db.ReportingUsageOutcomeApplied {
		t.Fatalf("applied row = %s/%s, want %s/applied", storedDigest, storedOutcome, approved.ProposalDigest)
	}
	// The helper sanitizes control characters before storage.
	var newlineCount int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1 AND task_id LIKE '%'||chr(10)||'%'`, company).
		Scan(&newlineCount); err != nil {
		t.Fatalf("check sanitized task: %v", err)
	}
	if newlineCount != 0 {
		t.Fatalf("%d usage rows kept a newline in task_id", newlineCount)
	}
}

// decodeReportingUsageStats is the response shape the monitoring route returns
// (the embedded structs carry their own JSON tags).
type decodeReportingUsageStats struct {
	CompanyID   int64                       `json:"company_id"`
	Learning    map[string]any              `json:"learning"`
	Usage       db.ReportingUsageStats      `json:"usage"`
	Evaluations db.ReportingEvaluationStats `json:"evaluations"`
	Backlog     db.ReportingBacklog         `json:"backlog"`
	Decisions   db.ReportingDecisionStats   `json:"decisions"`
	Recent      []map[string]any            `json:"recent_decisions"`
}

func TestReportingUsageStatsOwnerOnlyAndCompanyScoped(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	reportingApprovalSetRBACOff(t, d)
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "observe")
	company := newReportingOwnerServerCompany(t, d)
	otherCompany := newReportingOwnerServerCompany(t, d)
	_, uid := reportingApprovalNewOwner(t, d, company)
	ctx := context.Background()

	// The recorder is called with the generation's resolved mode.
	s.recordReportingUsage(ctx, company, 0, "task-observe", "observe", "observed", "", "")
	s.recordReportingUsage(ctx, company, 0, "task-fallback", "approved", "fallback", "no_eligible_revision", "")
	s.recordReportingUsage(ctx, otherCompany, 0, "task-other", "observe", "observed", "", "")

	token := reportingApprovalToken(t, s, uid)
	target := fmt.Sprintf("/api/reporting/usage?company_id=%d", company)
	w := httptest.NewRecorder()
	s.reportingUsageStats(w, reportingApprovalRequest(t, http.MethodGet, target, nil, token, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("stats status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var got decodeReportingUsageStats
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if got.CompanyID != company {
		t.Fatalf("company_id = %d, want %d", got.CompanyID, company)
	}
	if got.Usage.Total != 2 || got.Usage.Applied != 0 || got.Usage.Fallback != 1 || got.Usage.Observed != 1 {
		t.Fatalf("usage = %+v, want 2 total with one fallback and one observed", got.Usage)
	}
	// Another company's row must not contribute.
	if got.Usage.Total == 3 {
		t.Fatal("stats included another company's usage")
	}
	if got.Usage.ApprovedAttempts != 1 || got.Usage.FallbackRate == nil {
		t.Fatalf("approved attempt/fallback rate = %+v", got.Usage)
	}
	if got.Backlog.CompanyID != company || got.Evaluations.CompanyID != company || got.Decisions.CompanyID != company {
		t.Fatalf("scoped sections = backlog %d, evaluations %d, decisions %d",
			got.Backlog.CompanyID, got.Evaluations.CompanyID, got.Decisions.CompanyID)
	}
	if mode, _ := got.Learning["mode"].(string); mode != "observe" {
		t.Fatalf("learning mode = %v, want observe", got.Learning["mode"])
	}
	if def, _ := got.Learning["default_mode"].(string); def != "off" {
		t.Fatalf("default mode = %v, want off", got.Learning["default_mode"])
	}
	if got.Recent == nil {
		t.Fatal("recent_decisions should be an empty array, not null")
	}

	// Non-owner and legacy sessions are denied, independently of RBAC (already
	// switched off above).
	ordinary := newReportingOwnerServerUser(t, d)
	for _, tc := range []struct {
		name  string
		token string
		want  int
	}{
		{"non-owner", reportingApprovalToken(t, s, fmt.Sprint(ordinary.ID)), http.StatusForbidden},
		{"legacy", func() string {
			tok, err := signJWT(s.jwtKey)
			if err != nil {
				t.Fatalf("sign legacy: %v", err)
			}
			return tok
		}(), http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.reportingUsageStats(w, reportingApprovalRequest(t, http.MethodGet, target, nil, tc.token, nil))
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
		})
	}

	// A malformed audience or window is a bad request, not an empty report.
	for _, target := range []string{
		"/api/reporting/usage",
		fmt.Sprintf("/api/reporting/usage?company_id=%d&window=0s", company),
		fmt.Sprintf("/api/reporting/usage?company_id=%d&window=99999h", company),
		fmt.Sprintf("/api/reporting/usage?company_id=%d&window=bogus", company),
	} {
		w := httptest.NewRecorder()
		s.reportingUsageStats(w, reportingApprovalRequest(t, http.MethodGet, target, nil, token, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400", target, w.Code)
		}
	}
}

func TestReportingMaintenanceOwnerOnlyBoundedReadOnly(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	reportingApprovalSetRBACOff(t, d)
	company := newReportingOwnerServerCompany(t, d)
	_, uid := reportingApprovalNewOwner(t, d, company)
	ctx := context.Background()

	// One pending proposal and one fallback event make a two-row backlog.
	pendingModel := newReportingApprovalProposal(t, d, company, nil)
	pending := saveReportingApprovalProposal(t, d, company, pendingModel)
	if _, err := d.RecordReportingUsage(ctx, db.ReportingUsageInput{
		CompanyID: company,
		TaskID:    "task-fallback",
		Mode:      db.ReportingUsageModeApproved,
		Outcome:   db.ReportingUsageOutcomeFallback,
		Reason:    "no_eligible_revision",
	}); err != nil {
		t.Fatalf("record fallback: %v", err)
	}

	statusOf := func() (status string, current int64) {
		t.Helper()
		if err := d.QueryRow(`SELECT status FROM reporting_proposals WHERE id=$1 AND company_id=$2`,
			pending.ID, company).Scan(&status); err != nil {
			t.Fatalf("read proposal status: %v", err)
		}
		err := d.QueryRow(`SELECT proposal_id FROM reporting_proposal_current WHERE company_id=$1`, company).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("read current pointer: %v", err)
		}
		return
	}
	beforeStatus, beforeCurrent := statusOf()

	token := reportingApprovalToken(t, s, uid)
	target := fmt.Sprintf("/api/reporting/maintenance?company_id=%d", company)
	w := httptest.NewRecorder()
	s.reportingMaintenance(w, reportingApprovalRequest(t, http.MethodPost, target, map[string]any{"limit": 1}, token, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("maintenance status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var report db.ReportingMaintenanceReport
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode maintenance: %v", err)
	}
	if !report.ReadOnly {
		t.Fatal("maintenance is not read-only")
	}
	if report.Limit != 1 || len(report.Items) != 1 || !report.Truncated {
		t.Fatalf("report = limit %d, items %d, truncated %v; want bounded 1/1/true",
			report.Limit, len(report.Items), report.Truncated)
	}
	if len(report.Suggestions) == 0 {
		t.Fatal("maintenance suggestions are empty")
	}
	afterStatus, afterCurrent := statusOf()
	if beforeStatus != afterStatus || beforeCurrent != afterCurrent {
		t.Fatalf("maintenance changed state: status %q->%q, current %d->%d",
			beforeStatus, afterStatus, beforeCurrent, afterCurrent)
	}

	// Empty body defaults to the bounded default limit.
	w = httptest.NewRecorder()
	s.reportingMaintenance(w, reportingApprovalRequest(t, http.MethodPost, target, nil, token, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("default maintenance status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode default maintenance: %v", err)
	}
	if report.Limit != db.DefaultReportingMaintenanceLimit {
		t.Fatalf("default limit = %d, want %d", report.Limit, db.DefaultReportingMaintenanceLimit)
	}

	ordinary := newReportingOwnerServerUser(t, d)
	w = httptest.NewRecorder()
	s.reportingMaintenance(w, reportingApprovalRequest(t, http.MethodPost, target, nil,
		reportingApprovalToken(t, s, fmt.Sprint(ordinary.ID)), nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-owner maintenance status = %d, want 403", w.Code)
	}

	for _, body := range []any{
		map[string]any{"limit": -1},
		map[string]any{"limit": 1, "unknown": true},
	} {
		w = httptest.NewRecorder()
		s.reportingMaintenance(w, reportingApprovalRequest(t, http.MethodPost, target, body, token, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %v status = %d, want 400", body, w.Code)
		}
	}

	// A large limit is clamped, not rejected, and the preview stays bounded.
	w = httptest.NewRecorder()
	s.reportingMaintenance(w, reportingApprovalRequest(t, http.MethodPost, target, map[string]any{"limit": 10000}, token, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("clamped maintenance status = %d, want 200", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode clamped maintenance: %v", err)
	}
	if report.Limit != db.MaxReportingMaintenanceLimit {
		t.Fatalf("clamped limit = %d, want %d", report.Limit, db.MaxReportingMaintenanceLimit)
	}
}

func TestReportingPermissionMapping(t *testing.T) {
	for _, tc := range []struct {
		method, path, want string
	}{
		{http.MethodGet, "/reporting/usage", "report:read"},
		{http.MethodPost, "/reporting/maintenance", "report:write"},
		{http.MethodGet, "/reporting/proposals", "report:read"},
		{http.MethodPost, "/reporting/proposals", "report:write"},
	} {
		if got := permissionForRequest(tc.method, tc.path); got != tc.want {
			t.Errorf("permissionForRequest(%s %s) = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
}
