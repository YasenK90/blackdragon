package db

// Candidate reporting memory (migration 0040): durable items, immutable
// revisions and their sources. Phase 3 records candidates only — there is no
// status or column that activates a revision, and the report renderer reads
// none of these tables.

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Report sections a memory item can target.
const (
	MemorySectionExecutiveSummary = "executive_summary"
	MemorySectionFindings         = "findings"
	MemorySectionRemediation      = "remediation"
	MemorySectionCompliance       = "compliance"
	MemorySectionFormatting       = "formatting"
	MemorySectionPrivacy          = "privacy"
	MemorySectionMethodology      = "methodology"
	MemorySectionAppendix         = "appendix"
)

// Revision statuses. Deliberately no "active": Phase 3 cannot promote a
// revision into production reporting.
const (
	MemoryStatusCandidate   = "candidate"
	MemoryStatusQuarantined = "quarantined"
	MemoryStatusValidated   = "validated"
	MemoryStatusRejected    = "rejected"
	MemoryStatusSuspended   = "suspended"
	MemoryStatusArchived    = "archived"
)

// Decision vocabulary for report_decisions rows about a memory revision. The
// table is free text and append-only; these constants are what this phase
// writes.
const (
	MemoryDecisionSubjectRevision = "report_memory_revision"
	MemoryDecisionSuspend         = "suspend"
	MemoryDecisionArchive         = "archive"
)

// ErrMemoryPinned refuses to archive a revision whose item is pinned. Pinning
// is the operator's way to keep guidance out of automatic retirement.
var ErrMemoryPinned = errors.New("reporting memory: item is pinned")

var memorySections = map[string]bool{
	MemorySectionExecutiveSummary: true,
	MemorySectionFindings:         true,
	MemorySectionRemediation:      true,
	MemorySectionCompliance:       true,
	MemorySectionFormatting:       true,
	MemorySectionPrivacy:          true,
	MemorySectionMethodology:      true,
	MemorySectionAppendix:         true,
}

var memoryRevisionStatuses = map[string]bool{
	MemoryStatusCandidate:   true,
	MemoryStatusQuarantined: true,
	MemoryStatusValidated:   true,
	MemoryStatusRejected:    true,
	MemoryStatusSuspended:   true,
	MemoryStatusArchived:    true,
}

// ValidMemorySection reports whether s is a known report section.
func ValidMemorySection(s string) bool { return memorySections[s] }

// ValidMemoryStatus reports whether s is a known revision status. It rejects
// "active": activation is not a Phase 3 state.
func ValidMemoryStatus(s string) bool { return memoryRevisionStatuses[s] }

// MemoryItem is one slot memory lives at: a feedback category for a report
// section, in a locale, for one audience. CompanyID nil means the audience is
// unavailable (missing or ambiguous task scope), never global.
type MemoryItem struct {
	ID        int64
	CompanyID *int64
	Category  string
	Section   string
	Locale    string
	Pinned    bool
	CreatedAt time.Time
}

// MemoryRevision is immutable content at one item slot. A correction is a new
// revision linked by ParentRevisionID, never an update.
type MemoryRevision struct {
	ID               int64
	ItemID           int64
	ParentRevisionID *int64
	RevisionNo       int
	Content          string
	ContentDigest    string
	Status           string
	AdmissionReason  string
	CreatedBy        string
	CreatedAt        time.Time
}

// MemorySource is why a revision is believed: one feedback row, or a manual
// evidence reference. WithdrawnAt records retraction without deleting history.
type MemorySource struct {
	ID               int64
	RevisionID       int64
	FeedbackID       *int64
	SourceKind       string
	EvidenceRef      string
	WithdrawnAt      *time.Time
	WithdrawalReason string
	CreatedAt        time.Time
}

// MemoryCandidate is one revision with its item and non-withdrawn source
// count, so previews and tests never need a second query.
type MemoryCandidate struct {
	Item        MemoryItem
	Revision    MemoryRevision
	LiveSources int
}

