package db

// Reporting generation manifests and metric events (migration 0049, Phase 10B).
//
// A manifest is one historical record per delivered reporting artifact, even
// when inputs repeat. It stores the exact canonical input bundle bytes and
// digest, the SHA-256 of the final artifact bytes, its size and the report row
// when one was persisted. A metric event records every build/generation
// attempt (delivered or failed) with nullable measurements so "unavailable" is
// distinct from zero; a successful retry is appended separately and never
// erases the first failure. Both tables are company-scoped metadata only.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	ReportingGenerationStatusDelivered = "delivered"
	ReportingGenerationStatusFailed    = "failed"

	ReportingSnapshotIntegrityOK          = "ok"
	ReportingSnapshotIntegrityMissing     = "missing"
	ReportingSnapshotIntegrityMismatch    = "mismatch"
	ReportingSnapshotIntegrityUnavailable = "unavailable"

	maxReportingGenerationTaskID   = 256
	maxReportingGenerationStage    = 64
	maxReportingGenerationError    = 128
	maxReportingGenerationField    = 128
	maxReportingGenerationControls = 64
)

var ErrReportingGenerationInvalid = errors.New("reporting generation: invalid")

// ReportingGenerationManifestInput is one immutable generation manifest to
// append. Bundle must be the exact canonical JSON bytes whose SHA-256 is
// BundleDigest. ManifestDigest is derived from the manifest identity fields by
// ReportingGenerationManifestDigest.
type ReportingGenerationManifestInput struct {
	CompanyID      int64
	TaskID         string
	ReportID       *int64
	Format         string
	Locale         string
	Mode           string
	Outcome        string
	Bundle         []byte
	BundleDigest   string
	OutputDigest   string
	OutputSize     int64
	ManifestDigest string
	AppRevision    string
}

