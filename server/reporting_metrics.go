package server

// Reporting generation metrics, manifests and owner monitoring (Phase 10B).
//
// The monitoring payload is read-only and company-scoped. It aggregates the
// existing usage/evaluation/backlog/decision views with generation manifests
// and metric events. Aggregate sections never include raw content or task/
// report identifiers.
//
// Generation accounting is best effort and runs only after an artifact exists
// (for delivered generations) or after a build/gate fails (for failed
// attempts). A failed accounting write increments the server's independent
// reportingAccountingErrors counter and emits a bounded log line; it never
// turns a delivered artifact into a failed job. Mode "off" records nothing,
// preserving the default-off contract.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

func (s *Server) reportingMetrics(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireReportingOwner(w, r, companyID); !ok {
		return
	}
	since, ok := reportingUsageSince(w, r)
	if !ok {
		return
	}
	payload, err := s.reportingMonitoringPayload(r.Context(), companyID, since)
	if err != nil {
		writeErr(w, 500, "cannot load reporting metrics")
		return
	}
	writeJSON(w, 200, payload)
}

func reportingMonitoringRate(numerator, denominator int64) *float64 {
	if denominator <= 0 {
		return nil
	}
	v := float64(numerator) / float64(denominator)
	return &v
}

type reportingRevisionHistoryEntry struct {
	ID                    int64     `json:"id"`
	Action                string    `json:"action"`
	ProposalID            int64     `json:"proposal_id,omitempty"`
	DecidedBy             string    `json:"decided_by"`
	Reason                string    `json:"reason,omitempty"`
	PreviousCurrentID     int64     `json:"previous_current_id"`
	ResultingCurrentID    int64     `json:"resulting_current_id"`
	ProposalDigest        string    `json:"proposal_digest,omitempty"`
	ExpectedCurrentID     int64     `json:"expected_current_id,omitempty"`
	ExpectedCurrentDigest string    `json:"expected_current_digest,omitempty"`
	BaselineBundleID      int64     `json:"baseline_bundle_id,omitempty"`
	BaselineBundleDigest  string    `json:"baseline_bundle_digest,omitempty"`
	CreatedAt             time.Time `json:"created_at"`
}

