package db

// Reporting usage accounting and operations monitoring (migration 0046,
// Phase 7 of docs/hermes-inspired-self-improvement-plan.md §§ 13, 14).
//
// A usage row records what one generation's reporting-learning decision did to
// the deliverable, not what any learned guidance said. It stores the minimum
// metadata an operator needs to tell successful use from fallback:
//
//	applied   an owner-approved revision was consumed
//	fallback  approved mode was configured but baseline/defaults were used
//	observed  observe mode recorded a measurement; the deliverable was unchanged
//	shadow    shadow mode evaluated separately; the deliverable was unchanged
//
// Company scope is mandatory. A missing audience is never written as a
// NULL/shared row, and a positive proposal id is verified in the same statement
// to be an approved revision of that company with the claimed digest. This
// layer reads no proposal content and cannot activate, approve or promote
// anything: writing usage never changes a proposal status or the current
// pointer.
//
// The rows are append-only in normal operation (the migration's trigger refuses
// UPDATE). Deletion is reserved for company deletion (ON DELETE CASCADE) and an
// operator-run bounded retention policy; see docs/report-learning-operations.md.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Reporting usage modes. "off" is deliberately absent: the default mode records
// nothing, so a disabled subsystem leaves no activity that could be mistaken
// for use. Callers pass the mode resolved for the generation, not the global
// configuration.
const (
	ReportingUsageModeObserve  = "observe"
	ReportingUsageModeShadow   = "shadow"
	ReportingUsageModeApproved = "approved"
)

// Reporting usage outcomes.
const (
	ReportingUsageOutcomeApplied  = "applied"
	ReportingUsageOutcomeFallback = "fallback"
	ReportingUsageOutcomeObserved = "observed"
	ReportingUsageOutcomeShadow   = "shadow"
)

const (
	// maxReportingUsageTaskID bounds the stored task identifier. A task id is an
	// opaque handle, not a description.
	maxReportingUsageTaskID = 256
	// maxReportingUsageReason bounds the operator-facing reason. Reasons are
	// short labels ("integrity_mismatch", "no_eligible_revision"), never report
	// content or model output.
	maxReportingUsageReason = 512
	// DefaultReportingMaintenanceLimit is the maintenance preview's default
	// number of items.
	DefaultReportingMaintenanceLimit = 25
	// MaxReportingMaintenanceLimit caps every maintenance query, so a caller
	// cannot turn the preview into an unbounded scan.
	MaxReportingMaintenanceLimit = 100
)

var (
	// ErrReportingUsageInvalid marks malformed input.
	ErrReportingUsageInvalid = errors.New("reporting usage: invalid")
	// ErrReportingUsageUnknownProposal means a positive proposal id did not
	// name an approved revision of the given company with the claimed digest.
	// The message deliberately does not say which of those checks failed, so a
	// cross-company id is not distinguishable from a missing or changed one.
	ErrReportingUsageUnknownProposal = errors.New("reporting usage: proposal is not an approved revision of this company")
)

// ReportingUsageInput is one usage event. CompanyID is the explicit audience
// and is never inferred from TaskID. ProposalID 0 means baseline;
// ProposalDigest must then be empty. A positive ProposalID requires the
// matching 64-character lowercase hex digest.
type ReportingUsageInput struct {
	CompanyID      int64
	ProposalID     int64
	ProposalDigest string
	TaskID         string
	Mode           string
	Outcome        string
	Reason         string
}

var reportingUsageModes = map[string]bool{
	ReportingUsageModeObserve:  true,
	ReportingUsageModeShadow:   true,
	ReportingUsageModeApproved: true,
}

var reportingUsageOutcomes = map[string]bool{
	ReportingUsageOutcomeApplied:  true,
	ReportingUsageOutcomeFallback: true,
	ReportingUsageOutcomeObserved: true,
	ReportingUsageOutcomeShadow:   true,
}

// ValidReportingUsageMode reports whether s is a mode this table records.
// "off" is intentionally invalid.
func ValidReportingUsageMode(s string) bool { return reportingUsageModes[s] }

// ValidReportingUsageOutcome reports whether s is a known outcome.
func ValidReportingUsageOutcome(s string) bool { return reportingUsageOutcomes[s] }

