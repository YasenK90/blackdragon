package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/report"
)

func TestReportingOwnerWithRBACEnabled(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	reportingApprovalSetRBACOff(t, d)
	if err := d.SetBool(settingRBACEnforce, true); err != nil {
		t.Fatal(err)
	}
	company := newReportingOwnerServerCompany(t, d)
	owner, uid := reportingApprovalNewOwner(t, d, company)
	token := reportingApprovalToken(t, s, uid)
	check := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := reportingApprovalRequest(t, "GET", fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), nil, token, nil)
		s.rbacEnforce(http.HandlerFunc(s.reportingProposalList)).ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	check(403)
	role, err := d.UpsertRBACRole("", reportingOwnerServerTestName("read-reports"), "", db.RBACScopeAssigned, []string{"report:read"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.DeleteRBACRole(role.ID); err != nil {
			t.Error(err)
		}
	})
	if _, err := d.Exec("INSERT INTO rbac_user_roles(user_id,role_id) VALUES ($1,$2)", owner.ID, role.ID); err != nil {
		t.Fatal(err)
	}
	check(200)
	if _, err := d.RemoveReportingOwner(context.Background(), company, owner.ID); err != nil {
		t.Fatal(err)
	}
	check(403)
}

func TestReportingApprovedGenerationAccounting(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	company := newReportingOwnerServerCompany(t, d)
	owner, _ := reportingApprovalNewOwner(t, d, company)
	ctx := context.Background()
	dir := t.TempDir()
	if err := report.SeedSkillFiles(dir); err != nil {
		t.Fatal(err)
	}
	const asset = "skeleton/en-US/methodology.json"
	path := filepath.Join(dir, "report-generation", asset)
	const before = `{"intro":"Baseline","phases":[{"name":"Phase","desc":"Review"}]}`
	const after = `{"intro":"Reviewed","phases":[{"name":"Phase","desc":"Review"}]}`
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	p := reportingApprovalBaseProposal(company, nil, []reportlearning.ProposalFeedback{newReportingApprovalFeedback(t, d, company)})
	p.Kind = reportlearning.ProposalKindFormatting
	p.Formats = []string{"docx"}
	p.Changes = []reportlearning.ProposalChange{{Target: asset, Before: before, After: after}}
	p.ReviewedAssetDigests = map[string]string{asset: reportingApprovalHex(before)}
	p.ContentDigest = p.ComputeContentDigest()
	id, revision, subject, judge := newReportingApprovalEvaluation(t, d, company, p.ContentDigest)
	p.Evaluation = reportlearning.EvaluationRef{EvaluationID: id, ContentDigest: p.ContentDigest, RubricRevision: revision, SubjectIdentity: subject, ReviewerIdentity: judge, Calibration: db.EvaluationCalibrationPassed, Status: db.EvaluationStatusScored, HardGatesPassed: true}
	p, err := reportlearning.NewProposal(p)
	if err != nil {
		t.Fatal(err)
	}
	row := saveReportingApprovalProposal(t, d, company, p)
	_, err = d.DecideReportingProposal(ctx, company, reportingOwnerCaller(&db.ReportingOwner{UserID: owner.ID, Username: owner.Username}), db.ReportingProposalDecisionRequest{ProposalID: row.ID, Action: db.ReportingProposalActionApprove}, func(ctx context.Context, tx *sql.Tx, check db.ReportingProposalEligibility) error {
		_, err := verifyReportingProposal(ctx, tx, check.Proposal)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	task := &Task{ID: "synthetic-generation", CompanyIDs: []int64{company}}
	for _, tc := range []struct{ mode, want, outcome string }{{"shadow", "Baseline", "shadow"}, {"approved", "Reviewed", "applied"}, {"off", "Baseline", ""}, {"approved", "Edited", "fallback"}} {
		if tc.outcome == "fallback" {
			if err := os.WriteFile(path, []byte(`{"intro":"Edited","phases":[{"name":"Phase","desc":"Review"}]}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("BLACKDRAGON_REPORT_LEARNING", tc.mode)
		in := &report.GenInput{SkillDir: dir, Locale: "en-US"}
		report.ResolveGenInput(in)
		record := s.applyReportingGenerationGuidance(ctx, task, in, "")
		if got := report.BuildDoc(ctx, nil, in).MethodologyIntro; got != tc.want {
			t.Fatalf("%s got %q want %q", tc.mode, got, tc.want)
		}
		if tc.outcome == "" {
			if record != nil {
				t.Fatal("off recorded usage")
			}
			continue
		}
		if record == nil {
			t.Fatal("missing recorder")
		}
		record()
		var count int
		if err := d.QueryRow("SELECT count(*) FROM reporting_usage WHERE company_id=$1 AND outcome=$2", company, tc.outcome).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s count %d: %v", tc.outcome, count, err)
		}
	}
}