func (s *Server) reportingMonitoringPayload(ctx context.Context, companyID int64, since time.Time) (map[string]any, error) {
	usage, err := s.m.pg.ReportingUsageStats(ctx, companyID, since)
	if err != nil {
		return nil, err
	}
	evaluations, err := s.m.pg.ReportingEvaluationStats(ctx, companyID, since)
	if err != nil {
		return nil, err
	}
	backlog, err := s.m.pg.ReportingBacklog(ctx, companyID)
	if err != nil {
		return nil, err
	}
	decisions, err := s.m.pg.ReportingDecisionStats(ctx, companyID, since)
	if err != nil {
		return nil, err
	}
	recent, err := s.m.pg.ListRecentReportingDecisions(ctx, companyID, 10)
	if err != nil {
		return nil, err
	}
	recentViews := make([]*reportingDecisionView, 0, len(recent))
	for i := range recent {
		recentViews = append(recentViews, decisionView(&recent[i]))
	}
	generations, err := s.m.pg.ReportingGenerationStats(ctx, companyID, since)
	if err != nil {
		return nil, err
	}
	generationTrends, err := s.m.pg.ReportingGenerationTrends(ctx, companyID, since)
	if err != nil {
		return nil, err
	}
	if generationTrends == nil {
		generationTrends = []db.ReportingGenerationTrend{}
	}
	quality, err := s.m.pg.ReportingQualityStats(ctx, companyID, since)
	if err != nil {
		return nil, err
	}
	baselineRestores, err := s.m.pg.ListRecentReportingBaselineRestores(ctx, companyID, 10)
	if err != nil {
		return nil, err
	}
	restoreState, err := s.m.pg.GetReportingRestoreState(ctx, companyID)
	if err != nil {
		return nil, err
	}
	var restoreView any
	if restoreState != nil {
		restoreView = map[string]any{
			"company_id":         restoreState.CompanyID,
			"bundle_id":          restoreState.BundleID,
			"target_proposal_id": restoreState.TargetProposalID,
			"updated_by":         restoreState.UpdatedBy,
			"updated_at":         restoreState.UpdatedAt,
		}
	}

	history := make([]reportingRevisionHistoryEntry, 0, len(recent)+len(baselineRestores))
	for i := range recent {
		d := &recent[i]
		history = append(history, reportingRevisionHistoryEntry{
			ID: d.ID, Action: d.Action, ProposalID: d.ProposalID, DecidedBy: d.DecidedBy,
			Reason: d.Reason, PreviousCurrentID: d.PreviousCurrentID,
			ResultingCurrentID: d.ResultingCurrentID, ProposalDigest: d.ProposalDigest,
			ExpectedCurrentID: d.ExpectedCurrentID, ExpectedCurrentDigest: d.ExpectedCurrentDigest,
			CreatedAt: d.CreatedAt,
		})
	}
	for _, b := range baselineRestores {
		history = append(history, reportingRevisionHistoryEntry{
			ID: b.ID, Action: "rollback_baseline", ProposalID: b.PreviousProposalID,
			DecidedBy: b.DecidedBy, Reason: b.Reason,
			PreviousCurrentID: b.PreviousProposalID, ResultingCurrentID: 0,
			ProposalDigest:    b.PreviousProposalDigest,
			ExpectedCurrentID: b.ExpectedCurrentID, ExpectedCurrentDigest: b.ExpectedCurrentDigest,
			BaselineBundleID: b.BaselineBundleID, BaselineBundleDigest: b.BaselineBundleDigest,
			CreatedAt: b.CreatedAt,
		})
	}
	sort.SliceStable(history, func(i, j int) bool {
		if history[i].CreatedAt.Equal(history[j].CreatedAt) {
			return history[i].ID > history[j].ID
		}
		return history[i].CreatedAt.After(history[j].CreatedAt)
	})
	if len(history) > 20 {
		history = history[:20]
	}

	reliability := map[string]any{
		"delivered_rate":           reportingMonitoringRate(generations.Delivered, generations.TotalAttempts),
		"render_failure_rate":      reportingMonitoringRate(generations.RenderingErrors, generations.TotalAttempts),
		"persistence_failure_rate": reportingMonitoringRate(generations.PersistenceFailures, generations.TotalAttempts),
		"first_run_failure_rate":   reportingMonitoringRate(generations.FirstRunFailures, generations.FirstRunAttempts),
		"fallback_rate":            usage.FallbackRate,
		"evaluation_blocked_rate":  reportingMonitoringRate(evaluations.Blocked+evaluations.Failed+evaluations.Unavailable, evaluations.Total),
		"accounting_errors":        s.reportingAccountingErrors.Load(),
	}
	criteriaCases := int64(0)
	for _, c := range quality.Criteria {
		criteriaCases += c.CasesTotal
	}
	denominators := map[string]any{
		"generation_attempts":       generations.TotalAttempts,
		"generation_first_runs":     generations.FirstRunAttempts,
		"generation_retries":        generations.Retries,
		"manifests":                 generations.ManifestCount,
		"approved_usage_attempts":   usage.ApprovedAttempts,
		"evaluations":               evaluations.Total,
		"latency_samples":           generations.LatencyAvailable,
		"input_token_samples":       generations.InputTokenSamples,
		"output_token_samples":      generations.OutputTokenSamples,
		"cost_samples":              generations.CostSamples,
		"evaluated_criterion_cases": criteriaCases,
	}

	return map[string]any{
		"company_id": companyID,
		"learning": map[string]any{
			"mode":         reportLearningMode(),
			"default_mode": "off",
			"setting":      "BLACKDRAGON_REPORT_LEARNING",
			"note":         "usage and generation metrics are written only while learning is enabled; off records nothing",
		},
		"window": map[string]any{
			"since": since,
			"until": time.Now().UTC(),
		},
		"usage":             usage,
		"evaluations":       evaluations,
		"backlog":           backlog,
		"decisions":         decisions,
		"recent_decisions":  recentViews,
		"generations":       generations,
		"generation_trends": generationTrends,
		"quality":           quality,
		"reliability":       reliability,
		"denominators":      denominators,
		"revision_history":  history,
		"restore_state":     restoreView,
		"monitoring": map[string]any{
			"accounting_errors":      s.reportingAccountingErrors.Load(),
			"requests_are_read_only": true,
		},
	}, nil
}

