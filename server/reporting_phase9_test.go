package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/internal/reportlearning/evaluation"
	"github.com/blackdragon/blackdragon/report"
)

const (
	phase9BaseMeth   = `{"intro":"Baseline Intro","phases":[{"name":"Recon","desc":"Review"}]}` + "\n"
	phase9RevAMeth   = `{"intro":"Revision A Intro","phases":[{"name":"Recon","desc":"Review A"}]}` + "\n"
	phase9RevBMeth   = `{"intro":"Revision B Intro","phases":[{"name":"Recon","desc":"Review B"}]}` + "\n"
	phase9DriftMeth  = `{"intro":"Drifted Local Intro","phases":[{"name":"Recon","desc":"Drift"}]}` + "\n"
	phase9BaseTools  = `[{"name":"Nmap","desc":"Baseline scan"}]` + "\n"
	phase9DriftTools = `[{"name":"DriftTool","desc":"Drifted scan"}]` + "\n"
)

func phase9Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func newPhase9Server(t *testing.T) (*Server, *db.DB, string) {
	t.Helper()
	s, d := newPhase8Server(t)
	dir := t.TempDir()
	if err := report.SeedSkillFiles(dir); err != nil {
		t.Fatalf("SeedSkillFiles: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report-generation", "skeleton", "en-US", "methodology.json"), []byte(phase9BaseMeth), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report-generation", "skeleton", "en-US", "tools.json"), []byte(phase9BaseTools), 0o600); err != nil {
		t.Fatal(err)
	}
	s.skillDir = dir
	return s, d, dir
}

func phase9Owner(t *testing.T, s *Server, d *db.DB, company int64) (string, int64) {
	t.Helper()
	admin := phase8AdminToken(t, s)
	name := phase8UniqueName("phase9-owner")
	uid := phase8GrantOwner(t, s, admin, company, name, "owner-password-123")
	token := phase8Login(t, s, name, "owner-password-123")
	return token, uid
}

func phase9Draft(t *testing.T, d *db.DB, company int64, target, before, after string, rollback *db.ReportingProposal) reportlearning.Proposal {
	t.Helper()
	p := reportingApprovalBaseProposal(company, rollback,
		[]reportlearning.ProposalFeedback{newReportingApprovalFeedback(t, d, company)})
	p.Changes = []reportlearning.ProposalChange{{
		Target: target, Locale: "en-US", Before: before, After: after,
	}}
	p.ReviewedAssetDigests = map[string]string{target: phase9Hash(before)}
	p.ContentDigest = p.ComputeContentDigest()
	return p
}

func phase9CreateAndApprove(t *testing.T, s *Server, d *db.DB, company int64, ownerToken, key string, draft reportlearning.Proposal, expectedID int64, expectedDigest string) *db.ReportingProposal {
	t.Helper()
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/evaluations?company_id=%d", company),
		phase8EvaluationBody(key, draft), ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("evaluate %s status=%d body=%s", key, rec.Code, rec.Body.String())
	}
	run := decodePhase8Run(t, rec)
	if run.Status != db.EvaluationRunStatusScored {
		t.Fatalf("evaluation %s not scored: %+v", key, run)
	}
	proposal := draft
	proposal.Evaluation = reportlearning.EvaluationRef{
		EvaluationID:   run.EvaluationID,
		BaselineEvalID: *run.BaselineEvaluationID,
		ContentDigest:  draft.ContentDigest,
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals?company_id=%d", company), proposal, ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create proposal %s status=%d body=%s", key, rec.Code, rec.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID <= 0 {
		t.Fatalf("create proposal response: %s (%v)", rec.Body.String(), err)
	}
	body := map[string]any{"expected_current_id": expectedID, "reason": "phase 9 " + key}
	if expectedID > 0 {
		if len(expectedDigest) != 64 {
			t.Fatalf("expected digest missing for %s", key)
		}
		body["expected_current_digest"] = expectedDigest
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/approve?company_id=%d", created.ID, company), body, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve %s status=%d body=%s", key, rec.Code, rec.Body.String())
	}
	stored, err := d.GetReportingProposal(context.Background(), company, created.ID)
	if err != nil || stored == nil {
		t.Fatalf("load approved proposal %d: %v", created.ID, err)
	}
	return stored
}