// MemoryCandidateInput is one candidate to save. FeedbackIDs become feedback
// sources; an existing revision never changes status or admission reason.
type MemoryCandidateInput struct {
	Category        string
	Section         string
	Locale          string
	CompanyID       *int64
	Content         string
	ContentDigest   string
	Status          string
	AdmissionReason string
	CreatedBy       string
	FeedbackIDs     []int64
}

// MemoryCandidateResult reports what SaveMemoryCandidate created. A re-run of
// identical input reports false/false/0.
type MemoryCandidateResult struct {
	ItemID          int64
	RevisionID      int64
	CreatedItem     bool
	CreatedRevision bool
	AddedSources    int
}

func validateMemoryCandidateInput(in MemoryCandidateInput) error {
	if !feedbackCategories[in.Category] {
		return fmt.Errorf("reporting memory: unknown category %q", in.Category)
	}
	if !memorySections[in.Section] {
		return fmt.Errorf("reporting memory: unknown section %q", in.Section)
	}
	if !memoryRevisionStatuses[in.Status] {
		return fmt.Errorf("reporting memory: unknown revision status %q", in.Status)
	}
	if strings.TrimSpace(in.Content) == "" {
		return fmt.Errorf("reporting memory: content must not be empty")
	}
	if strings.TrimSpace(in.ContentDigest) == "" {
		return fmt.Errorf("reporting memory: content digest must not be empty")
	}
	if strings.TrimSpace(in.CreatedBy) == "" {
		return fmt.Errorf("reporting memory: created_by must not be empty")
	}
	return nil
}

