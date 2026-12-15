package db

// Structured human feedback about one generated report (migration 0039).
// Append-only: a reviewer who changes their mind writes another row. Nothing
// in the report renderer reads this table — feedback is a record about a
// report, never an input to one.

import (
	"time"
)

// Feedback categories: the dimensions §8 of the reporting-learning plan names.
const (
	FeedbackCategoryAccuracy     = "accuracy"
	FeedbackCategoryClarity      = "clarity"
	FeedbackCategoryCompleteness = "completeness"
	FeedbackCategoryEvidence     = "evidence"
	FeedbackCategoryRemediation  = "remediation"
	FeedbackCategoryPresentation = "presentation"
	FeedbackCategoryCompliance   = "compliance"
	FeedbackCategorySensitive    = "sensitive_data"
)

// FeedbackSources: a human typing in the UI, or an operator importing records.
const (
	FeedbackSourceHuman  = "human"
	FeedbackSourceImport = "import"
)

var feedbackCategories = map[string]bool{
	FeedbackCategoryAccuracy:     true,
	FeedbackCategoryClarity:      true,
	FeedbackCategoryCompleteness: true,
	FeedbackCategoryEvidence:     true,
	FeedbackCategoryRemediation:  true,
	FeedbackCategoryPresentation: true,
	FeedbackCategoryCompliance:   true,
	FeedbackCategorySensitive:    true,
}

var feedbackVerdicts = map[string]bool{
	"correct": true, "incorrect": true, "uncertain": true,
	"pass": true, "fail": true, "unknown": true,
	"present": true, "absent": true,
	"1": true, "2": true, "3": true, "4": true, "5": true,
}

var feedbackSources = map[string]bool{FeedbackSourceHuman: true, FeedbackSourceImport: true}

// ValidFeedbackCategory reports whether c is a known feedback dimension.
func ValidFeedbackCategory(c string) bool { return feedbackCategories[c] }

// ValidFeedbackVerdict reports whether v is a known verdict or rating.
func ValidFeedbackVerdict(v string) bool { return feedbackVerdicts[v] }

// ValidFeedbackSource reports whether s is a known feedback origin.
func ValidFeedbackSource(s string) bool { return feedbackSources[s] }

// ValidFeedbackCategoryFor reports whether v is a legal verdict for category c,
// keeping the category families apart (a 1-5 rating is not a compliance pass).
func ValidFeedbackCategoryFor(c, v string) bool {
	switch c {
	case FeedbackCategoryCompliance:
		return v == "pass" || v == "fail" || v == "unknown"
	case FeedbackCategorySensitive:
		return v == "present" || v == "absent" || v == "unknown"
	case FeedbackCategoryAccuracy:
		return v == "correct" || v == "incorrect" || v == "uncertain"
	case FeedbackCategoryClarity, FeedbackCategoryCompleteness, FeedbackCategoryEvidence,
		FeedbackCategoryRemediation, FeedbackCategoryPresentation:
		return v == "1" || v == "2" || v == "3" || v == "4" || v == "5"
	}
	return false
}

// ReportFeedback is one reviewer's assessment of one report.
type ReportFeedback struct {
	ID            int64
	SnapshotID    int64
	TaskID        string
	Reviewer      string
	Source        string
	Category      string
	Verdict       string
	Reason        string
	Correction    string
	RedactedCount int
	CreatedAt     time.Time
}

// SaveReportFeedback appends one feedback row, returning its id. The database
// enforces the vocabularies and the NOT NULL snapshot link as well.
func (d *DB) SaveReportFeedback(f ReportFeedback) (int64, error) {
	var id int64
	err := d.QueryRow(`INSERT INTO report_feedback
		(snapshot_id, task_id, reviewer, source, category, verdict, reason, correction, redacted_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		f.SnapshotID, f.TaskID, f.Reviewer, f.Source, f.Category, f.Verdict, f.Reason, f.Correction, f.RedactedCount).Scan(&id)
	return id, err
}

// ListReportFeedback returns one snapshot's feedback, newest first.
func (d *DB) ListReportFeedback(snapshotID int64) ([]*ReportFeedback, error) {
	return d.queryFeedback(`SELECT id, snapshot_id, task_id, reviewer, source, category, verdict, reason, correction, redacted_count, created_at
		FROM report_feedback WHERE snapshot_id=$1 ORDER BY created_at DESC, id DESC`, snapshotID)
}

// ListTaskReportFeedback returns all feedback recorded for one task, newest
// first, across every snapshot of that task.
func (d *DB) ListTaskReportFeedback(taskID string) ([]*ReportFeedback, error) {
	return d.queryFeedback(`SELECT id, snapshot_id, task_id, reviewer, source, category, verdict, reason, correction, redacted_count, created_at
		FROM report_feedback WHERE task_id=$1 ORDER BY created_at DESC, id DESC`, taskID)
}

func (d *DB) queryFeedback(query string, arg any) ([]*ReportFeedback, error) {
	rows, err := d.Query(query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ReportFeedback{}
	for rows.Next() {
		f := &ReportFeedback{}
		if err := rows.Scan(&f.ID, &f.SnapshotID, &f.TaskID, &f.Reviewer, &f.Source, &f.Category,
			&f.Verdict, &f.Reason, &f.Correction, &f.RedactedCount, &f.CreatedAt); err != nil {
			return out, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