func phase9ApproveAB(t *testing.T, s *Server, d *db.DB, dir string, company int64, ownerToken, prefix string) (*db.ReportingProposal, *db.ReportingProposal) {
	t.Helper()
	a := phase9CreateAndApprove(t, s, d, company, ownerToken, prefix+"-eval-a",
		phase9Draft(t, d, company, "skeleton/en-US/methodology.json", phase9BaseMeth, phase9RevAMeth, nil), 0, "")
	b := phase9CreateAndApprove(t, s, d, company, ownerToken, prefix+"-eval-b",
		phase9Draft(t, d, company, "skeleton/en-US/methodology.json", phase9RevAMeth, phase9RevBMeth, a), a.ID, a.ProposalDigest)
	return a, b
}

type phase9GenerationResult struct {
	bundleJSON   []byte
	bundleDigest string
	docJSON      []byte
	intro        string
}

func phase9Generate(t *testing.T, s *Server, dir string, company int64, taskID, mode string) phase9GenerationResult {
	t.Helper()
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", mode)
	in := &report.GenInput{CompanyName: "Acme Security", ClientName: "Client", ProjectName: "Project", Locale: "en-US", SkillDir: dir}
	report.ResolveGenInput(in)
	record := s.applyReportingGenerationGuidance(context.Background(), &Task{ID: taskID, CompanyIDs: []int64{company}}, in, "docx")
	doc := report.BuildDoc(context.Background(), nil, in)
	raw, err := in.Bundle.CanonicalJSON()
	if err != nil {
		t.Fatalf("bundle canonical JSON: %v", err)
	}
	docJSON, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	res := phase9GenerationResult{bundleJSON: append([]byte(nil), raw...), bundleDigest: in.Bundle.Digest(), docJSON: docJSON, intro: doc.MethodologyIntro}
	if record != nil {
		record()
	}
	return res
}