// reportingUsageOutcomeMatchesMode enforces the same pairing as the migration's
// CHECK, so an invalid event is refused by Go before it reaches PostgreSQL.
func reportingUsageOutcomeMatchesMode(mode, outcome string) bool {
	switch outcome {
	case ReportingUsageOutcomeApplied, ReportingUsageOutcomeFallback:
		return mode == ReportingUsageModeApproved
	case ReportingUsageOutcomeObserved:
		return mode == ReportingUsageModeObserve
	case ReportingUsageOutcomeShadow:
		return mode == ReportingUsageModeShadow
	default:
		return false
	}
}

// sanitizeReportingUsageText trims text, turns control characters into spaces
// (so a newline cannot forge a log/CSV line) and caps it by rune count. It
// never tries to interpret the value.
func sanitizeReportingUsageText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	written := 0
	for _, r := range s {
		if written >= maxRunes {
			break
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		b.WriteRune(r)
		written++
	}
	return strings.TrimSpace(b.String())
}

// normalizeReportingUsage validates and minimizes one event. It returns a copy
// so the caller's value is not mutated.
func normalizeReportingUsage(in ReportingUsageInput) (ReportingUsageInput, error) {
	if in.CompanyID <= 0 {
		return in, fmt.Errorf("%w: company id must be positive", ErrReportingUsageInvalid)
	}
	if in.ProposalID < 0 {
		return in, fmt.Errorf("%w: proposal id must not be negative", ErrReportingUsageInvalid)
	}
	if !ValidReportingUsageMode(in.Mode) {
		return in, fmt.Errorf("%w: unknown mode %q", ErrReportingUsageInvalid, in.Mode)
	}
	if !ValidReportingUsageOutcome(in.Outcome) {
		return in, fmt.Errorf("%w: unknown outcome %q", ErrReportingUsageInvalid, in.Outcome)
	}
	if !reportingUsageOutcomeMatchesMode(in.Mode, in.Outcome) {
		return in, fmt.Errorf("%w: outcome %q is not valid in mode %q",
			ErrReportingUsageInvalid, in.Outcome, in.Mode)
	}
	in.ProposalDigest = strings.ToLower(strings.TrimSpace(in.ProposalDigest))
	if in.ProposalID == 0 {
		if in.ProposalDigest != "" {
			return in, fmt.Errorf("%w: baseline usage must not claim a proposal digest", ErrReportingUsageInvalid)
		}
	} else if !validReportingProposalDigest(in.ProposalDigest) {
		return in, fmt.Errorf("%w: proposal digest must be 64 lowercase hex characters", ErrReportingUsageInvalid)
	}
	if in.Outcome == ReportingUsageOutcomeApplied && in.ProposalID == 0 {
		return in, fmt.Errorf("%w: applied usage requires the approved proposal it consumed", ErrReportingUsageInvalid)
	}
	in.TaskID = sanitizeReportingUsageText(in.TaskID, maxReportingUsageTaskID)
	in.Reason = sanitizeReportingUsageText(in.Reason, maxReportingUsageReason)
	return in, nil
}

// RecordReportingUsage appends one company-scoped usage event and returns its
// id. A positive ProposalID is verified in the same statement: the proposal
// must exist, belong to companyID, carry the exact digest and be approved. A
// failure writes nothing and reports ErrReportingUsageUnknownProposal without
// disclosing which condition failed.
func (d *DB) RecordReportingUsage(ctx context.Context, in ReportingUsageInput) (int64, error) {
	norm, err := normalizeReportingUsage(in)
	if err != nil {
		return 0, err
	}
	if d == nil {
		return 0, errors.New("reporting usage: no database")
	}
	var id int64
	err = d.QueryRowContext(ctx, `INSERT INTO reporting_usage
		(company_id, proposal_id, proposal_digest, task_id, mode, outcome, reason)
		SELECT $1::bigint, $2::bigint, $3::text, $4::text, $5::text, $6::text, $7::text
		WHERE $2 = 0 OR EXISTS (
			SELECT 1 FROM reporting_proposals
			WHERE id = $2 AND company_id = $1 AND proposal_digest = $3 AND status = 'approved'
		)
		RETURNING id`,
		norm.CompanyID, norm.ProposalID, norm.ProposalDigest, norm.TaskID, norm.Mode, norm.Outcome, norm.Reason).
		Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: proposal %d", ErrReportingUsageUnknownProposal, norm.ProposalID)
	}
	if err != nil {
		return 0, fmt.Errorf("reporting usage: record: %w", err)
	}
	return id, nil
}

