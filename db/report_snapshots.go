package db

// Reporting snapshots (migration 0038): the durable record of which inputs
// produced one generated report, plus the append-only decision history the
// reporting-learning plan requires. Written after a generation succeeds; a
// write failure is the caller's to log, never a reason to fail the generation.

import (
	"database/sql"
	"time"
)

// ReportSnapshot is one generation's resolved reporting inputs.
type ReportSnapshot struct {
	ID           int64
	TaskID       string
	ReportID     *int64 // nil when the report row is absent or was deleted
	BundleDigest string
	Bundle       []byte // the Bundle JSON this digest hashes
	Locale       string
	AppRevision  string
	CreatedAt    time.Time
}

// SaveReportSnapshot records one snapshot, returning its id. One row per
// (task_id, bundle_digest): re-recording the same inputs updates the report
// link (the newest artifact) rather than accumulating duplicate rows, so a
// regeneration is not mistaken for a new set of inputs. An empty ReportID
// leaves the previous link in place.
func (d *DB) SaveReportSnapshot(s ReportSnapshot) (int64, error) {
	bundle := s.Bundle
	if len(bundle) == 0 {
		bundle = []byte(`{}`)
	}
	var id int64
	err := d.QueryRow(`INSERT INTO report_snapshots (task_id, report_id, bundle_digest, bundle, locale, app_revision)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6)
		ON CONFLICT (task_id, bundle_digest) DO UPDATE SET
			report_id = COALESCE(EXCLUDED.report_id, report_snapshots.report_id),
			-- same inputs, newest artifact: keep the row's metadata describing the
			-- generation that actually wrote the linked report.
			locale       = EXCLUDED.locale,
			app_revision = EXCLUDED.app_revision,
			created_at   = now()
		RETURNING id`,
		s.TaskID, s.ReportID, s.BundleDigest, string(bundle), s.Locale, s.AppRevision).Scan(&id)
	return id, err
}

// GetReportSnapshot returns one snapshot, or nil when it does not exist.
func (d *DB) GetReportSnapshot(id int64) (*ReportSnapshot, error) {
	return scanReportSnapshot(d.QueryRow(`SELECT id, task_id, report_id, bundle_digest, bundle::text, locale, app_revision, created_at
		FROM report_snapshots WHERE id=$1`, id))
}

// ListReportSnapshots returns a task's snapshots, newest first.
func (d *DB) ListReportSnapshots(taskID string) ([]*ReportSnapshot, error) {
	rows, err := d.Query(`SELECT id, task_id, report_id, bundle_digest, bundle::text, locale, app_revision, created_at
		FROM report_snapshots WHERE task_id=$1 ORDER BY created_at DESC, id DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ReportSnapshot{}
	for rows.Next() {
		s, err := scanReportSnapshot(rows)
		if err != nil {
			return out, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanReportSnapshot(sc interface{ Scan(...any) error }) (*ReportSnapshot, error) {
	var s ReportSnapshot
	var reportID sql.NullInt64
	var bundle string
	err := sc.Scan(&s.ID, &s.TaskID, &reportID, &s.BundleDigest, &bundle, &s.Locale, &s.AppRevision, &s.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if reportID.Valid {
		id := reportID.Int64
		s.ReportID = &id
	}
	s.Bundle = []byte(bundle)
	return &s, nil
}

// ReportDecision is one append-only reporting-learning decision.
type ReportDecision struct {
	ID           int64
	SubjectKind  string // e.g. report_snapshot
	SubjectID    int64
	Actor        string
	Action       string
	Reason       string
	BeforeDigest string
	AfterDigest  string
	CreatedAt    time.Time
}

// RecordReportDecision appends one decision, returning its id.
func (d *DB) RecordReportDecision(dec ReportDecision) (int64, error) {
	var id int64
	err := d.QueryRow(`INSERT INTO report_decisions (subject_kind, subject_id, actor, action, reason, before_digest, after_digest)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		dec.SubjectKind, dec.SubjectID, dec.Actor, dec.Action, dec.Reason, dec.BeforeDigest, dec.AfterDigest).Scan(&id)
	return id, err
}
