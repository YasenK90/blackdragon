package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/report"
	"github.com/blackdragon/blackdragon/verify"
)

// phase11CreatePending evaluates a draft through the routed owner API and saves
// the resulting pending proposal without approving it.
func phase11CreatePending(t *testing.T, s *Server, d *db.DB, companyID int64, ownerToken, key string, draft reportlearning.Proposal) *db.ReportingProposal {
	t.Helper()
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", companyID),
		phase8EvaluationBody(key, draft), ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("evaluate %s status=%d body=%s", key, rec.Code, rec.Body.String())
	}
	run := decodePhase8Run(t, rec)
	if run.Status != db.EvaluationRunStatusScored || run.EvaluationID <= 0 || run.BaselineEvaluationID == nil {
		t.Fatalf("evaluation %s not scored: %+v", key, run)
	}
	proposal := draft
	proposal.Evaluation = reportlearning.EvaluationRef{
		EvaluationID:   run.EvaluationID,
		BaselineEvalID: *run.BaselineEvaluationID,
		ContentDigest:  draft.ContentDigest,
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", companyID), proposal, ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create pending proposal %s status=%d body=%s", key, rec.Code, rec.Body.String())
	}
	var created struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID <= 0 || created.Status != db.ReportingProposalStatusPending {
		t.Fatalf("create proposal response = %s (%v)", rec.Body.String(), err)
	}
	stored, err := d.GetReportingProposal(context.Background(), companyID, created.ID)
	if err != nil || stored == nil || stored.Status != db.ReportingProposalStatusPending {
		t.Fatalf("stored pending proposal = %+v, %v", stored, err)
	}
	return stored
}