// ReportingUsageStats is the outcome rollup for one company and window.
// AppliedRate and FallbackRate are nil when approved mode produced no attempt;
// they are not zero then, because "no data" and "zero percent" differ.
type ReportingUsageStats struct {
	CompanyID        int64      `json:"company_id"`
	Total            int64      `json:"total"`
	Applied          int64      `json:"applied"`
	Fallback         int64      `json:"fallback"`
	Observed         int64      `json:"observed"`
	Shadow           int64      `json:"shadow"`
	ApprovedAttempts int64      `json:"approved_attempts"`
	AppliedRate      *float64   `json:"applied_rate"`
	FallbackRate     *float64   `json:"fallback_rate"`
	LastEventAt      *time.Time `json:"last_event_at,omitempty"`
}

func reportingUsageRate(numerator, denominator int64) *float64 {
	if denominator <= 0 {
		return nil
	}
	v := float64(numerator) / float64(denominator)
	return &v
}

// ReportingUsageStats aggregates one company's usage. A zero since means all
// time; otherwise only rows created at or after since are counted. Scoping is
// the company filter alone, so another company's usage can never contribute.
func (d *DB) ReportingUsageStats(ctx context.Context, companyID int64, since time.Time) (*ReportingUsageStats, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingUsageInvalid)
	}
	var sinceArg any
	if !since.IsZero() {
		sinceArg = since
	}
	stats := &ReportingUsageStats{CompanyID: companyID}
	var last sql.NullTime
	err := d.QueryRowContext(ctx, `SELECT
			count(*),
			count(*) FILTER (WHERE outcome = 'applied'),
			count(*) FILTER (WHERE outcome = 'fallback'),
			count(*) FILTER (WHERE outcome = 'observed'),
			count(*) FILTER (WHERE outcome = 'shadow'),
			max(created_at)
		FROM reporting_usage
		WHERE company_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)`,
		companyID, sinceArg).
		Scan(&stats.Total, &stats.Applied, &stats.Fallback, &stats.Observed, &stats.Shadow, &last)
	if err != nil {
		return nil, fmt.Errorf("reporting usage: stats: %w", err)
	}
	stats.ApprovedAttempts = stats.Applied + stats.Fallback
	stats.AppliedRate = reportingUsageRate(stats.Applied, stats.ApprovedAttempts)
	stats.FallbackRate = reportingUsageRate(stats.Fallback, stats.ApprovedAttempts)
	if last.Valid {
		at := last.Time
		stats.LastEventAt = &at
	}
	return stats, nil
}

// ReportingEvaluationStats is the quality/calibration rollup for one company
// and window. It reports what the evaluator observed; it never promotes.
type ReportingEvaluationStats struct {
	CompanyID          int64      `json:"company_id"`
	Total              int64      `json:"total"`
	Scored             int64      `json:"scored"`
	Blocked            int64      `json:"blocked"`
	Failed             int64      `json:"failed"`
	Unavailable        int64      `json:"unavailable"`
	CalibrationPassed  int64      `json:"calibration_passed"`
	CalibrationFailed  int64      `json:"calibration_failed"`
	CalibrationUnknown int64      `json:"calibration_unknown"`
	LastEvaluationAt   *time.Time `json:"last_evaluation_at,omitempty"`
}

