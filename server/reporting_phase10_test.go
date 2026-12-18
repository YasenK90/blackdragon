package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

func phase10SeedMetrics(t *testing.T, d *db.DB, company int64) (manifest *db.ReportingGenerationManifest, taskID string) {
	t.Helper()
	ctx := context.Background()
	taskID = fmt.Sprintf("phase10-task-%d", time.Now().UnixNano())
	bundle := []byte(`{"schema_version":1,"locale":"en-US","template_digests":{"skeleton/en-US/methodology.json":"` + strings.Repeat("a", 64) + `"}}`)
	m, err := d.RecordReportingGenerationManifest(ctx, db.ReportingGenerationManifestInput{
		CompanyID: company, TaskID: taskID,
		Format: "docx", Locale: "en-US", Mode: db.ReportingUsageModeApproved, Outcome: "applied",
		Bundle: bundle, BundleDigest: reportingSHA256Hex(bundle),
		OutputDigest: reportingSHA256Hex([]byte("final-artifact")), OutputSize: 14,
		AppRevision: "phase10-test",
	})
	if err != nil {
		t.Fatalf("seed manifest: %v", err)
	}
	if _, err := d.RecordReportingGenerationMetric(ctx, db.ReportingGenerationMetricInput{
		CompanyID: company, TaskID: taskID, Format: "docx", Locale: "en-US",
		Mode: db.ReportingUsageModeApproved, Status: db.ReportingGenerationStatusFailed,
		FailureStage: "rendering", ErrorCode: "render_failed", RenderingError: true,
		LatencyMS: reportingTestInt64(150), SnapshotIntegrity: db.ReportingSnapshotIntegrityUnavailable,
		UnavailableControls: []string{"tokens", "cost"},
	}); err != nil {
		t.Fatalf("seed failure metric: %v", err)
	}
	if _, err := d.RecordReportingGenerationMetric(ctx, db.ReportingGenerationMetricInput{
		CompanyID: company, ManifestID: &m.ID, TaskID: taskID,
		Format: "docx", Locale: "en-US", Mode: db.ReportingUsageModeApproved,
		Status: db.ReportingGenerationStatusDelivered, LatencyMS: reportingTestInt64(250),
		InputTokens: reportingTestInt64(1000), OutputTokens: reportingTestInt64(500),
		CostMicros: reportingTestInt64(250000), FallbackCount: 1,
		SnapshotIntegrity: db.ReportingSnapshotIntegrityOK, UnavailableControls: []string{},
	}); err != nil {
		t.Fatalf("seed delivered metric: %v", err)
	}
	// One evaluation criterion result for quality aggregation.
	rec := db.EvaluationRecord{
		CompanyID: company, ContentDigest: reportingApprovalHex("phase10-content"),
		RubricRevision:  "rubric@sha256:" + reportingApprovalHex("phase10-rubric"),
		SubjectIdentity: "author:phase10", ReviewerIdentity: "reviewer:phase10",
		Calibration: db.EvaluationCalibrationPassed, Status: db.EvaluationStatusScored,
	}
	evalID, err := d.SaveEvaluation(ctx, rec)
	if err != nil {
		t.Fatalf("seed evaluation: %v", err)
	}
	if err := d.SaveCriterionResults(ctx, evalID, []db.CriterionResultRow{{
		CriterionID: "accuracy", CasesTotal: 100, CasesPassed: 90, CasesFailed: 10,
		FirstRunFailures: 2, CostMicros: reportingTestInt64(1000), LatencyMS: reportingTestInt64(25),
	}}); err != nil {
		t.Fatalf("seed criterion result: %v", err)
	}
	return m, taskID
}

func reportingTestInt64(v int64) *int64 { return &v }