// ---------------------------------------------------------------------------
// Generation accounting helpers
// ---------------------------------------------------------------------------

// noteReportingAccountingError increments the independent accounting-failure
// counter and emits a sanitized log line without task/report/content details.
func (s *Server) noteReportingAccountingError(stage string) {
	if s == nil {
		return
	}
	s.reportingAccountingErrors.Add(1)
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, strings.ToLower(strings.TrimSpace(stage)))
	if len(clean) > 48 {
		clean = clean[:48]
	}
	if clean == "" {
		clean = "unknown"
	}
	log.Printf("[report] reporting accounting failure: %s", clean)
}

func reportingMetricFormat(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "md", "markdown":
		return "md"
	case "sarif":
		return "sarif"
	default:
		return "docx"
	}
}

func reportingMetricLocale(in *report.GenInput) string {
	if in == nil {
		return ""
	}
	if in.Bundle != nil && strings.TrimSpace(in.Bundle.Locale) != "" {
		return in.Bundle.Locale
	}
	return strings.TrimSpace(in.Locale)
}

func reportingUnavailableMeasurements(inputTokens, outputTokens, cost *int64) []string {
	out := make([]string, 0, 4)
	if inputTokens == nil {
		out = append(out, "input_tokens")
	}
	if outputTokens == nil {
		out = append(out, "output_tokens")
	}
	if inputTokens == nil && outputTokens == nil {
		out = append(out, "tokens")
	}
	if cost == nil {
		out = append(out, "cost")
	}
	return out
}