// ReportingGenerationManifest is one stored immutable manifest.
type ReportingGenerationManifest struct {
	ID             int64     `json:"id"`
	CompanyID      int64     `json:"company_id"`
	TaskID         string    `json:"task_id,omitempty"`
	ReportID       *int64    `json:"report_id,omitempty"`
	Format         string    `json:"format"`
	Locale         string    `json:"locale"`
	Mode           string    `json:"mode"`
	Outcome        string    `json:"outcome,omitempty"`
	BundleDigest   string    `json:"bundle_digest"`
	Bundle         []byte    `json:"-"`
	OutputDigest   string    `json:"output_digest"`
	OutputSize     int64     `json:"output_size"`
	ManifestDigest string    `json:"manifest_digest"`
	AppRevision    string    `json:"app_revision,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// ReportingGenerationManifestDigest computes the canonical digest over the
// manifest identity fields. It does not include the bundle (identified by
// BundleDigest) or the created timestamp.
func ReportingGenerationManifestDigest(in ReportingGenerationManifestInput) string {
	type identity struct {
		SchemaVersion int    `json:"schema_version"`
		CompanyID     int64  `json:"company_id"`
		TaskID        string `json:"task_id"`
		ReportID      *int64 `json:"report_id"`
		Format        string `json:"format"`
		Locale        string `json:"locale"`
		Mode          string `json:"mode"`
		Outcome       string `json:"outcome"`
		BundleDigest  string `json:"bundle_digest"`
		OutputDigest  string `json:"output_digest"`
		OutputSize    int64  `json:"output_size"`
		AppRevision   string `json:"app_revision"`
	}
	raw, _ := json.Marshal(identity{
		SchemaVersion: 1,
		CompanyID:     in.CompanyID,
		TaskID:        strings.TrimSpace(in.TaskID),
		ReportID:      in.ReportID,
		Format:        normalizeReportingGenerationFormat(in.Format),
		Locale:        sanitizeReportingUsageText(in.Locale, maxReportingGenerationField),
		Mode:          strings.ToLower(strings.TrimSpace(in.Mode)),
		Outcome:       sanitizeReportingUsageText(in.Outcome, maxReportingGenerationField),
		BundleDigest:  strings.ToLower(strings.TrimSpace(in.BundleDigest)),
		OutputDigest:  strings.ToLower(strings.TrimSpace(in.OutputDigest)),
		OutputSize:    in.OutputSize,
		AppRevision:   sanitizeReportingUsageText(in.AppRevision, maxReportingGenerationTaskID),
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func normalizeReportingGenerationFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "docx":
		return "docx"
	case "md", "markdown":
		return "md"
	case "sarif":
		return "sarif"
	default:
		return ""
	}
}

func validReportingGenerationManifestFormat(format string) bool {
	switch format {
	case "docx", "md", "sarif":
		return true
	default:
		return false
	}
}

func reportingGenerationModeAllowed(mode string, allowOff bool) bool {
	switch mode {
	case ReportingUsageModeObserve, ReportingUsageModeShadow, ReportingUsageModeApproved:
		return true
	case "off":
		return allowOff
	default:
		return false
	}
}

func validReportingSnapshotIntegrity(v string) bool {
	switch v {
	case ReportingSnapshotIntegrityOK, ReportingSnapshotIntegrityMissing,
		ReportingSnapshotIntegrityMismatch, ReportingSnapshotIntegrityUnavailable:
		return true
	default:
		return false
	}
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func normalizeReportingGenerationManifest(in ReportingGenerationManifestInput) (ReportingGenerationManifestInput, error) {
	if in.CompanyID <= 0 {
		return in, fmt.Errorf("%w: company id must be positive", ErrReportingGenerationInvalid)
	}
	in.TaskID = strings.TrimSpace(in.TaskID)
	if in.TaskID == "" || len(in.TaskID) > maxReportingGenerationTaskID {
		return in, fmt.Errorf("%w: task id is required and bounded", ErrReportingGenerationInvalid)
	}
	in.ReportID = cloneInt64Ptr(in.ReportID)
	if in.ReportID != nil && *in.ReportID <= 0 {
		return in, fmt.Errorf("%w: report id must be positive", ErrReportingGenerationInvalid)
	}
	in.Format = normalizeReportingGenerationFormat(in.Format)
	if !validReportingGenerationManifestFormat(in.Format) {
		return in, fmt.Errorf("%w: unsupported format %q", ErrReportingGenerationInvalid, in.Format)
	}
	in.Locale = sanitizeReportingUsageText(in.Locale, maxReportingGenerationField)
	in.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	if !reportingGenerationModeAllowed(in.Mode, false) {
		return in, fmt.Errorf("%w: mode must be observe, shadow or approved", ErrReportingGenerationInvalid)
	}
	in.Outcome = sanitizeReportingUsageText(in.Outcome, 32)
	in.BundleDigest = strings.ToLower(strings.TrimSpace(in.BundleDigest))
	in.OutputDigest = strings.ToLower(strings.TrimSpace(in.OutputDigest))
	in.ManifestDigest = strings.ToLower(strings.TrimSpace(in.ManifestDigest))
	in.AppRevision = sanitizeReportingUsageText(in.AppRevision, maxReportingGenerationTaskID)
	if len(in.Bundle) < 2 || len(in.Bundle) > 16<<20 {
		return in, fmt.Errorf("%w: bundle must be a JSON object", ErrReportingGenerationInvalid)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(in.Bundle, &obj); err != nil || obj == nil {
		return in, fmt.Errorf("%w: bundle must be a JSON object", ErrReportingGenerationInvalid)
	}
	if !validReportingDigest(in.BundleDigest) {
		return in, fmt.Errorf("%w: bundle digest must be 64 lowercase hex", ErrReportingGenerationInvalid)
	}
	if got := sha256HexReporting(in.Bundle); got != in.BundleDigest {
		return in, fmt.Errorf("%w: bundle digest does not match the stored bytes", ErrReportingGenerationInvalid)
	}
	if !validReportingDigest(in.OutputDigest) {
		return in, fmt.Errorf("%w: output digest must be 64 lowercase hex", ErrReportingGenerationInvalid)
	}
	if in.OutputSize < 0 {
		return in, fmt.Errorf("%w: output size must not be negative", ErrReportingGenerationInvalid)
	}
	wantManifest := ReportingGenerationManifestDigest(in)
	if in.ManifestDigest == "" {
		in.ManifestDigest = wantManifest
	} else if !validReportingDigest(in.ManifestDigest) || in.ManifestDigest != wantManifest {
		return in, fmt.Errorf("%w: manifest digest does not match the manifest fields", ErrReportingGenerationInvalid)
	}
	return in, nil
}

// RecordReportingGenerationManifest appends one immutable manifest. Repeated
// generations with identical inputs are retained as separate rows.
func (d *DB) RecordReportingGenerationManifest(ctx context.Context, in ReportingGenerationManifestInput) (*ReportingGenerationManifest, error) {
	norm, err := normalizeReportingGenerationManifest(in)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, errors.New("reporting generation: no database")
	}
	out := &ReportingGenerationManifest{
		CompanyID:      norm.CompanyID,
		TaskID:         norm.TaskID,
		ReportID:       norm.ReportID,
		Format:         norm.Format,
		Locale:         norm.Locale,
		Mode:           norm.Mode,
		Outcome:        norm.Outcome,
		BundleDigest:   norm.BundleDigest,
		Bundle:         append([]byte(nil), norm.Bundle...),
		OutputDigest:   norm.OutputDigest,
		OutputSize:     norm.OutputSize,
		ManifestDigest: norm.ManifestDigest,
		AppRevision:    norm.AppRevision,
	}
	err = d.QueryRowContext(ctx, `INSERT INTO reporting_generation_manifests
		(company_id, task_id, report_id, format, locale, mode, outcome,
		 bundle_digest, bundle, output_digest, output_size, manifest_digest, app_revision)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		RETURNING id, created_at`,
		norm.CompanyID, norm.TaskID, norm.ReportID, norm.Format, norm.Locale, norm.Mode, norm.Outcome,
		norm.BundleDigest, string(norm.Bundle), norm.OutputDigest, norm.OutputSize,
		norm.ManifestDigest, norm.AppRevision).Scan(&out.ID, &out.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: record manifest: %w", err)
	}
	return out, nil
}

// GetReportingGenerationManifest returns one stored manifest, or nil.
func (d *DB) GetReportingGenerationManifest(ctx context.Context, companyID, id int64) (*ReportingGenerationManifest, error) {
	if companyID <= 0 || id <= 0 {
		return nil, fmt.Errorf("%w: company and manifest ids must be positive", ErrReportingGenerationInvalid)
	}
	var m ReportingGenerationManifest
	var reportID sql.NullInt64
	var bundle string
	err := d.QueryRowContext(ctx, `SELECT id, company_id, task_id, report_id, format, locale, mode, outcome,
			bundle_digest, bundle, output_digest, output_size, manifest_digest, app_revision, created_at
		FROM reporting_generation_manifests WHERE company_id=$1 AND id=$2`, companyID, id).
		Scan(&m.ID, &m.CompanyID, &m.TaskID, &reportID, &m.Format, &m.Locale, &m.Mode, &m.Outcome,
			&m.BundleDigest, &bundle, &m.OutputDigest, &m.OutputSize, &m.ManifestDigest, &m.AppRevision, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting generation: load manifest: %w", err)
	}
	if reportID.Valid {
		id := reportID.Int64
		m.ReportID = &id
	}
	m.Bundle = []byte(bundle)
	if sha256HexReporting(m.Bundle) != m.BundleDigest {
		return nil, fmt.Errorf("%w: stored manifest bundle digest mismatch", ErrReportingGenerationInvalid)
	}
	return &m, nil
}

// ListReportingGenerationManifests returns a company's newest manifests.
func (d *DB) ListReportingGenerationManifests(ctx context.Context, companyID int64, limit int) ([]*ReportingGenerationManifest, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingGenerationInvalid)
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > MaxReportingMaintenanceLimit {
		limit = MaxReportingMaintenanceLimit
	}
	rows, err := d.QueryContext(ctx, `SELECT id, company_id, task_id, report_id, format, locale, mode, outcome,
			bundle_digest, bundle, output_digest, output_size, manifest_digest, app_revision, created_at
		FROM reporting_generation_manifests
		WHERE company_id=$1 ORDER BY created_at DESC, id DESC LIMIT $2`, companyID, limit)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: list manifests: %w", err)
	}
	defer rows.Close()
	out := []*ReportingGenerationManifest{}
	for rows.Next() {
		var m ReportingGenerationManifest
		var reportID sql.NullInt64
		var bundle string
		if err := rows.Scan(&m.ID, &m.CompanyID, &m.TaskID, &reportID, &m.Format, &m.Locale, &m.Mode, &m.Outcome,
			&m.BundleDigest, &bundle, &m.OutputDigest, &m.OutputSize, &m.ManifestDigest, &m.AppRevision, &m.CreatedAt); err != nil {
			return nil, err
		}
		if reportID.Valid {
			id := reportID.Int64
			m.ReportID = &id
		}
		m.Bundle = []byte(bundle)
		if sha256HexReporting(m.Bundle) != m.BundleDigest {
			return nil, fmt.Errorf("%w: stored manifest bundle digest mismatch", ErrReportingGenerationInvalid)
		}
		out = append(out, &m)
	}
	return out, rows.Err()
}

// ReportingGenerationMetricInput is one build/generation attempt event.
// Nil measurement pointers mean the value was unavailable (not zero).
type ReportingGenerationMetricInput struct {
	CompanyID           int64
	ManifestID          *int64
	TaskID              string
	ReportID            *int64
	Format              string
	Locale              string
	Mode                string
	Status              string
	FailureStage        string
	ErrorCode           string
	AttemptNo           int // 0 = assign the next attempt number for company + task
	LatencyMS           *int64
	InputTokens         *int64
	OutputTokens        *int64
	CostMicros          *int64
	RenderingError      bool
	FallbackCount       int
	PersistenceFailure  bool
	SnapshotIntegrity   string
	UnavailableControls []string
}

// ReportingGenerationMetric is one stored metric event.
type ReportingGenerationMetric struct {
	ID                  int64     `json:"id"`
	CompanyID           int64     `json:"company_id"`
	ManifestID          *int64    `json:"manifest_id,omitempty"`
	TaskID              string    `json:"task_id,omitempty"`
	ReportID            *int64    `json:"report_id,omitempty"`
	Format              string    `json:"format"`
	Locale              string    `json:"locale"`
	Mode                string    `json:"mode"`
	Status              string    `json:"status"`
	FailureStage        string    `json:"failure_stage,omitempty"`
	ErrorCode           string    `json:"error_code,omitempty"`
	AttemptNo           int       `json:"attempt_no"`
	FirstRun            bool      `json:"first_run"`
	Retry               bool      `json:"retry"`
	RenderingError      bool      `json:"rendering_error"`
	LatencyMS           *int64    `json:"latency_ms"`
	InputTokens         *int64    `json:"input_tokens"`
	OutputTokens        *int64    `json:"output_tokens"`
	CostMicros          *int64    `json:"cost_micros"`
	FallbackCount       int       `json:"fallback_count"`
	PersistenceFailure  bool      `json:"persistence_failure"`
	SnapshotIntegrity   string    `json:"snapshot_integrity"`
	UnavailableControls []string  `json:"unavailable_controls"`
	CreatedAt           time.Time `json:"created_at"`
}

func normalizeReportingGenerationMetric(in ReportingGenerationMetricInput) (ReportingGenerationMetricInput, error) {
	if in.CompanyID <= 0 {
		return in, fmt.Errorf("%w: company id must be positive", ErrReportingGenerationInvalid)
	}
	in.TaskID = strings.TrimSpace(in.TaskID)
	if in.TaskID == "" || len(in.TaskID) > maxReportingGenerationTaskID {
		return in, fmt.Errorf("%w: task id is required and bounded", ErrReportingGenerationInvalid)
	}
	in.ManifestID = cloneInt64Ptr(in.ManifestID)
	in.ReportID = cloneInt64Ptr(in.ReportID)
	if in.ManifestID != nil && *in.ManifestID <= 0 {
		return in, fmt.Errorf("%w: manifest id must be positive", ErrReportingGenerationInvalid)
	}
	if in.ReportID != nil && *in.ReportID <= 0 {
		return in, fmt.Errorf("%w: report id must be positive", ErrReportingGenerationInvalid)
	}
	in.Format = normalizeReportingGenerationFormat(in.Format)
	if !validReportingGenerationManifestFormat(in.Format) {
		return in, fmt.Errorf("%w: unsupported format %q", ErrReportingGenerationInvalid, in.Format)
	}
	in.Locale = sanitizeReportingUsageText(in.Locale, maxReportingGenerationField)
	in.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	if !reportingGenerationModeAllowed(in.Mode, true) {
		return in, fmt.Errorf("%w: unknown mode %q", ErrReportingGenerationInvalid, in.Mode)
	}
	in.Status = strings.ToLower(strings.TrimSpace(in.Status))
	if in.Status != ReportingGenerationStatusDelivered && in.Status != ReportingGenerationStatusFailed {
		return in, fmt.Errorf("%w: status must be delivered or failed", ErrReportingGenerationInvalid)
	}
	in.FailureStage = sanitizeReportingUsageText(in.FailureStage, maxReportingGenerationStage)
	in.ErrorCode = sanitizeReportingUsageText(in.ErrorCode, maxReportingGenerationError)
	if in.AttemptNo < 0 {
		return in, fmt.Errorf("%w: attempt number must not be negative", ErrReportingGenerationInvalid)
	}
	if in.FallbackCount < 0 {
		return in, fmt.Errorf("%w: fallback count must not be negative", ErrReportingGenerationInvalid)
	}
	for name, p := range map[string]*int64{
		"latency_ms": in.LatencyMS, "input_tokens": in.InputTokens,
		"output_tokens": in.OutputTokens, "cost_micros": in.CostMicros,
	} {
		if p != nil && *p < 0 {
			return in, fmt.Errorf("%w: %s must not be negative", ErrReportingGenerationInvalid, name)
		}
	}
	in.LatencyMS = cloneInt64Ptr(in.LatencyMS)
	in.InputTokens = cloneInt64Ptr(in.InputTokens)
	in.OutputTokens = cloneInt64Ptr(in.OutputTokens)
	in.CostMicros = cloneInt64Ptr(in.CostMicros)
	in.SnapshotIntegrity = strings.ToLower(strings.TrimSpace(in.SnapshotIntegrity))
	if in.SnapshotIntegrity == "" {
		in.SnapshotIntegrity = ReportingSnapshotIntegrityUnavailable
	}
	if !validReportingSnapshotIntegrity(in.SnapshotIntegrity) {
		return in, fmt.Errorf("%w: unknown snapshot integrity %q", ErrReportingGenerationInvalid, in.SnapshotIntegrity)
	}
	seen := map[string]bool{}
	controls := make([]string, 0, len(in.UnavailableControls))
	for _, raw := range in.UnavailableControls {
		v := sanitizeReportingUsageText(raw, maxReportingGenerationControls)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		controls = append(controls, v)
	}
	sort.Strings(controls)
	in.UnavailableControls = controls
	return in, nil
}

// RecordReportingGenerationMetric appends one metric event. When AttemptNo is
// zero the next number for (company, task) is assigned under an advisory lock,
// so concurrent retries cannot collide or overwrite the first failure.
func (d *DB) RecordReportingGenerationMetric(ctx context.Context, in ReportingGenerationMetricInput) (*ReportingGenerationMetric, error) {
	norm, err := normalizeReportingGenerationMetric(in)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, errors.New("reporting generation: no database")
	}
	controlsJSON, err := json.Marshal(norm.UnavailableControls)
	if err != nil || norm.UnavailableControls == nil {
		controlsJSON = []byte("[]")
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	lockKey := fmt.Sprintf("reporting_generation_metrics:%d:%s", norm.CompanyID, norm.TaskID)
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, err
	}
	if norm.ManifestID != nil {
		var companyID int64
		var taskID string
		err := tx.QueryRowContext(ctx, `SELECT company_id, task_id FROM reporting_generation_manifests WHERE id=$1`, *norm.ManifestID).
			Scan(&companyID, &taskID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: manifest %d does not exist", ErrReportingGenerationInvalid, *norm.ManifestID)
		}
		if err != nil {
			return nil, err
		}
		if companyID != norm.CompanyID || taskID != norm.TaskID {
			return nil, fmt.Errorf("%w: manifest %d belongs to another company or task", ErrReportingGenerationInvalid, *norm.ManifestID)
		}
	}
	attempt := norm.AttemptNo
	if attempt == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(attempt_no),0)+1
			FROM reporting_generation_metrics WHERE company_id=$1 AND task_id=$2`,
			norm.CompanyID, norm.TaskID).Scan(&attempt); err != nil {
			return nil, err
		}
	}
	out := &ReportingGenerationMetric{
		CompanyID:           norm.CompanyID,
		ManifestID:          norm.ManifestID,
		TaskID:              norm.TaskID,
		ReportID:            norm.ReportID,
		Format:              norm.Format,
		Locale:              norm.Locale,
		Mode:                norm.Mode,
		Status:              norm.Status,
		FailureStage:        norm.FailureStage,
		ErrorCode:           norm.ErrorCode,
		AttemptNo:           attempt,
		FirstRun:            attempt == 1,
		Retry:               attempt > 1,
		RenderingError:      norm.RenderingError,
		LatencyMS:           norm.LatencyMS,
		InputTokens:         norm.InputTokens,
		OutputTokens:        norm.OutputTokens,
		CostMicros:          norm.CostMicros,
		FallbackCount:       norm.FallbackCount,
		PersistenceFailure:  norm.PersistenceFailure,
		SnapshotIntegrity:   norm.SnapshotIntegrity,
		UnavailableControls: append([]string(nil), norm.UnavailableControls...),
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO reporting_generation_metrics
		(company_id, manifest_id, task_id, report_id, format, locale, mode, status,
		 failure_stage, error_code, attempt_no, first_run, retry, rendering_error,
		 latency_ms, input_tokens, output_tokens, cost_micros, fallback_count,
		 persistence_failure, snapshot_integrity, unavailable_controls)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)
		RETURNING id, created_at`,
		out.CompanyID, out.ManifestID, out.TaskID, out.ReportID, out.Format, out.Locale, out.Mode, out.Status,
		out.FailureStage, out.ErrorCode, out.AttemptNo, out.FirstRun, out.Retry, out.RenderingError,
		out.LatencyMS, out.InputTokens, out.OutputTokens, out.CostMicros, out.FallbackCount,
		out.PersistenceFailure, out.SnapshotIntegrity, string(controlsJSON)).
		Scan(&out.ID, &out.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: record metric: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// ReportingGenerationStats aggregates generation attempts for one company and
// window. Nullable measurement totals stay pointers so an unavailable metric is
// not reported as zero.
type ReportingGenerationStats struct {
	CompanyID           int64    `json:"company_id"`
	TotalAttempts       int64    `json:"total_attempts"`
	Delivered           int64    `json:"delivered"`
	Failed              int64    `json:"failed"`
	FirstRunAttempts    int64    `json:"first_run_attempts"`
	FirstRunFailures    int64    `json:"first_run_failures"`
	Retries             int64    `json:"retries"`
	RenderingErrors     int64    `json:"rendering_errors"`
	FallbackCount       int64    `json:"fallback_count"`
	PersistenceFailures int64    `json:"persistence_failures"`
	SnapshotOK          int64    `json:"snapshot_ok"`
	SnapshotMissing     int64    `json:"snapshot_missing"`
	SnapshotMismatch    int64    `json:"snapshot_mismatch"`
	SnapshotUnavailable int64    `json:"snapshot_unavailable"`
	LatencyAvailable    int64    `json:"latency_available"`
	LatencyUnavailable  int64    `json:"latency_unavailable"`
	LatencyAvgMS        *float64 `json:"latency_avg_ms"`
	LatencyMinMS        *int64   `json:"latency_min_ms,omitempty"`
	LatencyMaxMS        *int64   `json:"latency_max_ms,omitempty"`
	LatencyP95MS        *float64 `json:"latency_p95_ms,omitempty"`
	InputTokensTotal    *int64   `json:"input_tokens_total"`
	OutputTokensTotal   *int64   `json:"output_tokens_total"`
	CostMicrosTotal     *int64   `json:"cost_micros_total"`
	InputTokenSamples   int64    `json:"input_token_samples"`
	OutputTokenSamples  int64    `json:"output_token_samples"`
	CostSamples         int64    `json:"cost_samples"`
	TokensUnavailable   int64    `json:"tokens_unavailable"`
	CostUnavailable     int64    `json:"cost_unavailable"`
	UnavailableControls []string `json:"unavailable_controls"`
	ManifestCount       int64    `json:"manifest_count"`
}

func reportingGenerationSinceArg(since time.Time) any {
	if since.IsZero() {
		return nil
	}
	return since
}

// ReportingGenerationStats aggregates the company's generation attempts.
func (d *DB) ReportingGenerationStats(ctx context.Context, companyID int64, since time.Time) (*ReportingGenerationStats, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingGenerationInvalid)
	}
	sinceArg := reportingGenerationSinceArg(since)
	stats := &ReportingGenerationStats{CompanyID: companyID, UnavailableControls: []string{}}
	var avg, p95 sql.NullFloat64
	var minMS, maxMS, inputTotal, outputTotal, costTotal sql.NullInt64
	err := d.QueryRowContext(ctx, `SELECT
			count(*)::bigint,
			count(*) FILTER (WHERE status = 'delivered')::bigint,
			count(*) FILTER (WHERE status = 'failed')::bigint,
			count(*) FILTER (WHERE attempt_no = 1)::bigint,
			count(*) FILTER (WHERE status = 'failed' AND attempt_no = 1)::bigint,
			count(*) FILTER (WHERE attempt_no > 1)::bigint,
			count(*) FILTER (WHERE rendering_error)::bigint,
			COALESCE(sum(fallback_count), 0)::bigint,
			count(*) FILTER (WHERE persistence_failure)::bigint,
			count(*) FILTER (WHERE snapshot_integrity = 'ok')::bigint,
			count(*) FILTER (WHERE snapshot_integrity = 'missing')::bigint,
			count(*) FILTER (WHERE snapshot_integrity = 'mismatch')::bigint,
			count(*) FILTER (WHERE snapshot_integrity = 'unavailable')::bigint,
			count(latency_ms)::bigint,
			count(*) FILTER (WHERE latency_ms IS NULL)::bigint,
			avg(latency_ms)::float8,
			min(latency_ms),
			max(latency_ms),
			percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms) FILTER (WHERE latency_ms IS NOT NULL),
			sum(input_tokens)::bigint,
			sum(output_tokens)::bigint,
			sum(cost_micros)::bigint,
			count(input_tokens)::bigint,
			count(output_tokens)::bigint,
			count(cost_micros)::bigint,
			count(*) FILTER (WHERE input_tokens IS NULL OR output_tokens IS NULL)::bigint,
			count(*) FILTER (WHERE cost_micros IS NULL)::bigint
		FROM reporting_generation_metrics
		WHERE company_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)`, companyID, sinceArg).
		Scan(&stats.TotalAttempts, &stats.Delivered, &stats.Failed,
			&stats.FirstRunAttempts, &stats.FirstRunFailures,
			&stats.Retries, &stats.RenderingErrors, &stats.FallbackCount, &stats.PersistenceFailures,
			&stats.SnapshotOK, &stats.SnapshotMissing, &stats.SnapshotMismatch, &stats.SnapshotUnavailable,
			&stats.LatencyAvailable, &stats.LatencyUnavailable, &avg, &minMS, &maxMS, &p95,
			&inputTotal, &outputTotal, &costTotal, &stats.InputTokenSamples, &stats.OutputTokenSamples,
			&stats.CostSamples, &stats.TokensUnavailable, &stats.CostUnavailable)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: stats: %w", err)
	}
	if avg.Valid {
		v := avg.Float64
		stats.LatencyAvgMS = &v
	}
	if minMS.Valid {
		v := minMS.Int64
		stats.LatencyMinMS = &v
	}
	if maxMS.Valid {
		v := maxMS.Int64
		stats.LatencyMaxMS = &v
	}
	if p95.Valid {
		v := p95.Float64
		stats.LatencyP95MS = &v
	}
	if inputTotal.Valid {
		v := inputTotal.Int64
		stats.InputTokensTotal = &v
	}
	if outputTotal.Valid {
		v := outputTotal.Int64
		stats.OutputTokensTotal = &v
	}
	if costTotal.Valid {
		v := costTotal.Int64
		stats.CostMicrosTotal = &v
	}
	if err := d.QueryRowContext(ctx, `SELECT count(*)::bigint FROM reporting_generation_manifests
		WHERE company_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)`, companyID, sinceArg).
		Scan(&stats.ManifestCount); err != nil {
		return nil, fmt.Errorf("reporting generation: manifest count: %w", err)
	}
	rows, err := d.QueryContext(ctx, `SELECT DISTINCT c
		FROM reporting_generation_metrics m, jsonb_array_elements_text(m.unavailable_controls) AS c
		WHERE m.company_id = $1 AND ($2::timestamptz IS NULL OR m.created_at >= $2)
		ORDER BY c`, companyID, sinceArg)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: unavailable controls: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		stats.UnavailableControls = append(stats.UnavailableControls, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return stats, nil
}

// ReportingGenerationTrend is one day's generation reliability counts.
type ReportingGenerationTrend struct {
	Day                 time.Time `json:"day"`
	Attempts            int64     `json:"attempts"`
	Delivered           int64     `json:"delivered"`
	Failed              int64     `json:"failed"`
	FirstRunFailures    int64     `json:"first_run_failures"`
	RenderingErrors     int64     `json:"rendering_errors"`
	FallbackCount       int64     `json:"fallback_count"`
	PersistenceFailures int64     `json:"persistence_failures"`
	LatencySamples      int64     `json:"latency_samples"`
	LatencyAvgMS        *float64  `json:"latency_avg_ms"`
	InputTokensTotal    *int64    `json:"input_tokens_total"`
	OutputTokensTotal   *int64    `json:"output_tokens_total"`
	CostMicrosTotal     *int64    `json:"cost_micros_total"`
}

// ReportingGenerationTrends returns per-day generation counts for quality and
// reliability trends.
func (d *DB) ReportingGenerationTrends(ctx context.Context, companyID int64, since time.Time) ([]ReportingGenerationTrend, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingGenerationInvalid)
	}
	rows, err := d.QueryContext(ctx, `SELECT
			date_trunc('day', created_at) AS day,
			count(*)::bigint,
			count(*) FILTER (WHERE status = 'delivered')::bigint,
			count(*) FILTER (WHERE status = 'failed')::bigint,
			count(*) FILTER (WHERE status = 'failed' AND attempt_no = 1)::bigint,
			count(*) FILTER (WHERE rendering_error)::bigint,
			COALESCE(sum(fallback_count), 0)::bigint,
			count(*) FILTER (WHERE persistence_failure)::bigint,
			count(latency_ms)::bigint,
			avg(latency_ms)::float8,
			sum(input_tokens)::bigint,
			sum(output_tokens)::bigint,
			sum(cost_micros)::bigint
		FROM reporting_generation_metrics
		WHERE company_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)
		GROUP BY date_trunc('day', created_at)
		ORDER BY 1`, companyID, reportingGenerationSinceArg(since))
	if err != nil {
		return nil, fmt.Errorf("reporting generation: trends: %w", err)
	}
	defer rows.Close()
	out := []ReportingGenerationTrend{}
	for rows.Next() {
		var t ReportingGenerationTrend
		var avg sql.NullFloat64
		var inTok, outTok, cost sql.NullInt64
		if err := rows.Scan(&t.Day, &t.Attempts, &t.Delivered, &t.Failed, &t.FirstRunFailures,
			&t.RenderingErrors, &t.FallbackCount, &t.PersistenceFailures, &t.LatencySamples,
			&avg, &inTok, &outTok, &cost); err != nil {
			return nil, err
		}
		if avg.Valid {
			v := avg.Float64
			t.LatencyAvgMS = &v
		}
		if inTok.Valid {
			v := inTok.Int64
			t.InputTokensTotal = &v
		}
		if outTok.Valid {
			v := outTok.Int64
			t.OutputTokensTotal = &v
		}
		if cost.Valid {
			v := cost.Int64
			t.CostMicrosTotal = &v
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReportingQualityCriterion is one criterion's aggregate evaluation evidence.
type ReportingQualityCriterion struct {
	CriterionID      string   `json:"criterion_id"`
	Evaluations      int64    `json:"evaluations"`
	CasesTotal       int64    `json:"cases_total"`
	CasesPassed      int64    `json:"cases_passed"`
	CasesFailed      int64    `json:"cases_failed"`
	FirstRunFailures int64    `json:"first_run_failures"`
	CostMicros       *int64   `json:"cost_micros"`
	CostSamples      int64    `json:"cost_samples"`
	LatencySamples   int64    `json:"latency_samples"`
	LatencyAvgMS     *float64 `json:"latency_avg_ms"`
}

// ReportingQualityComparison is one criterion's paired comparison rollup.
type ReportingQualityComparison struct {
	CriterionID         string `json:"criterion_id"`
	Comparisons         int64  `json:"comparisons"`
	CasesTotal          int64  `json:"cases_total"`
	BaselinePassed      int64  `json:"baseline_passed"`
	CandidatePassed     int64  `json:"candidate_passed"`
	RenderingErrors     int64  `json:"rendering_errors"`
	FallbackCount       int64  `json:"fallback_count"`
	PersistenceFailures int64  `json:"persistence_failures"`
}

// ReportingQualityTrend is one day's evaluation quality counts.
type ReportingQualityTrend struct {
	Day              time.Time `json:"day"`
	Evaluations      int64     `json:"evaluations"`
	Scored           int64     `json:"scored"`
	Blocked          int64     `json:"blocked"`
	Failed           int64     `json:"failed"`
	Unavailable      int64     `json:"unavailable"`
	CasesTotal       int64     `json:"cases_total"`
	CasesPassed      int64     `json:"cases_passed"`
	CasesFailed      int64     `json:"cases_failed"`
	FirstRunFailures int64     `json:"first_run_failures"`
	CostMicros       *int64    `json:"cost_micros"`
	LatencySamples   int64     `json:"latency_samples"`
	LatencyAvgMS     *float64  `json:"latency_avg_ms"`
}

// ReportingQualityStats is the owner-facing quality, denominator and trend
// rollup. All sections are company-scoped and read-only.
type ReportingQualityStats struct {
	CompanyID   int64                        `json:"company_id"`
	Criteria    []ReportingQualityCriterion  `json:"criteria"`
	Comparisons []ReportingQualityComparison `json:"comparisons"`
	Trends      []ReportingQualityTrend      `json:"trends"`
}

// ReportingQualityStats aggregates evaluation criteria, paired comparisons and
// daily quality trends for one company and window.
func (d *DB) ReportingQualityStats(ctx context.Context, companyID int64, since time.Time) (*ReportingQualityStats, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingGenerationInvalid)
	}
	sinceArg := reportingGenerationSinceArg(since)
	out := &ReportingQualityStats{
		CompanyID:   companyID,
		Criteria:    []ReportingQualityCriterion{},
		Comparisons: []ReportingQualityComparison{},
		Trends:      []ReportingQualityTrend{},
	}
	rows, err := d.QueryContext(ctx, `SELECT r.criterion_id,
			count(DISTINCT r.evaluation_id)::bigint,
			COALESCE(sum(r.cases_total), 0)::bigint,
			COALESCE(sum(r.cases_passed), 0)::bigint,
			COALESCE(sum(r.cases_failed), 0)::bigint,
			COALESCE(sum(r.first_run_failures), 0)::bigint,
			sum(r.cost_micros)::bigint,
			count(r.cost_micros)::bigint,
			count(r.latency_ms)::bigint,
			avg(r.latency_ms)::float8
		FROM reporting_evaluation_results r
		JOIN reporting_evaluations e ON e.id = r.evaluation_id
		WHERE e.company_id = $1 AND ($2::timestamptz IS NULL OR e.created_at >= $2)
		GROUP BY r.criterion_id ORDER BY r.criterion_id`, companyID, sinceArg)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: quality criteria: %w", err)
	}
	for rows.Next() {
		var c ReportingQualityCriterion
		var cost sql.NullInt64
		var avg sql.NullFloat64
		if err := rows.Scan(&c.CriterionID, &c.Evaluations, &c.CasesTotal, &c.CasesPassed,
			&c.CasesFailed, &c.FirstRunFailures, &cost, &c.CostSamples,
			&c.LatencySamples, &avg); err != nil {
			rows.Close()
			return nil, err
		}
		if cost.Valid {
			v := cost.Int64
			c.CostMicros = &v
		}
		if avg.Valid {
			v := avg.Float64
			c.LatencyAvgMS = &v
		}
		out.Criteria = append(out.Criteria, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = d.QueryContext(ctx, `SELECT c.criterion_id,
			count(*)::bigint,
			COALESCE(sum(c.cases_total), 0)::bigint,
			COALESCE(sum(c.baseline_passed), 0)::bigint,
			COALESCE(sum(c.candidate_passed), 0)::bigint,
			COALESCE(sum(c.rendering_errors), 0)::bigint,
			COALESCE(sum(c.fallback_count), 0)::bigint,
			COALESCE(sum(c.persistence_failures), 0)::bigint
		FROM reporting_evaluation_comparisons c
		JOIN reporting_evaluations b ON b.id = c.baseline_evaluation_id
		JOIN reporting_evaluations cand ON cand.id = c.candidate_evaluation_id
		WHERE b.company_id = $1 AND cand.company_id = $1
			AND ($2::timestamptz IS NULL OR c.created_at >= $2)
		GROUP BY c.criterion_id ORDER BY c.criterion_id`, companyID, sinceArg)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: quality comparisons: %w", err)
	}
	for rows.Next() {
		var c ReportingQualityComparison
		if err := rows.Scan(&c.CriterionID, &c.Comparisons, &c.CasesTotal, &c.BaselinePassed,
			&c.CandidatePassed, &c.RenderingErrors, &c.FallbackCount, &c.PersistenceFailures); err != nil {
			rows.Close()
			return nil, err
		}
		out.Comparisons = append(out.Comparisons, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = d.QueryContext(ctx, `WITH ev AS (
			SELECT date_trunc('day', created_at) AS day, id, status
			FROM reporting_evaluations
			WHERE company_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)
		), evagg AS (
			SELECT day,
				count(*)::bigint AS evaluations,
				count(*) FILTER (WHERE status = 'scored')::bigint AS scored,
				count(*) FILTER (WHERE status = 'blocked')::bigint AS blocked,
				count(*) FILTER (WHERE status = 'failed')::bigint AS failed,
				count(*) FILTER (WHERE status = 'unavailable')::bigint AS unavailable
			FROM ev GROUP BY day
		), res AS (
			SELECT ev.day,
				COALESCE(sum(r.cases_total), 0)::bigint AS cases_total,
				COALESCE(sum(r.cases_passed), 0)::bigint AS cases_passed,
				COALESCE(sum(r.cases_failed), 0)::bigint AS cases_failed,
				COALESCE(sum(r.first_run_failures), 0)::bigint AS first_run_failures,
				sum(r.cost_micros)::bigint AS cost_micros,
				count(r.latency_ms)::bigint AS latency_samples,
				avg(r.latency_ms)::float8 AS latency_avg
			FROM reporting_evaluation_results r JOIN ev ON ev.id = r.evaluation_id
			GROUP BY ev.day
		)
		SELECT COALESCE(e.day, r.day) AS day,
			COALESCE(e.evaluations, 0)::bigint,
			COALESCE(e.scored, 0)::bigint,
			COALESCE(e.blocked, 0)::bigint,
			COALESCE(e.failed, 0)::bigint,
			COALESCE(e.unavailable, 0)::bigint,
			COALESCE(r.cases_total, 0)::bigint,
			COALESCE(r.cases_passed, 0)::bigint,
			COALESCE(r.cases_failed, 0)::bigint,
			COALESCE(r.first_run_failures, 0)::bigint,
			r.cost_micros,
			COALESCE(r.latency_samples, 0)::bigint,
			r.latency_avg
		FROM evagg e FULL OUTER JOIN res r ON e.day = r.day
		ORDER BY 1`, companyID, sinceArg)
	if err != nil {
		return nil, fmt.Errorf("reporting generation: quality trends: %w", err)
	}
	for rows.Next() {
		var t ReportingQualityTrend
		var cost sql.NullInt64
		var avg sql.NullFloat64
		if err := rows.Scan(&t.Day, &t.Evaluations, &t.Scored, &t.Blocked, &t.Failed,
			&t.Unavailable, &t.CasesTotal, &t.CasesPassed, &t.CasesFailed,
			&t.FirstRunFailures, &cost, &t.LatencySamples, &avg); err != nil {
			rows.Close()
			return nil, err
		}
		if cost.Valid {
			v := cost.Int64
			t.CostMicros = &v
		}
		if avg.Valid {
			v := avg.Float64
			t.LatencyAvgMS = &v
		}
		out.Trends = append(out.Trends, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return out, nil
}

// ReportingBaselineRestoreRecord is one append-only baseline restore decision
// with the retained baseline bundle digest resolved when available.
type ReportingBaselineRestoreRecord struct {
	ID                     int64     `json:"id"`
	CompanyID              int64     `json:"company_id"`
	PreviousProposalID     int64     `json:"previous_proposal_id"`
	PreviousProposalDigest string    `json:"previous_proposal_digest"`
	BaselineBundleID       int64     `json:"baseline_bundle_id"`
	BaselineBundleDigest   string    `json:"baseline_bundle_digest,omitempty"`
	DecidedBy              string    `json:"decided_by"`
	Reason                 string    `json:"reason,omitempty"`
	ExpectedCurrentID      int64     `json:"expected_current_id"`
	ExpectedCurrentDigest  string    `json:"expected_current_digest"`
	CreatedAt              time.Time `json:"created_at"`
}

// ListRecentReportingBaselineRestores returns newest baseline restore actions.
func (d *DB) ListRecentReportingBaselineRestores(ctx context.Context, companyID int64, limit int) ([]ReportingBaselineRestoreRecord, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingGenerationInvalid)
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > MaxReportingMaintenanceLimit {
		limit = MaxReportingMaintenanceLimit
	}
	rows, err := d.QueryContext(ctx, `SELECT d.id, d.company_id, d.previous_proposal_id,
			d.previous_proposal_digest, d.baseline_bundle_id, COALESCE(b.manifest_digest, ''),
			d.decided_by, d.reason, d.expected_current_id, d.expected_current_digest, d.created_at
		FROM reporting_baseline_restore_decisions d
		LEFT JOIN reporting_asset_bundles b ON b.id = d.baseline_bundle_id
		WHERE d.company_id = $1
		ORDER BY d.created_at DESC, d.id DESC LIMIT $2`, companyID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportingBaselineRestoreRecord{}
	for rows.Next() {
		var r ReportingBaselineRestoreRecord
		if err := rows.Scan(&r.ID, &r.CompanyID, &r.PreviousProposalID, &r.PreviousProposalDigest,
			&r.BaselineBundleID, &r.BaselineBundleDigest, &r.DecidedBy, &r.Reason,
			&r.ExpectedCurrentID, &r.ExpectedCurrentDigest, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