func phase11UsageCount(t *testing.T, d *db.DB, companyID int64) int {
	t.Helper()
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1`, companyID).Scan(&n); err != nil {
		t.Fatalf("count reporting usage: %v", err)
	}
	return n
}

// TestPhase11EndToEndReleaseRehearsal runs the release-gate workflow through
// the routed HTTP stack with two companies, synthetic feedback and a
// deterministic reviewer: named login, evaluation, pending review, approval,
// shadow/approved generation, stale decision, artifact drift, rollback,
// emergency off, owner revocation, recorded denials, and unchanged SARIF and
// finding eligibility.
func TestPhase11EndToEndReleaseRehearsal(t *testing.T) {
	s, d, dir := newPhase9Server(t)
	phase8SetRBAC(t, d, false)
	ctx := context.Background()
	companyA := newReportingOwnerServerCompany(t, d)
	companyB := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)
	prefix := fmt.Sprintf("phase11-%d", time.Now().UnixNano())

	aliceName := phase8UniqueName("phase11-alice")
	aliceID := phase8GrantOwner(t, s, admin, companyA, aliceName, "owner-password-123")
	alice := phase8Login(t, s, aliceName, "owner-password-123")
	bobName := phase8UniqueName("phase11-bob")
	phase8GrantOwner(t, s, admin, companyB, bobName, "owner-password-123")
	bob := phase8Login(t, s, bobName, "owner-password-123")

	// Synthetic feedback exists for both companies.
	_ = newReportingApprovalFeedback(t, d, companyA)
	_ = newReportingApprovalFeedback(t, d, companyB)

	// SARIF and finding eligibility fixtures are captured before any learning
	// mutation and compared unchanged after the workflow.
	sarifFindings := []report.SARIFFinding{{
		ID: 1, VulnClass: "sqli", Name: "Synthetic SQL injection", Severity: "high",
		Summary: "Synthetic finding for release rehearsal", Target: "https://example.test/search",
	}}
	sarifBefore := report.BuildSARIF(sarifFindings, report.SARIFOptions{ToolVersion: "phase11"})
	sarifBeforeJSON, err := json.Marshal(sarifBefore)
	if err != nil {
		t.Fatal(err)
	}
	eligibleFindings := []verify.ReportableFinding{{
		ID: 1, Severity: "high", Status: db.FindingConfirmed, HasReproduce: true,
	}}
	if err := verify.CheckReportable(eligibleFindings); err != nil {
		t.Fatalf("eligible finding blocked before workflow: %v", err)
	}
	blockedFindings := []verify.ReportableFinding{{
		ID: 2, Severity: "high", Status: db.FindingConfirmed, HasReproduce: false,
	}}
	if err := verify.CheckReportable(blockedFindings); err == nil {
		t.Fatal("unproven confirmed finding was eligible before workflow")
	}

	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "off")
	baseline := phase9Generate(t, s, dir, companyA, prefix+"-baseline", "off")
	if baseline.intro != "Baseline Intro" {
		t.Fatalf("initial baseline intro = %q", baseline.intro)
	}
	if phase11UsageCount(t, d, companyA) != 0 {
		t.Fatal("off-mode baseline generation wrote usage")
	}

	// Named owner evaluates a draft and creates a pending proposal. The
	// pointer stays at baseline and another company's owner cannot read it.
	draftA := phase9Draft(t, d, companyA, "skeleton/en-US/methodology.json", phase9BaseMeth, phase9RevAMeth, nil)
	pendingA := phase11CreatePending(t, s, d, companyA, alice, prefix+"-eval-a", draftA)
	var currentCount int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_current WHERE company_id=$1`, companyA).Scan(&currentCount); err != nil || currentCount != 0 {
		t.Fatalf("pending proposal moved pointer: count=%d err=%v", currentCount, err)
	}
	rec := phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", companyA), nil, alice)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"pending"`) {
		t.Fatalf("owner review queue status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals/%d?company_id=%d", pendingA.ID, companyA), nil, bob)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-company detail status=%d body=%s", rec.Code, rec.Body.String())
	}
	if audits := phase8DeniedAudits(t, d, companyA, "get_proposal"); len(audits) != 1 ||
		audits[0].Detail["reason_code"] != "owner_membership_required" {
		t.Fatalf("cross-company detail audits = %+v", audits)
	}
	// Cross-company owner cannot decide either.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", pendingA.ID, companyA),
		map[string]any{"expected_current_id": 0, "reason": "cross-company attempt"}, bob)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-company approve status=%d body=%s", rec.Code, rec.Body.String())
	}
	if audits := phase8DeniedAudits(t, d, companyA, "approve_proposal"); len(audits) != 1 ||
		audits[0].Detail["reason_code"] != "owner_membership_required" {
		t.Fatalf("cross-company decision audits = %+v", audits)
	}
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_current WHERE company_id=$1`, companyA).Scan(&currentCount); err != nil || currentCount != 0 {
		t.Fatalf("denied decision moved pointer: count=%d err=%v", currentCount, err)
	}

	// Approve A with the exact baseline expectation.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", pendingA.ID, companyA),
		map[string]any{"expected_current_id": 0, "reason": "phase11 approve A"}, alice)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve A status=%d body=%s", rec.Code, rec.Body.String())
	}
	a, err := d.CurrentReportingProposal(ctx, companyA)
	if err != nil || a == nil || a.ID != pendingA.ID {
		t.Fatalf("current after approve A = %+v, %v", a, err)
	}

	// A stale decision for B must never overwrite A.
	draftB := phase9Draft(t, d, companyA, "skeleton/en-US/methodology.json", phase9RevAMeth, phase9RevBMeth, a)
	pendingB := phase11CreatePending(t, s, d, companyA, alice, prefix+"-eval-b", draftB)
	decisionCountBefore := 0
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, companyA).Scan(&decisionCountBefore); err != nil {
		t.Fatal(err)
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", pendingB.ID, companyA),
		map[string]any{"expected_current_id": 0, "reason": "stale baseline expectation"}, alice)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale approve status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err := d.CurrentReportingProposal(ctx, companyA)
	if err != nil || current == nil || current.ID != a.ID {
		t.Fatalf("stale decision overwrote current: %+v, %v", current, err)
	}
	var decisionCountAfter int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, companyA).Scan(&decisionCountAfter); err != nil || decisionCountAfter != decisionCountBefore {
		t.Fatalf("stale decision wrote history: %d -> %d (%v)", decisionCountBefore, decisionCountAfter, err)
	}
	staleAudit := false
	for _, audit := range phase8DeniedAudits(t, d, companyA, "approve_proposal") {
		if audit.Detail["reason_code"] == "stale_pointer" {
			staleAudit = true
		}
	}
	if !staleAudit {
		t.Fatal("stale decision left no recorded denial")
	}

	// Shadow mode computes against a private copy and leaves the deliverable baseline.
	shadow := phase9Generate(t, s, dir, companyA, prefix+"-shadow", "shadow")
	if shadow.intro != "Baseline Intro" {
		t.Fatalf("shadow generation intro = %q, want baseline", shadow.intro)
	}
	var shadowUsage int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1 AND outcome='shadow'`, companyA).Scan(&shadowUsage); err != nil || shadowUsage != 1 {
		t.Fatalf("shadow usage rows = %d, %v", shadowUsage, err)
	}

	// Approved mode consumes the retained A revision.
	genA := phase9Generate(t, s, dir, companyA, prefix+"-approved-a", "approved")
	if genA.intro != "Revision A Intro" {
		t.Fatalf("approved A intro = %q", genA.intro)
	}
	var appliedUsage int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1 AND outcome='applied'`, companyA).Scan(&appliedUsage); err != nil || appliedUsage != 1 {
		t.Fatalf("applied usage rows = %d, %v", appliedUsage, err)
	}

	// Local asset drift: ordinary approved generation falls back and records both
	// a fallback usage event and an integrity event.
	methPath := filepath.Join(dir, "report-generation", "skeleton", "en-US", "methodology.json")
	toolsPath := filepath.Join(dir, "report-generation", "skeleton", "en-US", "tools.json")
	if err := os.WriteFile(methPath, []byte(phase9DriftMeth), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolsPath, []byte(phase9DriftTools), 0o600); err != nil {
		t.Fatal(err)
	}
	drifted := phase9Generate(t, s, dir, companyA, prefix+"-drift", "approved")
	if drifted.intro != "Drifted Local Intro" {
		t.Fatalf("drift fallback intro = %q", drifted.intro)
	}
	var fallbackRows, integrityRows int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1 AND outcome='fallback' AND reason='local_asset_drift'`, companyA).Scan(&fallbackRows); err != nil || fallbackRows != 1 {
		t.Fatalf("drift fallback rows = %d, %v", fallbackRows, err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM reporting_integrity_events WHERE company_id=$1 AND reason_code='local_asset_drift'`, companyA).Scan(&integrityRows); err != nil || integrityRows != 1 {
		t.Fatalf("drift integrity rows = %d, %v", integrityRows, err)
	}

	// Approve B with A's exact current pointer, then roll B back to A.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", pendingB.ID, companyA),
		map[string]any{
			"expected_current_id": a.ID, "expected_current_digest": a.ProposalDigest,
			"reason": "phase11 approve B",
		}, alice)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve B status=%d body=%s", rec.Code, rec.Body.String())
	}
	b, err := d.CurrentReportingProposal(ctx, companyA)
	if err != nil || b == nil || b.ID != pendingB.ID {
		t.Fatalf("current after approve B = %+v, %v", b, err)
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/rollback?company_id=%d", a.ID, companyA),
		map[string]any{
			"expected_current_id": b.ID, "expected_current_digest": b.ProposalDigest,
			"reason": "phase11 rollback B to A",
		}, alice)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback B->A status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err = d.CurrentReportingProposal(ctx, companyA)
	if err != nil || current == nil || current.ID != a.ID {
		t.Fatalf("current after rollback = %+v, %v", current, err)
	}
	restored := phase9Generate(t, s, dir, companyA, prefix+"-restored-a", "approved")
	if restored.intro != "Revision A Intro" {
		t.Fatalf("restored A intro = %q", restored.intro)
	}
	if !bytes.Equal(restored.docJSON, genA.docJSON) {
		t.Fatal("restored A rendered document differs from original approved A generation")
	}

	// Emergency disable: restore local baseline files for the next job and set
	// mode off. The deliverable must use baseline inputs and write no usage.
	if err := os.WriteFile(methPath, []byte(phase9BaseMeth), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolsPath, []byte(phase9BaseTools), 0o600); err != nil {
		t.Fatal(err)
	}
	usageBeforeOff := phase11UsageCount(t, d, companyA)
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "off")
	offGen := phase9Generate(t, s, dir, companyA, prefix+"-off", "off")
	if offGen.intro != "Baseline Intro" {
		t.Fatalf("off generation intro = %q, want baseline", offGen.intro)
	}
	var offBundle struct {
		AppliedProposalDigest    string `json:"applied_proposal_digest"`
		AppliedAssetBundleDigest string `json:"applied_asset_bundle_digest"`
	}
	if err := json.Unmarshal(offGen.bundleJSON, &offBundle); err != nil {
		t.Fatal(err)
	}
	if offBundle.AppliedProposalDigest != "" || offBundle.AppliedAssetBundleDigest != "" {
		t.Fatalf("off generation applied reporting assets: %+v", offBundle)
	}
	if got := phase11UsageCount(t, d, companyA); got != usageBeforeOff {
		t.Fatalf("off generation recorded usage: %d -> %d", usageBeforeOff, got)
	}
	current, err = d.CurrentReportingProposal(ctx, companyA)
	if err != nil || current == nil || current.ID != a.ID {
		t.Fatalf("off mode should leave history/pointer intact: %+v, %v", current, err)
	}
	// The other company's pointer and rows are untouched.
	if otherCurrent, err := d.CurrentReportingProposal(ctx, companyB); err != nil || otherCurrent != nil {
		t.Fatalf("company B pointer changed: %+v, %v", otherCurrent, err)
	}
	var companyBUsage int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1`, companyB).Scan(&companyBUsage); err != nil || companyBUsage != 0 {
		t.Fatalf("company B usage rows = %d, %v", companyBUsage, err)
	}

	// SARIF and finding eligibility remain independent of the reporting state.
	if deliverableConsumesSkillInputs("sarif") {
		t.Fatal("SARIF must not consume reporting skill inputs")
	}
	sarifAfterJSON, err := json.Marshal(report.BuildSARIF(sarifFindings, report.SARIFOptions{ToolVersion: "phase11"}))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sarifBeforeJSON, sarifAfterJSON) {
		t.Fatal("SARIF output changed after reporting-learning workflow")
	}
	if err := verify.CheckReportable(eligibleFindings); err != nil {
		t.Fatalf("eligible finding blocked after workflow: %v", err)
	}
	if err := verify.CheckReportable(blockedFindings); err == nil {
		t.Fatal("unproven confirmed finding became eligible after workflow")
	}
	provisional := []verify.ReportableFinding{{
		ID: 3, Severity: "low", Status: db.FindingResolved, HasReproduce: true, Provisional: true,
	}}
	if err := verify.CheckReportable(provisional); err == nil {
		t.Fatal("provisional verdict became eligible after workflow")
	}

	// Revoking the named owner denies the next routed request and records one
	// denial, with no pointer or decision change.
	rec = phase8Request(t, s.Handler(), http.MethodDelete,
		fmt.Sprintf("/api/reporting/owners/%d?company_id=%d", aliceID, companyA), nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke owner status=%d body=%s", rec.Code, rec.Body.String())
	}
	decisionsBeforeRevoked := 0
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, companyA).Scan(&decisionsBeforeRevoked); err != nil {
		t.Fatal(err)
	}
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", companyA), nil, alice)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("revoked owner status=%d body=%s", rec.Code, rec.Body.String())
	}
	if audits := phase8DeniedAudits(t, d, companyA, "list_proposals"); len(audits) != 1 ||
		audits[0].Detail["reason_code"] != "owner_membership_required" {
		t.Fatalf("revoked-owner audits = %+v", audits)
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/rollback/baseline?company_id=%d", companyA),
		map[string]any{
			"expected_current_id": a.ID, "expected_current_digest": a.ProposalDigest,
			"reason": "revoked owner attempt",
		}, alice)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("revoked owner decision status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err = d.CurrentReportingProposal(ctx, companyA)
	if err != nil || current == nil || current.ID != a.ID {
		t.Fatalf("revoked owner changed pointer: %+v, %v", current, err)
	}
	var decisionsFinal int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, companyA).Scan(&decisionsFinal); err != nil || decisionsFinal != decisionsBeforeRevoked {
		t.Fatalf("revoked owner wrote history: %d -> %d (%v)", decisionsBeforeRevoked, decisionsFinal, err)
	}
}