func TestPhase10MetricsAPIOwnerScopedAndUnavailableDenominators(t *testing.T) {
	s, d := newPhase8Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	other := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)

	ownerName := phase8UniqueName("phase10-owner")
	phase8GrantOwner(t, s, admin, company, ownerName, "owner-password-123")
	ownerToken := phase8Login(t, s, ownerName, "owner-password-123")

	otherName := phase8UniqueName("phase10-other-owner")
	phase8GrantOwner(t, s, admin, other, otherName, "owner-password-123")
	otherToken := phase8Login(t, s, otherName, "owner-password-123")

	_, taskID := phase10SeedMetrics(t, d, company)
	// Another company's huge numbers must not leak into the first company.
	phase10SeedMetrics(t, d, other)

	rec := phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/metrics?company_id=%d&window=720h", company), nil, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Generations db.ReportingGenerationStats `json:"generations"`
		Usage       db.ReportingUsageStats      `json:"usage"`
		Evaluations db.ReportingEvaluationStats `json:"evaluations"`
		Quality     db.ReportingQualityStats    `json:"quality"`
		Reliability struct {
			DeliveredRate          *float64 `json:"delivered_rate"`
			RenderFailureRate      *float64 `json:"render_failure_rate"`
			FirstRunFailureRate    *float64 `json:"first_run_failure_rate"`
			PersistenceFailureRate *float64 `json:"persistence_failure_rate"`
			FallbackRate           *float64 `json:"fallback_rate"`
			AccountingErrors       int64    `json:"accounting_errors"`
		} `json:"reliability"`
		Denominators    map[string]int64 `json:"denominators"`
		RevisionHistory []map[string]any `json:"revision_history"`
		RestoreState    any              `json:"restore_state"`
		Monitoring      struct {
			AccountingErrors int64 `json:"accounting_errors"`
		} `json:"monitoring"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode metrics: %v (%s)", err, rec.Body.String())
	}
	if out.Generations.TotalAttempts != 2 || out.Generations.Delivered != 1 || out.Generations.Failed != 1 ||
		out.Generations.FirstRunFailures != 1 || out.Generations.Retries != 1 ||
		out.Generations.RenderingErrors != 1 || out.Generations.FallbackCount != 1 ||
		out.Generations.ManifestCount != 1 {
		t.Fatalf("generation aggregates = %+v", out.Generations)
	}
	if out.Generations.InputTokensTotal == nil || *out.Generations.InputTokensTotal != 1000 ||
		out.Generations.CostMicrosTotal == nil || *out.Generations.CostMicrosTotal != 250000 {
		t.Fatalf("token/cost aggregates = %+v", out.Generations)
	}
	if out.Reliability.DeliveredRate == nil || *out.Reliability.DeliveredRate != 0.5 ||
		out.Reliability.FirstRunFailureRate == nil || *out.Reliability.FirstRunFailureRate != 1.0 ||
		out.Reliability.RenderFailureRate == nil || *out.Reliability.RenderFailureRate != 0.5 ||
		out.Reliability.AccountingErrors != 0 || out.Monitoring.AccountingErrors != 0 {
		t.Fatalf("reliability = %+v monitoring=%+v", out.Reliability, out.Monitoring)
	}
	if out.Usage.FallbackRate != nil {
		t.Fatalf("usage fallback rate = %v, want nil without approved attempts", *out.Usage.FallbackRate)
	}
	if out.Denominators["generation_attempts"] != 2 || out.Denominators["approved_usage_attempts"] != 0 ||
		out.Denominators["evaluations"] != 1 || out.Denominators["evaluated_criterion_cases"] != 100 {
		t.Fatalf("denominators = %+v", out.Denominators)
	}
	if len(out.Quality.Criteria) != 1 || out.Quality.Criteria[0].CriterionID != "accuracy" ||
		out.Quality.Criteria[0].CasesTotal != 100 || out.Quality.Criteria[0].CasesPassed != 90 ||
		out.Quality.Criteria[0].FirstRunFailures != 2 {
		t.Fatalf("quality = %+v", out.Quality)
	}
	if out.RevisionHistory == nil || len(out.RevisionHistory) != 0 || out.RestoreState != nil {
		t.Fatalf("history/restore = %+v / %v", out.RevisionHistory, out.RestoreState)
	}
	if strings.Contains(rec.Body.String(), taskID) {
		t.Fatalf("aggregate metrics exposed the task identifier %q", taskID)
	}

	// /usage remains compatible and carries the extended monitoring sections.
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/usage?company_id=%d", company), nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"generations"`) {
		t.Fatalf("usage compatibility response status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Empty denominators serialize as null/unavailable, not zero.
	emptyCompany := newReportingOwnerServerCompany(t, d)
	emptyName := phase8UniqueName("phase10-empty")
	phase8GrantOwner(t, s, admin, emptyCompany, emptyName, "owner-password-123")
	emptyToken := phase8Login(t, s, emptyName, "owner-password-123")
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/metrics?company_id=%d", emptyCompany), nil, emptyToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty metrics status=%d body=%s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw metrics: %v", err)
	}
	reliability := raw["reliability"].(map[string]any)
	generations := raw["generations"].(map[string]any)
	usage := raw["usage"].(map[string]any)
	if reliability["delivered_rate"] != nil || reliability["first_run_failure_rate"] != nil ||
		usage["fallback_rate"] != nil || generations["latency_avg_ms"] != nil ||
		generations["input_tokens_total"] != nil || generations["cost_micros_total"] != nil {
		t.Fatalf("empty denominators rendered as values: %s", rec.Body.String())
	}
	if raw["restore_state"] != nil {
		t.Fatalf("empty restore_state = %v", raw["restore_state"])
	}

	// Owner-only and company-scoped: other owner, legacy and malformed requests deny.
	for _, tc := range []struct {
		name   string
		target string
		token  string
		want   int
	}{
		{"other-company-owner", fmt.Sprintf("/api/reporting/metrics?company_id=%d", company), otherToken, http.StatusForbidden},
		{"legacy-admin", fmt.Sprintf("/api/reporting/metrics?company_id=%d", company), admin, http.StatusUnauthorized},
		{"bad-window", fmt.Sprintf("/api/reporting/metrics?company_id=%d&window=bogus", company), ownerToken, http.StatusBadRequest},
		{"bad-company", "/api/reporting/metrics?company_id=0", ownerToken, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := phase8Request(t, s.Handler(), http.MethodGet, tc.target, nil, tc.token)
			if rec.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestPhase10GenerationManifestDigestAndRetryHistory(t *testing.T) {
	s, d := newPhase8Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	admin := phase8AdminToken(t, s)
	name := phase8UniqueName("phase10-gen-owner")
	phase8GrantOwner(t, s, admin, company, name, "owner-password-123")
	ownerToken := phase8Login(t, s, name, "owner-password-123")

	dir := t.TempDir()
	if err := report.SeedSkillFiles(dir); err != nil {
		t.Fatalf("SeedSkillFiles: %v", err)
	}
	s.skillDir = dir
	ctx := context.Background()
	taskID := fmt.Sprintf("phase10-gen-%d", time.Now().UnixNano())
	task := &Task{ID: taskID, CompanyIDs: []int64{company}}
	input := &report.GenInput{CompanyName: "Acme", ClientName: "Client", ProjectName: "Project", Locale: "en-US", SkillDir: dir}
	report.ResolveGenInput(input)

	reportsDir := filepath.Join(s.m.dir, "reports")
	if err := os.MkdirAll(reportsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	artifact := []byte("phase10-synthetic-docx-artifact-bytes")
	filename := fmt.Sprintf("task-%s.docx", taskID)
	outPath := filepath.Join(reportsDir, filename)
	if err := os.WriteFile(outPath, artifact, 0o600); err != nil {
		t.Fatal(err)
	}
	reportID, err := d.AddReport(taskID, "phase 10 synthetic", filename, outPath, int64(len(artifact)), "Acme")
	if err != nil {
		t.Fatalf("AddReport: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM reports WHERE id=$1`, reportID) })

	manifest1 := s.finishReportingGeneration(ctx, reportingGenerationSuccess{
		Task: task, TaskID: taskID, Format: "docx", Mode: "observe", UsageOutcome: "observed",
		Input: input, OutputPath: outPath, ReportID: &reportID,
		SnapshotIntegrity: db.ReportingSnapshotIntegrityOK, StartedAt: time.Now(),
	})
	if manifest1 == nil {
		t.Fatal("finishReportingGeneration recorded no manifest")
	}
	wantDigest := sha256.Sum256(artifact)
	if manifest1.OutputDigest != hex.EncodeToString(wantDigest[:]) || manifest1.OutputSize != int64(len(artifact)) {
		t.Fatalf("manifest output = %q/%d, want sha256 of artifact", manifest1.OutputDigest, manifest1.OutputSize)
	}
	loaded, err := d.GetReportingGenerationManifest(ctx, company, manifest1.ID)
	if err != nil || loaded == nil || loaded.OutputDigest != manifest1.OutputDigest {
		t.Fatalf("GetReportingGenerationManifest = %+v, %v", loaded, err)
	}

	// The manifest digest matches the bytes served by the report download route.
	rec := phase8Request(t, s.Handler(), http.MethodGet, fmt.Sprintf("/api/reports/%d/download", reportID), nil, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("download status=%d body=%s", rec.Code, rec.Body.String())
	}
	downloadSum := sha256.Sum256(rec.Body.Bytes())
	if hex.EncodeToString(downloadSum[:]) != manifest1.OutputDigest {
		t.Fatalf("downloaded bytes digest %x != manifest digest %s", downloadSum, manifest1.OutputDigest)
	}

	// Two identical generations are retained as two separate manifest rows.
	manifest2 := s.finishReportingGeneration(ctx, reportingGenerationSuccess{
		Task: task, TaskID: taskID, Format: "docx", Mode: "observe", UsageOutcome: "observed",
		Input: input, OutputPath: outPath, ReportID: &reportID,
		SnapshotIntegrity: db.ReportingSnapshotIntegrityOK, StartedAt: time.Now(),
	})
	if manifest2 == nil || manifest2.ID == manifest1.ID || manifest2.BundleDigest != manifest1.BundleDigest ||
		manifest2.OutputDigest != manifest1.OutputDigest {
		t.Fatalf("identical manifests = %+v / %+v", manifest1, manifest2)
	}
	manifests, err := d.ListReportingGenerationManifests(ctx, company, 10)
	if err != nil || len(manifests) != 2 {
		t.Fatalf("manifests = %d, %v; want 2", len(manifests), err)
	}

	// A failed first attempt followed by a successful retry keeps both rows.
	retryTaskID := fmt.Sprintf("phase10-retry-%d", time.Now().UnixNano())
	retryTask := &Task{ID: retryTaskID, CompanyIDs: []int64{company}}
	s.recordReportingGenerationFailure(ctx, retryTask, retryTaskID, "docx", "en-US", "observe",
		"rendering", "render_failed", true, time.Now())
	retryManifest := s.finishReportingGeneration(ctx, reportingGenerationSuccess{
		Task: retryTask, TaskID: retryTaskID, Format: "docx", Mode: "observe", UsageOutcome: "observed",
		Input: input, OutputPath: outPath, SnapshotIntegrity: db.ReportingSnapshotIntegrityOK, StartedAt: time.Now(),
	})
	if retryManifest == nil {
		t.Fatal("retry manifest missing")
	}
	rows, err := d.Query(`SELECT status, attempt_no, first_run, retry, rendering_error
		FROM reporting_generation_metrics WHERE company_id=$1 AND task_id=$2 ORDER BY attempt_no`, company, retryTaskID)
	if err != nil {
		t.Fatalf("query retry metrics: %v", err)
	}
	type metricRow struct {
		status          string
		attempt         int
		firstRun, retry bool
		renderingError  bool
	}
	var gotRows []metricRow
	for rows.Next() {
		var r metricRow
		if err := rows.Scan(&r.status, &r.attempt, &r.firstRun, &r.retry, &r.renderingError); err != nil {
			t.Fatal(err)
		}
		gotRows = append(gotRows, r)
	}
	rows.Close()
	if len(gotRows) != 2 || gotRows[0].status != db.ReportingGenerationStatusFailed || gotRows[0].attempt != 1 ||
		!gotRows[0].firstRun || !gotRows[0].renderingError ||
		gotRows[1].status != db.ReportingGenerationStatusDelivered || gotRows[1].attempt != 2 ||
		!gotRows[1].retry {
		t.Fatalf("retry metric rows = %+v", gotRows)
	}

	// Failed accounting increments the independent counter without failing the job.
	beforeErrors := s.reportingAccountingErrors.Load()
	badTask := &Task{ID: fmt.Sprintf("phase10-badpath-%d", time.Now().UnixNano()), CompanyIDs: []int64{company}}
	if m := s.finishReportingGeneration(ctx, reportingGenerationSuccess{
		Task: badTask, TaskID: badTask.ID, Format: "docx", Mode: "observe", UsageOutcome: "observed",
		Input: input, OutputPath: filepath.Join(t.TempDir(), "missing-artifact.docx"),
		SnapshotIntegrity: db.ReportingSnapshotIntegrityOK, StartedAt: time.Now(),
	}); m != nil {
		t.Fatalf("unexpected manifest for missing artifact: %+v", m)
	}
	if s.reportingAccountingErrors.Load() <= beforeErrors {
		t.Fatal("failed accounting did not increment the independent error counter")
	}
	var persistenceFailure bool
	var errorCode string
	if err := d.QueryRow(`SELECT persistence_failure, error_code FROM reporting_generation_metrics
		WHERE company_id=$1 AND task_id=$2`, company, badTask.ID).Scan(&persistenceFailure, &errorCode); err != nil {
		t.Fatalf("read bad-path metric: %v", err)
	}
	if !persistenceFailure || errorCode != "artifact_digest_failed" {
		t.Fatalf("bad-path metric = persistence_failure %v error_code %q", persistenceFailure, errorCode)
	}
}

func TestPhase10ReviewDetailShowsGitPairedAndLineage(t *testing.T) {
	s, d, dir := newPhase9Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	ownerToken, _ := phase9Owner(t, s, d, company)
	prefix := fmt.Sprintf("phase10-detail-%d", time.Now().UnixNano())
	a := phase9CreateAndApprove(t, s, d, company, ownerToken, prefix+"-eval-a",
		phase9Draft(t, d, company, "skeleton/en-US/methodology.json", phase9BaseMeth, phase9RevAMeth, nil), 0, "")

	rec := phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/proposals/%d?company_id=%d", a.ID, company), nil, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detail struct {
		VerificationState string                              `json:"verification_state"`
		AssetBundle       map[string]any                      `json:"asset_bundle"`
		PairedResults     []reportingEvaluationComparisonView `json:"paired_results"`
		FeedbackLineage   []map[string]any                    `json:"feedback_lineage"`
		GateReasons       []map[string]any                    `json:"gate_reasons"`
		EvaluationRun     map[string]any                      `json:"evaluation_run"`
		Current           *reportingCurrentView               `json:"current"`
		RollbackTarget    map[string]any                      `json:"rollback_target"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v (%s)", err, rec.Body.String())
	}
	if detail.VerificationState != "verified" {
		t.Fatalf("verification_state = %q body=%s", detail.VerificationState, rec.Body.String())
	}
	if detail.AssetBundle == nil || detail.AssetBundle["git_revision"] != "test-git-revision" ||
		len(fmt.Sprint(detail.AssetBundle["git_review_digest"])) != 64 ||
		len(fmt.Sprint(detail.AssetBundle["manifest_digest"])) != 64 ||
		len(fmt.Sprint(detail.AssetBundle["evaluation_input_id"])) != 64 ||
		len(fmt.Sprint(detail.AssetBundle["assets"])) == 0 || fmt.Sprint(detail.AssetBundle["assets"]) == "[]" {
		t.Fatalf("asset bundle = %+v", detail.AssetBundle)
	}
	if len(detail.PairedResults) == 0 {
		t.Fatal("paired_results missing from review detail")
	}
	for _, row := range detail.PairedResults {
		if len(row.EvaluationInputID) != 64 || len(row.BaselineOutputDigest) != 64 ||
			len(row.CandidateOutputDigest) != 64 || row.CandidatePassed < row.BaselinePassed {
			t.Fatalf("paired result = %+v", row)
		}
	}
	if len(detail.FeedbackLineage) == 0 || detail.FeedbackLineage[0]["id"] == nil {
		t.Fatalf("feedback_lineage = %+v", detail.FeedbackLineage)
	}
	if detail.GateReasons == nil {
		t.Fatal("gate_reasons must be an array, not null")
	}
	if detail.EvaluationRun == nil || detail.EvaluationRun["improvement_target"] == nil ||
		len(fmt.Sprint(detail.EvaluationRun["evaluation_input_id"])) != 64 {
		t.Fatalf("evaluation_run = %+v", detail.EvaluationRun)
	}
	if detail.Current == nil || detail.Current.ProposalID != a.ID {
		t.Fatalf("current pointer = %+v", detail.Current)
	}
	if len(fmt.Sprint(detail.RollbackTarget["content_digest"])) != 64 {
		t.Fatalf("rollback_target = %+v", detail.RollbackTarget)
	}

	// Draft context provides server-derived asset digests and rollback target.
	rec = phase8Request(t, s.Handler(), http.MethodGet,
		fmt.Sprintf("/api/reporting/draft-context?company_id=%d&locale=en-US", company), nil, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("draft-context status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dc struct {
		Locale         string `json:"locale"`
		ParentRevision *struct {
			RevisionID     int64  `json:"revision_id"`
			ContentDigest  string `json:"content_digest"`
			ProposalDigest string `json:"proposal_digest"`
		} `json:"parent_revision"`
		RollbackTarget struct {
			RevisionID    int64  `json:"revision_id"`
			ContentDigest string `json:"content_digest"`
		} `json:"rollback_target"`
		Assets []struct {
			Path    string `json:"path"`
			Digest  string `json:"digest"`
			Size    int    `json:"size"`
			Content string `json:"content"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dc); err != nil {
		t.Fatalf("decode draft-context: %v (%s)", err, rec.Body.String())
	}
	if dc.Locale != "en-US" || dc.ParentRevision == nil || dc.ParentRevision.RevisionID != a.ID ||
		dc.RollbackTarget.RevisionID != a.ID || dc.RollbackTarget.ContentDigest != a.ContentDigest {
		t.Fatalf("draft-context revision binding = %+v / %+v", dc.ParentRevision, dc.RollbackTarget)
	}
	// Local skill files are still the baseline; draft context must expose the
	// retained revision A bytes that the next approval will use as parent.
	localBytes, err := os.ReadFile(filepath.Join(dir, "report-generation", "skeleton", "en-US", "methodology.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(localBytes) != phase9BaseMeth {
		t.Fatalf("local skill file changed unexpectedly: %q", string(localBytes))
	}
	retainedBytes := []byte(phase9RevAMeth)
	retainedDigest := sha256.Sum256(retainedBytes)
	found := false
	for _, asset := range dc.Assets {
		if asset.Path == "skeleton/en-US/methodology.json" {
			found = true
			if asset.Digest != hex.EncodeToString(retainedDigest[:]) || asset.Content != string(retainedBytes) {
				t.Fatalf("draft-context asset digest/content mismatch: %+v", asset)
			}
		}
	}
	if !found {
		t.Fatalf("draft-context assets missing methodology: %+v", dc.Assets)
	}
}