// ReportingEvaluationStats aggregates the persisted evaluations for one
// company. Unavailable and failed evaluations stay visible separately from
// blocked ones, so a broken evaluator is not mistaken for a quality verdict.
func (d *DB) ReportingEvaluationStats(ctx context.Context, companyID int64, since time.Time) (*ReportingEvaluationStats, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingUsageInvalid)
	}
	var sinceArg any
	if !since.IsZero() {
		sinceArg = since
	}
	stats := &ReportingEvaluationStats{CompanyID: companyID}
	var last sql.NullTime
	err := d.QueryRowContext(ctx, `SELECT
			count(*),
			count(*) FILTER (WHERE status = 'scored'),
			count(*) FILTER (WHERE status = 'blocked'),
			count(*) FILTER (WHERE status = 'failed'),
			count(*) FILTER (WHERE status = 'unavailable'),
			count(*) FILTER (WHERE calibration = 'passed'),
			count(*) FILTER (WHERE calibration = 'failed'),
			count(*) FILTER (WHERE calibration = 'unknown'),
			max(created_at)
		FROM reporting_evaluations
		WHERE company_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)`,
		companyID, sinceArg).
		Scan(&stats.Total, &stats.Scored, &stats.Blocked, &stats.Failed, &stats.Unavailable,
			&stats.CalibrationPassed, &stats.CalibrationFailed, &stats.CalibrationUnknown, &last)
	if err != nil {
		return nil, fmt.Errorf("reporting usage: evaluation stats: %w", err)
	}
	if last.Valid {
		at := last.Time
		stats.LastEvaluationAt = &at
	}
	return stats, nil
}

// ReportingBacklog is the owner's review queue and active-revision state. It
// reports counts and the oldest pending age; it never changes a proposal.
type ReportingBacklog struct {
	CompanyID             int64      `json:"company_id"`
	PendingProposals      int64      `json:"pending_proposals"`
	OldestPendingAt       *time.Time `json:"oldest_pending_at,omitempty"`
	PendingOlderThanDay   int64      `json:"pending_older_than_24h"`
	ApprovedProposals     int64      `json:"approved_proposals"`
	RejectedProposals     int64      `json:"rejected_proposals"`
	CurrentProposalID     int64      `json:"current_proposal_id"`
	CurrentProposalDigest string     `json:"current_proposal_digest,omitempty"`
	CurrentUpdatedAt      *time.Time `json:"current_updated_at,omitempty"`
}

// ReportingBacklog reads the company's proposal backlog and current pointer.
// The pointer is read as stored; a missing row is baseline (id 0), which is a
// normal state and not an error.
func (d *DB) ReportingBacklog(ctx context.Context, companyID int64) (*ReportingBacklog, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingUsageInvalid)
	}
	backlog := &ReportingBacklog{CompanyID: companyID}
	var oldest sql.NullTime
	err := d.QueryRowContext(ctx, `SELECT
			count(*) FILTER (WHERE status = 'pending'),
			min(created_at) FILTER (WHERE status = 'pending'),
			count(*) FILTER (WHERE status = 'pending' AND created_at < now() - interval '24 hours'),
			count(*) FILTER (WHERE status = 'approved'),
			count(*) FILTER (WHERE status = 'rejected')
		FROM reporting_proposals WHERE company_id = $1`, companyID).
		Scan(&backlog.PendingProposals, &oldest, &backlog.PendingOlderThanDay,
			&backlog.ApprovedProposals, &backlog.RejectedProposals)
	if err != nil {
		return nil, fmt.Errorf("reporting usage: proposal backlog: %w", err)
	}
	if oldest.Valid {
		at := oldest.Time
		backlog.OldestPendingAt = &at
	}

	var updated sql.NullTime
	err = d.QueryRowContext(ctx, `SELECT proposal_id, proposal_digest, updated_at
		FROM reporting_proposal_current WHERE company_id = $1`, companyID).
		Scan(&backlog.CurrentProposalID, &backlog.CurrentProposalDigest, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return backlog, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting usage: current pointer: %w", err)
	}
	if updated.Valid {
		at := updated.Time
		backlog.CurrentUpdatedAt = &at
	}
	return backlog, nil
}

// ReportingDecisionStats is the owner-decision rollup for one company/window.
type ReportingDecisionStats struct {
	CompanyID      int64      `json:"company_id"`
	Approvals      int64      `json:"approvals"`
	Rejections     int64      `json:"rejections"`
	Rollbacks      int64      `json:"rollbacks"`
	LastDecisionAt *time.Time `json:"last_decision_at,omitempty"`
}