// reportingArtifactDigest computes SHA-256 over the final artifact bytes and
// returns the digest and byte length.
func reportingArtifactDigest(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

type reportingGenerationSuccess struct {
	Task              *Task
	TaskID            string
	Format            string
	Mode              string
	UsageOutcome      string
	Input             *report.GenInput
	OutputPath        string
	ReportID          *int64
	PersistenceFailed bool
	SnapshotIntegrity string
	StartedAt         time.Time
}

// finishReportingGeneration records the manifest (after hashing the final
// artifact bytes) and one delivered metric event. It is called only after the
// artifact exists; failures are counted/logged, never returned.
func (s *Server) finishReportingGeneration(ctx context.Context, rec reportingGenerationSuccess) *db.ReportingGenerationManifest {
	if s == nil || s.m == nil || s.m.pg == nil || rec.Task == nil || strings.TrimSpace(rec.TaskID) == "" {
		return nil
	}
	mode := reportLearningModeFor(rec.Mode)
	if mode == "off" {
		return nil
	}
	companyID, _ := taskReportingCompany(rec.Task)
	if companyID <= 0 {
		return nil
	}
	format := reportingMetricFormat(rec.Format)
	locale := reportingMetricLocale(rec.Input)
	started := rec.StartedAt
	if started.IsZero() {
		started = time.Now()
	}
	latency := time.Since(started).Milliseconds()
	if latency < 0 {
		latency = 0
	}
	snapshot := strings.ToLower(strings.TrimSpace(rec.SnapshotIntegrity))
	switch snapshot {
	case db.ReportingSnapshotIntegrityOK, db.ReportingSnapshotIntegrityMissing,
		db.ReportingSnapshotIntegrityMismatch:
	default:
		snapshot = db.ReportingSnapshotIntegrityUnavailable
	}

	var bundleBytes []byte
	var bundleDigest string
	if rec.Input != nil && rec.Input.Bundle != nil {
		raw, err := rec.Input.Bundle.CanonicalJSON()
		if err != nil {
			s.noteReportingAccountingError("bundle_encode")
		} else {
			bundleBytes = raw
			bundleDigest = rec.Input.Bundle.Digest()
		}
	}
	outputDigest, outputSize, digestErr := reportingArtifactDigest(rec.OutputPath)
	manifestFailed := false
	errorCode := ""
	var manifest *db.ReportingGenerationManifest
	if digestErr != nil {
		manifestFailed = true
		errorCode = "artifact_digest_failed"
		s.noteReportingAccountingError("artifact_digest")
	} else if len(bundleBytes) > 0 && bundleDigest != "" {
		in := db.ReportingGenerationManifestInput{
			CompanyID: companyID, TaskID: rec.TaskID, ReportID: cloneReportingInt64Ptr(rec.ReportID),
			Format: format, Locale: locale, Mode: mode, Outcome: strings.TrimSpace(rec.UsageOutcome),
			Bundle: bundleBytes, BundleDigest: bundleDigest,
			OutputDigest: outputDigest, OutputSize: outputSize, AppRevision: BuildVersion,
		}
		m, err := s.m.pg.RecordReportingGenerationManifest(ctx, in)
		if err != nil {
			manifestFailed = true
			errorCode = "manifest_persistence_failed"
			s.noteReportingAccountingError("manifest")
		} else {
			manifest = m
		}
	}
	if rec.PersistenceFailed && errorCode == "" {
		errorCode = "report_persistence_failed"
	}
	if snapshot == db.ReportingSnapshotIntegrityMismatch && errorCode == "" {
		errorCode = "snapshot_integrity_mismatch"
	}
	if snapshot == db.ReportingSnapshotIntegrityMissing && errorCode == "" {
		errorCode = "snapshot_missing"
	}
	persistenceFailed := rec.PersistenceFailed || manifestFailed ||
		snapshot == db.ReportingSnapshotIntegrityMissing || snapshot == db.ReportingSnapshotIntegrityMismatch
	var manifestID *int64
	if manifest != nil {
		id := manifest.ID
		manifestID = &id
	}
	fallbackCount := 0
	if strings.EqualFold(strings.TrimSpace(rec.UsageOutcome), reportingOutcomeFallback) {
		fallbackCount = 1
	}
	metric := db.ReportingGenerationMetricInput{
		CompanyID: companyID, ManifestID: manifestID, TaskID: rec.TaskID,
		ReportID: cloneReportingInt64Ptr(rec.ReportID), Format: format, Locale: locale,
		Mode: mode, Status: db.ReportingGenerationStatusDelivered,
		ErrorCode: errorCode, LatencyMS: &latency, FallbackCount: fallbackCount,
		PersistenceFailure: persistenceFailed, SnapshotIntegrity: snapshot,
		UnavailableControls: reportingUnavailableMeasurements(nil, nil, nil),
	}
	if _, err := s.m.pg.RecordReportingGenerationMetric(ctx, metric); err != nil {
		s.noteReportingAccountingError("metric")
	}
	return manifest
}

// recordReportingGenerationFailure appends one failed attempt metric event.
// The attempt is retained even when a later retry succeeds.
func (s *Server) recordReportingGenerationFailure(ctx context.Context, task *Task, taskID, format, locale, mode, stage, code string, renderingError bool, started time.Time) {
	if s == nil || s.m == nil || s.m.pg == nil || task == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	resolvedMode := reportLearningModeFor(mode)
	if resolvedMode == "off" {
		return
	}
	companyID, _ := taskReportingCompany(task)
	if companyID <= 0 {
		return
	}
	if started.IsZero() {
		started = time.Now()
	}
	latency := time.Since(started).Milliseconds()
	if latency < 0 {
		latency = 0
	}
	metric := db.ReportingGenerationMetricInput{
		CompanyID: companyID, TaskID: taskID,
		Format: reportingMetricFormat(format), Locale: sanitizeReportingMetricField(locale, 64),
		Mode: resolvedMode, Status: db.ReportingGenerationStatusFailed,
		FailureStage: stage, ErrorCode: code, RenderingError: renderingError,
		LatencyMS: &latency, SnapshotIntegrity: db.ReportingSnapshotIntegrityUnavailable,
		UnavailableControls: reportingUnavailableMeasurements(nil, nil, nil),
	}
	if _, err := s.m.pg.RecordReportingGenerationMetric(ctx, metric); err != nil {
		s.noteReportingAccountingError("metric")
	}
}

func sanitizeReportingMetricField(v string, max int) string {
	v = strings.TrimSpace(v)
	if len(v) > max {
		v = v[:max]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, v)
}

func cloneReportingInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
