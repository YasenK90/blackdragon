package db

// Candidate reporting memory (migration 0040): durable items, immutable
// revisions and their sources. Phase 3 records candidates only — there is no
// status or column that activates a revision, and the report renderer reads
// none of these tables.

import (
	"database/sql"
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

func nullInt64Ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}