// SaveMemoryCandidate finds-or-creates the item for the slot, finds-or-creates
// the revision for its content digest and appends a source per feedback id, in
// one transaction. Idempotent: identical input adds no item, revision or
// source. An existing revision's status and admission reason are never changed,
// so re-deriving a quarantined revision cannot promote it.
func (d *DB) SaveMemoryCandidate(in MemoryCandidateInput) (*MemoryCandidateResult, error) {
	if err := validateMemoryCandidateInput(in); err != nil {
		return nil, err
	}

	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to do if the commit succeeded

	res := &MemoryCandidateResult{}

	var itemID int64
	err = tx.QueryRow(`SELECT id FROM report_memory_items
		WHERE category=$1 AND section=$2 AND locale=$3 AND company_id IS NOT DISTINCT FROM $4
		ORDER BY id LIMIT 1`, in.Category, in.Section, in.Locale, in.CompanyID).Scan(&itemID)
	switch {
	case err == sql.ErrNoRows:
		if err := tx.QueryRow(`INSERT INTO report_memory_items (category, company_id, section, locale)
			VALUES ($1, $2, $3, $4) RETURNING id`,
			in.Category, in.CompanyID, in.Section, in.Locale).Scan(&itemID); err != nil {
			return nil, err
		}
		res.CreatedItem = true
	case err != nil:
		return nil, err
	}

	// Lock the item so concurrent candidates for the same slot serialize their
	// revision numbering instead of racing to the same revision_no.
	var lockedID int64
	if err := tx.QueryRow(`SELECT id FROM report_memory_items WHERE id=$1 FOR UPDATE`, itemID).Scan(&lockedID); err != nil {
		return nil, err
	}

	var revisionID int64
	err = tx.QueryRow(`SELECT id FROM report_memory_revisions
		WHERE item_id=$1 AND content_digest=$2`, itemID, in.ContentDigest).Scan(&revisionID)
	switch {
	case err == sql.ErrNoRows:
		var revisionNo int
		if err := tx.QueryRow(`SELECT COALESCE(MAX(revision_no), 0) + 1
			FROM report_memory_revisions WHERE item_id=$1`, itemID).Scan(&revisionNo); err != nil {
			return nil, err
		}
		var parentID sql.NullInt64
		// The parent is the latest revision; absent for the first revision.
		if err := tx.QueryRow(`SELECT id FROM report_memory_revisions
			WHERE item_id=$1 ORDER BY revision_no DESC LIMIT 1`, itemID).Scan(&parentID); err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if err := tx.QueryRow(`INSERT INTO report_memory_revisions
			(item_id, revision_no, parent_revision_id, content, content_digest, status, admission_reason, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
			itemID, revisionNo, parentID, in.Content, in.ContentDigest,
			in.Status, in.AdmissionReason, in.CreatedBy).Scan(&revisionID); err != nil {
			return nil, err
		}
		res.CreatedRevision = true
	case err != nil:
		return nil, err
	}

	for _, feedbackID := range in.FeedbackIDs {
		if feedbackID <= 0 {
			continue
		}
		// The partial unique index makes a re-run a no-op instead of a duplicate.
		r, err := tx.Exec(`INSERT INTO report_memory_sources (revision_id, source_kind, feedback_id)
			VALUES ($1, 'feedback', $2)
			ON CONFLICT (revision_id, feedback_id) WHERE feedback_id IS NOT NULL DO NOTHING`,
			revisionID, feedbackID)
		if err != nil {
			return nil, err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return nil, err
		}
		res.AddedSources += int(n)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	res.ItemID = itemID
	res.RevisionID = revisionID
	return res, nil
}

// GetMemoryItem returns one item, or nil when it does not exist.
func (d *DB) GetMemoryItem(id int64) (*MemoryItem, error) {
	return scanMemoryItem(d.QueryRow(`SELECT id, company_id, category, section, locale, pinned, created_at
		FROM report_memory_items WHERE id=$1`, id))
}

func scanMemoryItem(sc interface{ Scan(...any) error }) (*MemoryItem, error) {
	var it MemoryItem
	var company sql.NullInt64
	err := sc.Scan(&it.ID, &company, &it.Category, &it.Section, &it.Locale, &it.Pinned, &it.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	it.CompanyID = nullInt64Ptr(company)
	return &it, nil
}

// ListMemoryRevisions returns one item's revisions in lineage order.
func (d *DB) ListMemoryRevisions(itemID int64) ([]*MemoryRevision, error) {
	rows, err := d.Query(`SELECT id, item_id, parent_revision_id, revision_no, content, content_digest,
		status, admission_reason, created_by, created_at
		FROM report_memory_revisions WHERE item_id=$1 ORDER BY revision_no, id`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*MemoryRevision{}
	for rows.Next() {
		r, err := scanMemoryRevision(rows)
		if err != nil {
			return out, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanMemoryRevision(sc interface{ Scan(...any) error }) (*MemoryRevision, error) {
	var r MemoryRevision
	var parent sql.NullInt64
	err := sc.Scan(&r.ID, &r.ItemID, &parent, &r.RevisionNo, &r.Content, &r.ContentDigest,
		&r.Status, &r.AdmissionReason, &r.CreatedBy, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.ParentRevisionID = nullInt64Ptr(parent)
	return &r, nil
}

// ListMemorySources returns one revision's sources in insertion order.
func (d *DB) ListMemorySources(revisionID int64) ([]*MemorySource, error) {
	rows, err := d.Query(`SELECT id, revision_id, source_kind, feedback_id, evidence_ref,
		withdrawn_at, withdrawal_reason, created_at
		FROM report_memory_sources WHERE revision_id=$1 ORDER BY id`, revisionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*MemorySource{}
	for rows.Next() {
		s := &MemorySource{}
		var feedback sql.NullInt64
		var withdrawn sql.NullTime
		if err := rows.Scan(&s.ID, &s.RevisionID, &s.SourceKind, &feedback, &s.EvidenceRef,
			&withdrawn, &s.WithdrawalReason, &s.CreatedAt); err != nil {
			return out, err
		}
		s.FeedbackID = nullInt64Ptr(feedback)
		if withdrawn.Valid {
			t := withdrawn.Time
			s.WithdrawnAt = &t
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

const memoryCandidateSelect = `SELECT i.id, i.company_id, i.category, i.section, i.locale, i.pinned, i.created_at,
       r.id, r.item_id, r.parent_revision_id, r.revision_no, r.content, r.content_digest,
       r.status, r.admission_reason, r.created_by, r.created_at,
       (SELECT count(*) FROM report_memory_sources s
         WHERE s.revision_id = r.id AND s.withdrawn_at IS NULL)
FROM report_memory_revisions r
JOIN report_memory_items i ON i.id = r.item_id`

// ListMemoryCandidates returns candidate/validated revisions for one audience,
// newest first. companyID nil selects the unavailable audience, never all
// audiences.
func (d *DB) ListMemoryCandidates(companyID *int64) ([]*MemoryCandidate, error) {
	audience := `i.company_id IS NULL`
	args := []any{}
	if companyID != nil {
		audience = `i.company_id = $1`
		args = append(args, *companyID)
	}
	rows, err := d.Query(memoryCandidateSelect+`
		WHERE r.status IN ('candidate', 'validated') AND `+audience+`
		ORDER BY r.created_at DESC, r.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	return scanMemoryCandidates(rows)
}

// EligibleMemoryRevisions returns validated revisions with at least one live
// source for exactly companyID. A non-positive audience yields none.
func (d *DB) EligibleMemoryRevisions(companyID int64) ([]*MemoryCandidate, error) {
	if companyID <= 0 {
		return []*MemoryCandidate{}, nil
	}
	rows, err := d.Query(memoryCandidateSelect+`
		WHERE r.status = 'validated'
		  AND i.company_id = $1
		  AND EXISTS (SELECT 1 FROM report_memory_sources s
		              WHERE s.revision_id = r.id AND s.withdrawn_at IS NULL)
		ORDER BY r.created_at DESC, r.id DESC`, companyID)
	if err != nil {
		return nil, err
	}
	return scanMemoryCandidates(rows)
}

// SelectMemoryRevisions returns the revisions the Phase 4 selector may consume:
// validated revisions with at least one live (non-withdrawn) source, at exactly
// companyID's audience, in exactly locale, and only in the requested sections.
// It is read-only: it inserts, updates and deletes nothing and records no
// decision. Phase 3's EligibleMemoryRevisions remains the unfiltered view its
// exit-gate tests pin.
func (d *DB) SelectMemoryRevisions(companyID int64, locale string, sections []string, limit int) ([]*MemoryCandidate, error) {
	if companyID <= 0 || locale == "" || len(sections) == 0 {
		return []*MemoryCandidate{}, nil
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.Query(memoryCandidateSelect+`
		WHERE i.company_id = $1
		  AND i.locale = $2
		  AND i.section = ANY($3)
		  AND r.status = 'validated'
		  AND EXISTS (SELECT 1 FROM report_memory_sources s
		              WHERE s.revision_id = r.id AND s.withdrawn_at IS NULL)
		ORDER BY i.section, r.id
		LIMIT $4`, companyID, locale, sections, limit)
	if err != nil {
		return nil, err
	}
	return scanMemoryCandidates(rows)
}

func scanMemoryCandidates(rows *sql.Rows) ([]*MemoryCandidate, error) {
	defer rows.Close()
	out := []*MemoryCandidate{}
	for rows.Next() {
		c := &MemoryCandidate{}
		var company, parent sql.NullInt64
		if err := rows.Scan(&c.Item.ID, &company, &c.Item.Category, &c.Item.Section,
			&c.Item.Locale, &c.Item.Pinned, &c.Item.CreatedAt,
			&c.Revision.ID, &c.Revision.ItemID, &parent, &c.Revision.RevisionNo,
			&c.Revision.Content, &c.Revision.ContentDigest, &c.Revision.Status,
			&c.Revision.AdmissionReason, &c.Revision.CreatedBy, &c.Revision.CreatedAt,
			&c.LiveSources); err != nil {
			return out, err
		}
		c.Item.CompanyID = nullInt64Ptr(company)
		c.Revision.ParentRevisionID = nullInt64Ptr(parent)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReportTaskAudience returns the task's single operator-approved company, or
// nil when scope is missing or ambiguous (zero or several companies). It
// mirrors lessonExtractCompanyID: agent/auto coverage rows never widen an
// audience. A non-numeric task id has no scope, so it is unavailable, not an
// error.
func (d *DB) ReportTaskAudience(taskID string) (*int64, error) {
	id, err := strconv.ParseInt(taskID, 10, 64)
	if err != nil {
		return nil, nil
	}
	rows, err := d.Query(`SELECT company_id FROM task_scope
		WHERE task_id=$1 AND kind='company' AND company_id IS NOT NULL AND approved_by_operator=true
		ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var companyID int64
		if err := rows.Scan(&companyID); err != nil {
			return nil, err
		}
		ids = append(ids, companyID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) != 1 {
		return nil, nil
	}
	return &ids[0], nil
}

// WithdrawMemorySource records that one source no longer supports its revision,
// in one transaction. The source row is kept and marked withdrawn, never
// deleted. When no live source remains and the revision is candidate or
// validated, the revision becomes suspended and exactly one decision is
// appended; any other status changes nothing and writes no decision. A second
// withdrawal of the same source is a no-op that keeps the first timestamp and
// decision. It returns the revision and whether this call suspended it.
func (d *DB) WithdrawMemorySource(id int64, reason, actor string) (revisionID int64, suspended bool, err error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return 0, false, errors.New("reporting memory: withdrawal reason must not be empty")
	}

	tx, err := d.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to do if the commit succeeded

	var withdrawn sql.NullTime
	err = tx.QueryRow(`SELECT revision_id, withdrawn_at FROM report_memory_sources
		WHERE id=$1 FOR UPDATE`, id).Scan(&revisionID, &withdrawn)
	if err == sql.ErrNoRows {
		return 0, false, fmt.Errorf("reporting memory: source %d: %w", id, sql.ErrNoRows)
	}
	if err != nil {
		return 0, false, err
	}

	// A retraction happens once: a second call leaves the first timestamp,
	// reason and decision untouched.
	if withdrawn.Valid {
		return revisionID, false, tx.Commit()
	}

	if _, err := tx.Exec(`UPDATE report_memory_sources
		SET withdrawn_at=now(), withdrawal_reason=$2
		WHERE id=$1 AND withdrawn_at IS NULL`, id, reason); err != nil {
		return 0, false, err
	}

	var live int
	if err := tx.QueryRow(`SELECT count(*) FROM report_memory_sources
		WHERE revision_id=$1 AND withdrawn_at IS NULL`, revisionID).Scan(&live); err != nil {
		return 0, false, err
	}
	if live > 0 {
		return revisionID, false, tx.Commit()
	}

	var status, digest string
	err = tx.QueryRow(`SELECT status, content_digest FROM report_memory_revisions
		WHERE id=$1 FOR UPDATE`, revisionID).Scan(&status, &digest)
	if err == sql.ErrNoRows {
		return 0, false, fmt.Errorf("reporting memory: revision %d: %w", revisionID, sql.ErrNoRows)
	}
	if err != nil {
		return 0, false, err
	}

	if status == MemoryStatusCandidate || status == MemoryStatusValidated {
		if _, err := tx.Exec(`UPDATE report_memory_revisions SET status=$2 WHERE id=$1`,
			revisionID, MemoryStatusSuspended); err != nil {
			return 0, false, err
		}
		// Content identity does not change, so both digests record the content
		// that was suspended.
		if err := insertReportDecisionTx(tx, ReportDecision{
			SubjectKind:  MemoryDecisionSubjectRevision,
			SubjectID:    revisionID,
			Actor:        actor,
			Action:       MemoryDecisionSuspend,
			Reason:       reason,
			BeforeDigest: digest,
			AfterDigest:  digest,
		}); err != nil {
			return 0, false, err
		}
		suspended = true
	}

	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return revisionID, suspended, nil
}

// ArchiveMemoryRevision archives one revision in one transaction. Archival is
// reversible history: the revision row, its sources, its lineage and its
// decisions all stay, and a decision records why. A pinned item is refused with
// ErrMemoryPinned and nothing changes; an already-archived revision is a no-op
// that writes no second decision. Only candidate, validated, quarantined,
// rejected and suspended revisions may be archived.
func (d *DB) ArchiveMemoryRevision(id int64, reason, actor string) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to do if the commit succeeded

	var status, digest string
	var itemID int64
	err = tx.QueryRow(`SELECT status, content_digest, item_id FROM report_memory_revisions
		WHERE id=$1 FOR UPDATE`, id).Scan(&status, &digest, &itemID)
	if err == sql.ErrNoRows {
		return fmt.Errorf("reporting memory: revision %d: %w", id, sql.ErrNoRows)
	}
	if err != nil {
		return err
	}

	var pinned bool
	if err := tx.QueryRow(`SELECT pinned FROM report_memory_items
		WHERE id=$1 FOR UPDATE`, itemID).Scan(&pinned); err != nil {
		return err
	}
	if pinned {
		return ErrMemoryPinned
	}
	if status == MemoryStatusArchived {
		return tx.Commit()
	}
	switch status {
	case MemoryStatusCandidate, MemoryStatusValidated, MemoryStatusQuarantined,
		MemoryStatusRejected, MemoryStatusSuspended:
	default:
		return fmt.Errorf("reporting memory: cannot archive revision %d in status %q", id, status)
	}

	if _, err := tx.Exec(`UPDATE report_memory_revisions SET status=$2 WHERE id=$1`,
		id, MemoryStatusArchived); err != nil {
		return err
	}
	// Archival does not change the content, so both digests record what was
	// archived.
	if err := insertReportDecisionTx(tx, ReportDecision{
		SubjectKind:  MemoryDecisionSubjectRevision,
		SubjectID:    id,
		Actor:        actor,
		Action:       MemoryDecisionArchive,
		Reason:       reason,
		BeforeDigest: digest,
		AfterDigest:  digest,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// ArchivalCandidates is a read-only recommendation. It returns unpinned,
// non-archived revisions that no longer have a live source, plus candidates
// older than olderThan. It never archives anything by itself.
func (d *DB) ArchivalCandidates(olderThan time.Time) ([]*MemoryRevision, error) {
	rows, err := d.Query(`SELECT r.id, r.item_id, r.parent_revision_id, r.revision_no, r.content, r.content_digest,
		r.status, r.admission_reason, r.created_by, r.created_at
		FROM report_memory_revisions r
		JOIN report_memory_items i ON i.id = r.item_id
		WHERE i.pinned = false
		  AND r.status <> 'archived'
		  AND (NOT EXISTS (SELECT 1 FROM report_memory_sources s
		                    WHERE s.revision_id = r.id AND s.withdrawn_at IS NULL)
		       OR (r.status = 'candidate' AND r.created_at < $1))
		ORDER BY r.created_at, r.id`, olderThan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*MemoryRevision{}
	for rows.Next() {
		r, err := scanMemoryRevision(rows)
		if err != nil {
			return out, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListReportDecisions returns one subject's decisions oldest first. Decisions
// are append-only; this never mutates them.
func (d *DB) ListReportDecisions(subjectKind string, subjectID int64) ([]*ReportDecision, error) {
	rows, err := d.Query(`SELECT id, subject_kind, subject_id, actor, action, reason,
		before_digest, after_digest, created_at
		FROM report_decisions WHERE subject_kind=$1 AND subject_id=$2
		ORDER BY created_at, id`, subjectKind, subjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ReportDecision{}
	for rows.Next() {
		var dec ReportDecision
		if err := rows.Scan(&dec.ID, &dec.SubjectKind, &dec.SubjectID, &dec.Actor, &dec.Action,
			&dec.Reason, &dec.BeforeDigest, &dec.AfterDigest, &dec.CreatedAt); err != nil {
			return out, err
		}
		out = append(out, &dec)
	}
	return out, rows.Err()
}

// insertReportDecisionTx appends one decision inside an existing transaction.
func insertReportDecisionTx(tx *sql.Tx, dec ReportDecision) error {
	_, err := tx.Exec(`INSERT INTO report_decisions
		(subject_kind, subject_id, actor, action, reason, before_digest, after_digest)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		dec.SubjectKind, dec.SubjectID, dec.Actor, dec.Action, dec.Reason,
		dec.BeforeDigest, dec.AfterDigest)
	return err
}

func nullInt64Ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}