// ReportingDecisionStats aggregates the append-only owner decision log.
func (d *DB) ReportingDecisionStats(ctx context.Context, companyID int64, since time.Time) (*ReportingDecisionStats, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingUsageInvalid)
	}
	var sinceArg any
	if !since.IsZero() {
		sinceArg = since
	}
	stats := &ReportingDecisionStats{CompanyID: companyID}
	var last sql.NullTime
	err := d.QueryRowContext(ctx, `SELECT
			count(*) FILTER (WHERE action = 'approve'),
			count(*) FILTER (WHERE action = 'reject'),
			count(*) FILTER (WHERE action = 'rollback'),
			max(created_at)
		FROM reporting_proposal_decisions
		WHERE company_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)`,
		companyID, sinceArg).
		Scan(&stats.Approvals, &stats.Rejections, &stats.Rollbacks, &last)
	if err != nil {
		return nil, fmt.Errorf("reporting usage: decision stats: %w", err)
	}
	if last.Valid {
		at := last.Time
		stats.LastDecisionAt = &at
	}
	return stats, nil
}

// ListRecentReportingDecisions returns the newest owner decisions for one
// company, for the revision-history panel. It is read-only and company-scoped.
func (d *DB) ListRecentReportingDecisions(ctx context.Context, companyID int64, limit int) ([]ReportingProposalDecision, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingUsageInvalid)
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > MaxReportingMaintenanceLimit {
		limit = MaxReportingMaintenanceLimit
	}
	rows, err := d.QueryContext(ctx, `SELECT id, company_id, proposal_id, action, decided_by,
			reason, expected_current_id, expected_current_digest, previous_current_id,
			resulting_current_id, proposal_digest, created_at
		FROM reporting_proposal_decisions
		WHERE company_id = $1
		ORDER BY created_at DESC, id DESC LIMIT $2`, companyID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportingProposalDecision{}
	for rows.Next() {
		var dec ReportingProposalDecision
		if err := rows.Scan(&dec.ID, &dec.CompanyID, &dec.ProposalID, &dec.Action, &dec.DecidedBy,
			&dec.Reason, &dec.ExpectedCurrentID, &dec.ExpectedCurrentDigest, &dec.PreviousCurrentID,
			&dec.ResultingCurrentID, &dec.ProposalDigest, &dec.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, dec)
	}
	return out, rows.Err()
}