func TestPhase9RetainedAssetsRollbackAndBaselineHTTP(t *testing.T) {
	s, d, dir := newPhase9Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	ownerToken, _ := phase9Owner(t, s, d, company)
	ctx := context.Background()

	baseline := phase9Generate(t, s, dir, company, "phase9-baseline", "off")
	if baseline.intro != "Baseline Intro" {
		t.Fatalf("baseline intro = %q", baseline.intro)
	}
	a := phase9CreateAndApprove(t, s, d, company, ownerToken, "phase9-main-eval-a",
		phase9Draft(t, d, company, "skeleton/en-US/methodology.json", phase9BaseMeth, phase9RevAMeth, nil), 0, "")
	genA := phase9Generate(t, s, dir, company, "phase9-gen-a", "approved")
	if genA.intro != "Revision A Intro" {
		t.Fatalf("A generation intro = %q", genA.intro)
	}
	b := phase9CreateAndApprove(t, s, d, company, ownerToken, "phase9-main-eval-b",
		phase9Draft(t, d, company, "skeleton/en-US/methodology.json", phase9RevAMeth, phase9RevBMeth, a), a.ID, a.ProposalDigest)
	genB := phase9Generate(t, s, dir, company, "phase9-gen-b", "approved")
	if genB.intro != "Revision B Intro" {
		t.Fatalf("B generation intro = %q", genB.intro)
	}

	// Approving captured immutable baseline and revision bundles linked to A/B.
	baseBundle, err := d.GetReportingBaselineBundle(ctx, company)
	if err != nil || baseBundle == nil || baseBundle.Manifest.Kind != db.ReportingAssetKindBaseline {
		t.Fatalf("baseline bundle = %+v, %v", baseBundle, err)
	}
	aBundle, err := d.GetReportingProposalBundle(ctx, company, a.ID)
	if err != nil || aBundle == nil || aBundle.Manifest.ProposalID != a.ID || aBundle.Manifest.ParentBundleID != baseBundle.ID {
		t.Fatalf("A bundle = %+v, %v", aBundle, err)
	}
	bBundle, err := d.GetReportingProposalBundle(ctx, company, b.ID)
	if err != nil || bBundle == nil || bBundle.Manifest.ProposalID != b.ID || bBundle.Manifest.ParentBundleID != aBundle.ID ||
		bBundle.Manifest.ParentProposalID != a.ID || bBundle.Manifest.ParentBundleDigest != aBundle.ManifestDigest {
		t.Fatalf("B bundle = %+v, %v", bBundle, err)
	}
	if aBundle.Manifest.GitRevision == "" || len(aBundle.Manifest.GitReviewDigest) != 64 ||
		aBundle.Manifest.EvaluationRunID == 0 || len(aBundle.Manifest.EvaluationInputID) != 64 ||
		aBundle.Manifest.EvaluationEvidenceDigest == "" || len(aBundle.Manifest.CorpusDigest) != 64 {
		t.Fatalf("A manifest missing trusted/evaluator bindings: %+v", aBundle.Manifest)
	}
	if len(bBundle.Files) != len(baseBundle.Files) {
		t.Fatalf("revision bundle files = %d, baseline files = %d", len(bBundle.Files), len(baseBundle.Files))
	}

	// Local skill files drift: ordinary approved generation falls back safely
	// and records both the fallback and an integrity event.
	methPath := filepath.Join(dir, "report-generation", "skeleton", "en-US", "methodology.json")
	toolsPath := filepath.Join(dir, "report-generation", "skeleton", "en-US", "tools.json")
	if err := os.WriteFile(methPath, []byte(phase9DriftMeth), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolsPath, []byte(phase9DriftTools), 0o600); err != nil {
		t.Fatal(err)
	}
	drifted := phase9Generate(t, s, dir, company, "phase9-gen-drift", "approved")
	if drifted.intro != "Drifted Local Intro" {
		t.Fatalf("drift fallback intro = %q, want local baseline", drifted.intro)
	}
	var fallbacks, integrityEvents int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1 AND outcome='fallback' AND reason='local_asset_drift'`, company).Scan(&fallbacks); err != nil || fallbacks != 1 {
		t.Fatalf("drift fallback rows = %d, %v", fallbacks, err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM reporting_integrity_events WHERE company_id=$1 AND reason_code='local_asset_drift'`, company).Scan(&integrityEvents); err != nil || integrityEvents != 1 {
		t.Fatalf("drift integrity events = %d, %v", integrityEvents, err)
	}

	// Explicit rollback B -> A restores the retained A assets and exact
	// deterministic input manifest/rendered sections even after local drift.
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/rollback?company_id=%d", a.ID, company),
		map[string]any{
			"expected_current_id":     b.ID,
			"expected_current_digest": b.ProposalDigest,
			"reason":                  "restore retained A",
		}, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback B->A status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != a.ID {
		t.Fatalf("current after B->A = %+v, %v", current, err)
	}
	state, err := d.GetReportingRestoreState(ctx, company)
	if err != nil || state == nil || state.TargetProposalID != a.ID || state.BundleID != aBundle.ID {
		t.Fatalf("restore state after B->A = %+v, %v", state, err)
	}
	genRestoredA := phase9Generate(t, s, dir, company, "phase9-gen-restored-a", "approved")
	if genRestoredA.intro != "Revision A Intro" {
		t.Fatalf("restored A intro = %q", genRestoredA.intro)
	}
	if !bytes.Equal(genRestoredA.bundleJSON, genA.bundleJSON) || genRestoredA.bundleDigest != genA.bundleDigest {
		t.Fatalf("restored A manifest differs from original A:\nrestored=%s\noriginal=%s", genRestoredA.bundleJSON, genA.bundleJSON)
	}
	if !bytes.Equal(genRestoredA.docJSON, genA.docJSON) {
		t.Fatalf("restored A rendered document differs from original A")
	}

	// Explicit restore of the retained initial baseline.
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/rollback/baseline?company_id=%d", company),
		map[string]any{
			"expected_current_id":     a.ID,
			"expected_current_digest": a.ProposalDigest,
			"reason":                  "restore retained initial baseline",
		}, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback baseline status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err = d.CurrentReportingProposal(ctx, company)
	if err != nil || current != nil {
		t.Fatalf("current after baseline restore = %+v, %v; want nil", current, err)
	}
	state, err = d.GetReportingRestoreState(ctx, company)
	if err != nil || state == nil || state.TargetProposalID != 0 || state.BundleID != baseBundle.ID {
		t.Fatalf("restore state after baseline = %+v, %v", state, err)
	}
	var baselineDecisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_baseline_restore_decisions WHERE company_id=$1 AND previous_proposal_id=$2`, company, a.ID).Scan(&baselineDecisions); err != nil || baselineDecisions != 1 {
		t.Fatalf("baseline restore decisions = %d, %v", baselineDecisions, err)
	}
	genBaseline := phase9Generate(t, s, dir, company, "phase9-gen-restored-baseline", "approved")
	if genBaseline.intro != "Baseline Intro" {
		t.Fatalf("restored baseline intro = %q", genBaseline.intro)
	}
	if !bytes.Equal(genBaseline.docJSON, baseline.docJSON) {
		t.Fatal("restored baseline rendered document differs from initial baseline")
	}
	var baselineDigests struct {
		TemplateDigests map[string]string `json:"template_digests"`
	}
	if err := json.Unmarshal(genBaseline.bundleJSON, &baselineDigests); err != nil {
		t.Fatal(err)
	}
	if baselineDigests.TemplateDigests["skeleton/en-US/methodology.json"] != phase9Hash(phase9BaseMeth) ||
		baselineDigests.TemplateDigests["skeleton/en-US/tools.json"] != phase9Hash(phase9BaseTools) {
		t.Fatalf("restored baseline template digests = %+v", baselineDigests.TemplateDigests)
	}

	// Explicit restore never overwrites local files.
	if got, _ := os.ReadFile(methPath); string(got) != phase9DriftMeth {
		t.Fatalf("local methodology was overwritten: %q", got)
	}
	if got, _ := os.ReadFile(toolsPath); string(got) != phase9DriftTools {
		t.Fatalf("local tools were overwritten: %q", got)
	}
}

func TestPhase9CorruptRetainedContentBlocksRollback(t *testing.T) {
	s, d, dir := newPhase9Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	ownerToken, _ := phase9Owner(t, s, d, company)
	ctx := context.Background()
	a, b := phase9ApproveAB(t, s, d, dir, company, ownerToken, "phase9-corrupt")
	aBundle, err := d.GetReportingProposalBundle(ctx, company, a.ID)
	if err != nil || aBundle == nil {
		t.Fatalf("A bundle = %+v, %v", aBundle, err)
	}
	// Corrupt retained content by deleting one asset file directly.
	if _, err := d.Exec(`DELETE FROM reporting_asset_files WHERE bundle_id=$1 AND path=$2`, aBundle.ID, "skeleton/en-US/tools.json"); err != nil {
		t.Fatal(err)
	}
	var beforeDecisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, company).Scan(&beforeDecisions); err != nil {
		t.Fatal(err)
	}
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/rollback?company_id=%d", a.ID, company),
		map[string]any{
			"expected_current_id":     b.ID,
			"expected_current_digest": b.ProposalDigest,
			"reason":                  "rollback onto corrupted archive",
		}, ownerToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("corrupt rollback status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != b.ID {
		t.Fatalf("current after refused corrupt rollback = %+v, %v; want B", current, err)
	}
	state, err := d.GetReportingRestoreState(ctx, company)
	if err != nil || state != nil {
		t.Fatalf("failed rollback set restore state: %+v, %v", state, err)
	}
	var afterDecisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, company).Scan(&afterDecisions); err != nil {
		t.Fatal(err)
	}
	if afterDecisions != beforeDecisions {
		t.Fatalf("failed rollback wrote decisions: %d -> %d", beforeDecisions, afterDecisions)
	}
	events, err := d.ListReportingIntegrityEvents(ctx, company, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.ReasonCode == "decision_integrity_blocked" {
			found = true
		}
	}
	if !found {
		t.Fatalf("corrupt rollback left no integrity event: %+v", events)
	}
}

func TestPhase9ChangedRubricAndWithdrawnFeedbackBlockDecisions(t *testing.T) {
	s, d, dir := newPhase9Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	ownerToken, _ := phase9Owner(t, s, d, company)
	ctx := context.Background()
	a, b := phase9ApproveAB(t, s, d, dir, company, ownerToken, "phase9-guards")

	// Rubric drift blocks rollback and makes generation fall back safely.
	oldRubric := reportingRubricSource
	reportingRubricSource = func() evaluation.Rubric {
		r := evaluation.DefaultRubric
		r.Revision = "report-rubric-drift"
		return r
	}
	t.Cleanup(func() { reportingRubricSource = oldRubric })
	rec := phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/rollback?company_id=%d", a.ID, company),
		map[string]any{
			"expected_current_id":     b.ID,
			"expected_current_digest": b.ProposalDigest,
		}, ownerToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("rubric-drift rollback status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != b.ID {
		t.Fatalf("current after rubric-drift rollback = %+v, %v", current, err)
	}
	gen := phase9Generate(t, s, dir, company, "phase9-gen-rubric-drift", "approved")
	if gen.intro != "Baseline Intro" {
		t.Fatalf("rubric drift generation intro = %q, want fallback baseline", gen.intro)
	}
	var fallbackCount int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1 AND outcome='fallback' AND reason='proposal_ineligible'`, company).Scan(&fallbackCount); err != nil || fallbackCount != 1 {
		t.Fatalf("rubric drift fallback usage = %d, %v", fallbackCount, err)
	}
	reportingRubricSource = oldRubric

	// Withdrawing a supporting feedback source blocks rollback to that revision.
	propA, err := decodeReportingProposalModel(a.ProposalJSON)
	if err != nil || len(propA.Feedback) == 0 {
		t.Fatalf("decode A feedback: %v", err)
	}
	if _, err := d.Exec(`DELETE FROM report_feedback WHERE id=$1`, propA.Feedback[0].ID); err != nil {
		t.Fatal(err)
	}
	rec = phase8Request(t, s.Handler(), http.MethodPost,
		fmt.Sprintf("/api/reporting/proposals/%d/rollback?company_id=%d", a.ID, company),
		map[string]any{
			"expected_current_id":     b.ID,
			"expected_current_digest": b.ProposalDigest,
		}, ownerToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("withdrawn-feedback rollback status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err = d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != b.ID {
		t.Fatalf("current after withdrawn-feedback rollback = %+v, %v", current, err)
	}
}

func TestPhase9CrossCompanyReferencesDenied(t *testing.T) {
	s, d, dir := newPhase9Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	other := newReportingOwnerServerCompany(t, d)
	ownerToken, _ := phase9Owner(t, s, d, company)
	ctx := context.Background()
	_, b := phase9ApproveAB(t, s, d, dir, company, ownerToken, "phase9-ref")
	// A proposal created in another company must never be readable or usable
	// through this company's scope.
	otherToken, _ := phase9Owner(t, s, d, other)
	otherDraft := phase9Draft(t, d, other, "skeleton/en-US/methodology.json", phase9BaseMeth, phase9RevAMeth, nil)
	otherA := phase9CreateAndApprove(t, s, d, other, otherToken, "phase9-other-a", otherDraft, 0, "")
	rec := phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals/%d?company_id=%d", otherA.ID, company), nil, ownerToken)
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Fatalf("cross-company proposal detail status=%d body=%s", rec.Code, rec.Body.String())
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != b.ID {
		t.Fatalf("company current changed after cross-company read: %+v, %v", current, err)
	}
}
