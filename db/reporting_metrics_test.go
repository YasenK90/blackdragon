package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"testing"
	"time"
)

func metricsTestPointers() (*int64, *int64, *int64, *int64) {
	mk := func(v int64) *int64 { return &v }
	return mk(120), mk(100), mk(50), mk(1234)
}

func metricsTestManifestInput(company int64, taskID, outcome string) ReportingGenerationManifestInput {
	bundle := []byte(`{"schema_version":1,"locale":"en-US"}`)
	return ReportingGenerationManifestInput{
		CompanyID:    company,
		TaskID:       taskID,
		Format:       "docx",
		Locale:       "en-US",
		Mode:         ReportingUsageModeApproved,
		Outcome:      outcome,
		Bundle:       bundle,
		BundleDigest: sha256HexReporting(bundle),
		OutputDigest: sha256HexReporting([]byte("artifact-bytes")),
		OutputSize:   14,
		AppRevision:  "rev-1",
	}
}

func TestReportingGenerationMetricsManifestAndRetryHistory(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	other := newEvaluationCompany(t, d)
	ctx := context.Background()

	reportID, err := d.AddReport("task-metrics", "synthetic", "synthetic.docx", "/tmp/synthetic.docx", 14, "Acme")
	if err != nil {
		t.Fatalf("AddReport: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM reports WHERE id=$1`, reportID) })

	first := metricsTestManifestInput(company, "task-metrics", "applied")
	first.ReportID = &reportID
	m1, err := d.RecordReportingGenerationManifest(ctx, first)
	if err != nil {
		t.Fatalf("RecordReportingGenerationManifest first: %v", err)
	}
	// Identical inputs still append a separate historical record per generation.
	m2, err := d.RecordReportingGenerationManifest(ctx, first)
	if err != nil {
		t.Fatalf("RecordReportingGenerationManifest second: %v", err)
	}
	if m1.ID == m2.ID {
		t.Fatalf("identical generations reused manifest id %d", m1.ID)
	}
	if m1.ManifestDigest != ReportingGenerationManifestDigest(first) {
		t.Fatalf("manifest digest = %q, want derived %q", m1.ManifestDigest, ReportingGenerationManifestDigest(first))
	}
	loaded, err := d.GetReportingGenerationManifest(ctx, company, m1.ID)
	if err != nil || loaded == nil || string(loaded.Bundle) != string(first.Bundle) || loaded.OutputDigest != first.OutputDigest {
		t.Fatalf("GetReportingGenerationManifest = %+v, %v", loaded, err)
	}
	if otherLoaded, err := d.GetReportingGenerationManifest(ctx, other, m1.ID); err != nil || otherLoaded != nil {
		t.Fatalf("cross-company manifest lookup = %+v, %v; want nil", otherLoaded, err)
	}
	list, err := d.ListReportingGenerationManifests(ctx, company, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListReportingGenerationManifests = %d, %v; want 2", len(list), err)
	}

	// Manifest and metric rows are immutable history.
	if _, err := d.Exec(`UPDATE reporting_generation_manifests SET output_digest=$2 WHERE id=$1`,
		m1.ID, sha256HexReporting([]byte("other"))); err == nil {
		t.Fatal("manifest UPDATE succeeded")
	}

	latency, inTok, outTok, cost := metricsTestPointers()
	fail := ReportingGenerationMetricInput{
		CompanyID: company, TaskID: "task-metrics", Format: "docx", Locale: "en-US",
		Mode: ReportingUsageModeApproved, Status: ReportingGenerationStatusFailed,
		FailureStage: "rendering", ErrorCode: "render_failed", RenderingError: true,
		LatencyMS: latency, SnapshotIntegrity: ReportingSnapshotIntegrityUnavailable,
		UnavailableControls: []string{"tokens", "cost"},
	}
	failedMetric, err := d.RecordReportingGenerationMetric(ctx, fail)
	if err != nil {
		t.Fatalf("RecordReportingGenerationMetric failure: %v", err)
	}
	if failedMetric.AttemptNo != 1 || !failedMetric.FirstRun || failedMetric.Retry {
		t.Fatalf("first failure attempt = %+v", failedMetric)
	}
	delivered := ReportingGenerationMetricInput{
		CompanyID: company, ManifestID: &m2.ID, TaskID: "task-metrics", ReportID: &reportID,
		Format: "docx", Locale: "en-US", Mode: ReportingUsageModeApproved,
		Status: ReportingGenerationStatusDelivered, LatencyMS: ptrInt64(200),
		InputTokens: inTok, OutputTokens: outTok, CostMicros: cost,
		FallbackCount: 1, SnapshotIntegrity: ReportingSnapshotIntegrityOK,
		UnavailableControls: []string{},
	}
	deliveredMetric, err := d.RecordReportingGenerationMetric(ctx, delivered)
	if err != nil {
		t.Fatalf("RecordReportingGenerationMetric delivery: %v", err)
	}
	if deliveredMetric.AttemptNo != 2 || deliveredMetric.FirstRun || !deliveredMetric.Retry {
		t.Fatalf("retry attempt = %+v", deliveredMetric)
	}
	if _, err := d.Exec(`UPDATE reporting_generation_metrics SET status='failed' WHERE id=$1`, deliveredMetric.ID); err == nil {
		t.Fatal("metric UPDATE succeeded")
	}

	// Another company's rows must not contribute to this company's aggregates.
	otherIn, otherOut, otherCost := ptrInt64(999), ptrInt64(999), ptrInt64(999)
	if _, err := d.RecordReportingGenerationMetric(ctx, ReportingGenerationMetricInput{
		CompanyID: other, TaskID: "task-other", Format: "md", Locale: "en-US",
		Mode: ReportingUsageModeObserve, Status: ReportingGenerationStatusDelivered,
		InputTokens: otherIn, OutputTokens: otherOut, CostMicros: otherCost,
		LatencyMS: ptrInt64(999), SnapshotIntegrity: ReportingSnapshotIntegrityOK,
	}); err != nil {
		t.Fatalf("other company metric: %v", err)
	}

	stats, err := d.ReportingGenerationStats(ctx, company, time.Time{})
	if err != nil {
		t.Fatalf("ReportingGenerationStats: %v", err)
	}
	if stats.TotalAttempts != 2 || stats.Delivered != 1 || stats.Failed != 1 {
		t.Fatalf("attempt totals = %+v", stats)
	}
	if stats.FirstRunAttempts != 1 || stats.FirstRunFailures != 1 || stats.Retries != 1 {
		t.Fatalf("first-run/retry counts = %+v", stats)
	}
	if stats.RenderingErrors != 1 || stats.FallbackCount != 1 || stats.PersistenceFailures != 0 {
		t.Fatalf("error/fallback counts = %+v", stats)
	}
	if stats.SnapshotOK != 1 || stats.SnapshotUnavailable != 1 || stats.SnapshotMismatch != 0 {
		t.Fatalf("snapshot integrity counts = %+v", stats)
	}
	if stats.LatencyAvailable != 2 || stats.LatencyUnavailable != 0 || stats.LatencyAvgMS == nil ||
		*stats.LatencyAvgMS != 160 || stats.LatencyMinMS == nil || *stats.LatencyMinMS != 120 ||
		stats.LatencyMaxMS == nil || *stats.LatencyMaxMS != 200 {
		t.Fatalf("latency aggregates = %+v", stats)
	}
	if stats.InputTokensTotal == nil || *stats.InputTokensTotal != 100 ||
		stats.OutputTokensTotal == nil || *stats.OutputTokensTotal != 50 ||
		stats.CostMicrosTotal == nil || *stats.CostMicrosTotal != 1234 {
		t.Fatalf("token/cost aggregates = %+v", stats)
	}
	if stats.InputTokenSamples != 1 || stats.OutputTokenSamples != 1 || stats.CostSamples != 1 ||
		stats.TokensUnavailable != 1 || stats.CostUnavailable != 1 {
		t.Fatalf("measurement sample counts = %+v", stats)
	}
	if stats.ManifestCount != 2 {
		t.Fatalf("manifest_count = %d, want 2", stats.ManifestCount)
	}
	if len(stats.UnavailableControls) != 2 || stats.UnavailableControls[0] != "cost" || stats.UnavailableControls[1] != "tokens" {
		t.Fatalf("unavailable controls = %+v", stats.UnavailableControls)
	}

	// Empty denominators stay NULL pointers, distinct from zero.
	if _, err := d.RecordReportingGenerationMetric(ctx, ReportingGenerationMetricInput{
		CompanyID: other, TaskID: "task-metadata-only", Format: "md", Locale: "en-US",
		Mode: ReportingUsageModeObserve, Status: ReportingGenerationStatusFailed,
	}); err != nil {
		t.Fatalf("other company metadata metric: %v", err)
	}
	emptyCompany := newEvaluationCompany(t, d)
	empty, err := d.ReportingGenerationStats(ctx, emptyCompany, time.Time{})
	if err != nil {
		t.Fatalf("empty ReportingGenerationStats: %v", err)
	}
	if empty.TotalAttempts != 0 || empty.LatencyAvgMS != nil || empty.InputTokensTotal != nil ||
		empty.OutputTokensTotal != nil || empty.CostMicrosTotal != nil || empty.ManifestCount != 0 {
		t.Fatalf("empty stats = %+v", empty)
	}
	if len(empty.UnavailableControls) != 0 {
		t.Fatalf("empty unavailable controls = %+v", empty.UnavailableControls)
	}

	trends, err := d.ReportingGenerationTrends(ctx, company, time.Time{})
	if err != nil || len(trends) != 1 {
		t.Fatalf("ReportingGenerationTrends = %+v, %v", trends, err)
	}
	if trends[0].Attempts != 2 || trends[0].Delivered != 1 || trends[0].Failed != 1 ||
		trends[0].FirstRunFailures != 1 || trends[0].RenderingErrors != 1 || trends[0].FallbackCount != 1 ||
		trends[0].LatencyAvgMS == nil || *trends[0].LatencyAvgMS != 160 ||
		trends[0].InputTokensTotal == nil || *trends[0].InputTokensTotal != 100 {
		t.Fatalf("generation trend = %+v", trends[0])
	}

	// Deleting the report row must remain possible: append-only history keeps
	// its historical report id without an ON DELETE SET NULL UPDATE trigger.
	if err := d.DeleteReport(reportID); err != nil {
		t.Fatalf("DeleteReport with generation history: %v", err)
	}
	stillThere, err := d.GetReportingGenerationManifest(ctx, company, m1.ID)
	if err != nil || stillThere == nil || stillThere.ReportID == nil || *stillThere.ReportID != reportID {
		t.Fatalf("manifest after report delete = %+v, %v", stillThere, err)
	}
}

func ptrInt64(v int64) *int64 { return &v }

func TestReportingQualityStatsAndEmptyDenominators(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	ctx := context.Background()
	digest := evaluationTestDigest("quality-content")
	baseID, err := d.SaveEvaluation(ctx, EvaluationRecord{
		CompanyID: company, ContentDigest: digest, RubricRevision: "rubric@sha256:" + evaluationTestDigest("rubric"),
		SubjectIdentity: "author:base", ReviewerIdentity: "reviewer:one",
		Calibration: EvaluationCalibrationPassed, Status: EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation baseline: %v", err)
	}
	candID, err := d.SaveEvaluation(ctx, EvaluationRecord{
		CompanyID: company, ContentDigest: digest, RubricRevision: "rubric@sha256:" + evaluationTestDigest("rubric"),
		SubjectIdentity: "author:cand", ReviewerIdentity: "reviewer:one",
		Calibration: EvaluationCalibrationPassed, Status: EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation candidate: %v", err)
	}
	if err := d.SaveCriterionResults(ctx, baseID, []CriterionResultRow{{
		CriterionID: "accuracy", CasesTotal: 2, CasesPassed: 2, CasesFailed: 0,
		FirstRunFailures: 0, CostMicros: ptrInt64(100), LatencyMS: ptrInt64(50),
	}}); err != nil {
		t.Fatalf("SaveCriterionResults baseline: %v", err)
	}
	if err := d.SaveCriterionResults(ctx, candID, []CriterionResultRow{{
		CriterionID: "accuracy", CasesTotal: 2, CasesPassed: 2, CasesFailed: 0,
		FirstRunFailures: 1, CostMicros: ptrInt64(200), LatencyMS: ptrInt64(70),
	}}); err != nil {
		t.Fatalf("SaveCriterionResults candidate: %v", err)
	}
	if err := d.SaveComparison(ctx, baseID, candID, []EvaluationComparisonRow{{
		CriterionID: "accuracy", BaselinePassed: 2, CandidatePassed: 2, CasesTotal: 2,
		RenderingErrors: 1, FallbackCount: 2, PersistenceFailures: 1,
	}}); err != nil {
		t.Fatalf("SaveComparison: %v", err)
	}

	quality, err := d.ReportingQualityStats(ctx, company, time.Time{})
	if err != nil {
		t.Fatalf("ReportingQualityStats: %v", err)
	}
	if len(quality.Criteria) != 1 {
		t.Fatalf("criteria = %+v", quality.Criteria)
	}
	c := quality.Criteria[0]
	if c.CriterionID != "accuracy" || c.Evaluations != 2 || c.CasesTotal != 4 || c.CasesPassed != 4 ||
		c.CasesFailed != 0 || c.FirstRunFailures != 1 || c.CostSamples != 2 ||
		c.CostMicros == nil || *c.CostMicros != 300 || c.LatencySamples != 2 ||
		c.LatencyAvgMS == nil || *c.LatencyAvgMS != 60 {
		t.Fatalf("criterion aggregate = %+v", c)
	}
	if len(quality.Comparisons) != 1 {
		t.Fatalf("comparisons = %+v", quality.Comparisons)
	}
	cmp := quality.Comparisons[0]
	if cmp.CriterionID != "accuracy" || cmp.Comparisons != 1 || cmp.CasesTotal != 2 ||
		cmp.BaselinePassed != 2 || cmp.CandidatePassed != 2 || cmp.RenderingErrors != 1 ||
		cmp.FallbackCount != 2 || cmp.PersistenceFailures != 1 {
		t.Fatalf("comparison aggregate = %+v", cmp)
	}
	if len(quality.Trends) != 1 {
		t.Fatalf("quality trends = %+v", quality.Trends)
	}
	tr := quality.Trends[0]
	if tr.Evaluations != 2 || tr.Scored != 2 || tr.Blocked != 0 || tr.Failed != 0 || tr.Unavailable != 0 ||
		tr.CasesTotal != 4 || tr.CasesPassed != 4 || tr.FirstRunFailures != 1 ||
		tr.CostMicros == nil || *tr.CostMicros != 300 || tr.LatencyAvgMS == nil || *tr.LatencyAvgMS != 60 {
		t.Fatalf("quality trend = %+v", tr)
	}

	// Empty company returns empty arrays, never nil/null, and no fabricated values.
	emptyCompany := newEvaluationCompany(t, d)
	empty, err := d.ReportingQualityStats(ctx, emptyCompany, time.Time{})
	if err != nil {
		t.Fatalf("empty ReportingQualityStats: %v", err)
	}
	if empty.Criteria == nil || empty.Comparisons == nil || empty.Trends == nil ||
		len(empty.Criteria) != 0 || len(empty.Comparisons) != 0 || len(empty.Trends) != 0 {
		t.Fatalf("empty quality stats = %+v", empty)
	}
}

func TestReportingGenerationMigration0049Recorded(t *testing.T) {
	d := openEvaluationDB(t)
	content, err := fs.ReadFile(migrationsFS(), "0049_reporting_generation_metrics.sql")
	if err != nil {
		t.Fatalf("read 0049: %v", err)
	}
	var name, checksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=49`).Scan(&name, &checksum); err != nil {
		t.Fatalf("schema_migrations row 49: %v", err)
	}
	sum := sha256.Sum256(content)
	if name != "0049_reporting_generation_metrics.sql" || checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("migration 49 = %q %q, want recorded checksum", name, checksum)
	}
	for _, table := range []string{"reporting_generation_manifests", "reporting_generation_metrics"} {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}
}