// ReportingMaintenanceItem is one reviewable backlog entry. It carries ids,
// status and a short reason only; no report or guidance content.
type ReportingMaintenanceItem struct {
	Source         string    `json:"source"` // proposal | usage
	ID             int64     `json:"id"`
	ProposalID     int64     `json:"proposal_id"`
	ProposalDigest string    `json:"proposal_digest,omitempty"`
	Kind           string    `json:"kind,omitempty"`
	TaskID         string    `json:"task_id,omitempty"`
	Status         string    `json:"status"`
	Reason         string    `json:"reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// ReportingMaintenanceReport is a bounded, read-only maintenance preview.
// ReadOnly is always true: the preview cannot activate a proposal, move the
// current pointer or change any state.
type ReportingMaintenanceReport struct {
	CompanyID   int64                      `json:"company_id"`
	Limit       int                        `json:"limit"`
	ReadOnly    bool                       `json:"read_only"`
	GeneratedAt time.Time                  `json:"generated_at"`
	Items       []ReportingMaintenanceItem `json:"items"`
	Truncated   bool                       `json:"truncated"`
	Suggestions []string                   `json:"suggestions"`
}

// NormalizeReportingMaintenanceLimit clamps a requested preview size into the
// bounded range. A non-positive request selects the default.
func NormalizeReportingMaintenanceLimit(limit int) int {
	if limit <= 0 {
		return DefaultReportingMaintenanceLimit
	}
	if limit > MaxReportingMaintenanceLimit {
		return MaxReportingMaintenanceLimit
	}
	return limit
}

// RunReportingMaintenance previews bounded maintenance for one company:
// pending proposals awaiting an owner decision and recent approved-mode
// fallbacks, oldest first, capped by limit. It performs only SELECTs. The
// caller supplies a deadline (the HTTP layer uses a short one) and the query
// limit keeps the work bounded even on a large backlog.
func (d *DB) RunReportingMaintenance(ctx context.Context, companyID int64, limit int) (*ReportingMaintenanceReport, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company id must be positive", ErrReportingUsageInvalid)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit = NormalizeReportingMaintenanceLimit(limit)
	report := &ReportingMaintenanceReport{
		CompanyID:   companyID,
		Limit:       limit,
		ReadOnly:    true,
		GeneratedAt: time.Now().UTC(),
		Items:       []ReportingMaintenanceItem{},
		Suggestions: []string{},
	}

	// One extra row tells us the backlog exceeds the limit without counting the
	// whole table.
	fetch := limit + 1
	pending, pendingMore, err := d.reportingMaintenancePendingProposals(ctx, companyID, fetch)
	if err != nil {
		return nil, err
	}
	fallbacks, fallbackMore, err := d.reportingMaintenanceFallbacks(ctx, companyID, fetch)
	if err != nil {
		return nil, err
	}

	combined := append(pending, fallbacks...)
	if len(combined) > limit {
		report.Truncated = true
		combined = combined[:limit]
	}
	report.Truncated = report.Truncated || pendingMore || fallbackMore
	report.Items = combined

	if len(pending) > 0 {
		report.Suggestions = append(report.Suggestions,
			"Review the pending reporting proposal(s): approval is an owner decision, and maintenance cannot activate them.")
	}
	if len(fallbacks) > 0 {
		report.Suggestions = append(report.Suggestions,
			"Investigate the recent approved-mode fallback(s): check evaluation eligibility, proposal integrity and the current pointer.")
	}
	if len(report.Items) == 0 {
		report.Suggestions = append(report.Suggestions, "No maintenance backlog was found for this company.")
	}
	return report, nil
}

// reportingMaintenancePage trims a fetch(limit+1) page to at most limit rows
// and reports whether a further row existed. Both maintenance readers use it,
// so a large backlog costs one bounded query instead of a COUNT over the table.
func reportingMaintenancePage(items []ReportingMaintenanceItem, fetch int) ([]ReportingMaintenanceItem, bool) {
	if fetch <= 1 {
		return items, false
	}
	if len(items) >= fetch {
		return items[:fetch-1], true
	}
	return items, false
}

// reportingMaintenancePendingProposals reads the oldest pending proposals.
func (d *DB) reportingMaintenancePendingProposals(ctx context.Context, companyID int64, fetch int) ([]ReportingMaintenanceItem, bool, error) {
	rows, err := d.QueryContext(ctx, `SELECT id, proposal_digest, kind, created_at
		FROM reporting_proposals
		WHERE company_id = $1 AND status = 'pending'
		ORDER BY created_at ASC, id ASC LIMIT $2`, companyID, fetch)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items := []ReportingMaintenanceItem{}
	for rows.Next() {
		var item ReportingMaintenanceItem
		item.Source = "proposal"
		item.Status = ReportingProposalStatusPending
		if err := rows.Scan(&item.ID, &item.ProposalDigest, &item.Kind, &item.CreatedAt); err != nil {
			return nil, false, err
		}
		// For a proposal row, the reviewable revision id is the row id; the
		// stored model proposal_id is informational and deliberately omitted.
		item.ProposalID = item.ID
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	items, more := reportingMaintenancePage(items, fetch)
	return items, more, nil
}

// reportingMaintenanceFallbacks reads recent approved-mode fallback events,
// newest first (the most recent breakage is the most useful to show first).
func (d *DB) reportingMaintenanceFallbacks(ctx context.Context, companyID int64, fetch int) ([]ReportingMaintenanceItem, bool, error) {
	rows, err := d.QueryContext(ctx, `SELECT id, task_id, proposal_id, proposal_digest, reason, created_at
		FROM reporting_usage
		WHERE company_id = $1 AND outcome = 'fallback'
		ORDER BY created_at DESC, id DESC LIMIT $2`, companyID, fetch)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items := []ReportingMaintenanceItem{}
	for rows.Next() {
		var item ReportingMaintenanceItem
		item.Source = "usage"
		item.Status = ReportingUsageOutcomeFallback
		if err := rows.Scan(&item.ID, &item.TaskID, &item.ProposalID, &item.ProposalDigest,
			&item.Reason, &item.CreatedAt); err != nil {
			return nil, false, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	items, more := reportingMaintenancePage(items, fetch)
	return items, more, nil
}
