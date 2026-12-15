package db

import (
	"testing"
)

// cleanupTaskFeedback purges a test task's feedback now and at teardown.
func cleanupTaskFeedback(t *testing.T, d *DB, taskID string) {
	t.Helper()
	if _, err := d.Exec(`DELETE FROM report_feedback WHERE task_id=$1`, taskID); err != nil {
		t.Fatalf("purge feedback for %s: %v", taskID, err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_feedback WHERE task_id=$1`, taskID) })
}

func saveTestFeedback(t *testing.T, d *DB, f ReportFeedback) int64 {
	t.Helper()
	id, err := d.SaveReportFeedback(f)
	if err != nil {
		t.Fatalf("SaveReportFeedback: %v", err)
	}
	return id
}

// The migration creates the table with every column the store writes.
func TestReportFeedbackSchemaExists(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	var exists bool
	if err := d.QueryRow(`SELECT to_regclass('report_feedback') IS NOT NULL`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("report_feedback missing after migrations")
	}
	for _, col := range []string{"id", "snapshot_id", "task_id", "reviewer", "source", "category", "verdict", "reason", "correction", "redacted_count", "created_at"} {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM information_schema.columns WHERE table_name='report_feedback' AND column_name=$1`, col).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("report_feedback.%s missing", col)
		}
	}
}

// A feedback row round-trips, and its snapshot link is NOT NULL: a correction
// that cannot name the snapshot it is about is refused by the database.
func TestReportFeedbackRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "feedback-roundtrip-task"
	cleanupTaskFeedback(t, d, taskID)
	cleanupTaskSnapshots(t, d, taskID)

	snap := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-fb", Bundle: []byte(`{}`), Locale: "en-US"})
	id := saveTestFeedback(t, d, ReportFeedback{
		SnapshotID:    snap,
		TaskID:        taskID,
		Reviewer:      "owner-7",
		Source:        "human",
		Category:      FeedbackCategoryClarity,
		Verdict:       "2",
		Reason:        "executive summary is buried",
		Correction:    "lead with impact",
		RedactedCount: 1,
	})
	list, err := d.ListReportFeedback(snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("feedback rows = %d, want 1", len(list))
	}
	f := list[0]
	if f.ID != id || f.Reviewer != "owner-7" || f.Category != FeedbackCategoryClarity || f.Verdict != "2" {
		t.Fatalf("feedback = %+v", f)
	}
	if f.RedactedCount != 1 || f.Correction != "lead with impact" {
		t.Fatalf("redaction/correction not stored: %+v", f)
	}

	// Appendix-only: a row without a snapshot id is refused.
	if _, err := d.Exec(`INSERT INTO report_feedback (snapshot_id, task_id, reviewer, source, category, verdict)
		VALUES (NULL, $1, 'x', 'human', 'clarity', '1')`, taskID); err == nil {
		t.Fatal("a feedback row with NULL snapshot_id was accepted")
	}
}

// The vocabularies are enforced by the database, not only by Go: an unknown
// category or verdict cannot be stored even by a direct write.
func TestReportFeedbackVocabularyIsEnforced(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "feedback-vocab-task"
	cleanupTaskFeedback(t, d, taskID)
	cleanupTaskSnapshots(t, d, taskID)
	snap := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-vocab", Bundle: []byte(`{}`)})

	for _, tc := range []struct {
		name, category, verdict string
	}{
		{"unknown category", "vibes", "correct"},
		{"unknown verdict", "accuracy", "great"},
		{"unknown source", "accuracy", "correct"},
	} {
		src := "human"
		if tc.name == "unknown source" {
			src = "robot"
		}
		_, err := d.Exec(`INSERT INTO report_feedback (snapshot_id, task_id, reviewer, source, category, verdict)
			VALUES ($1, $2, 'r', $3, $4, $5)`, snap, taskID, src, tc.category, tc.verdict)
		if err == nil {
			t.Errorf("%s: accepted by the database", tc.name)
		}
	}
}

// Feedback is append-only: saving twice is two records, and there is no update
// path. Deleting the snapshot removes its feedback (it is meaningless alone).
func TestReportFeedbackAppendOnlyAndCascade(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "feedback-cascade-task"
	cleanupTaskFeedback(t, d, taskID)
	cleanupTaskSnapshots(t, d, taskID)

	snap := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-cas", Bundle: []byte(`{}`)})
	base := ReportFeedback{SnapshotID: snap, TaskID: taskID, Reviewer: "r", Source: "human", Category: FeedbackCategoryAccuracy, Verdict: "correct"}
	a := saveTestFeedback(t, d, base)
	b := saveTestFeedback(t, d, base)
	if a == b {
		t.Fatal("saving twice returned the same row; feedback must be append-only")
	}
	if l, _ := d.ListReportFeedback(snap); len(l) != 2 {
		t.Fatalf("feedback rows = %d, want 2", len(l))
	}

	// Deleting the snapshot cascades.
	if _, err := d.Exec(`DELETE FROM report_snapshots WHERE id=$1`, snap); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM report_feedback WHERE snapshot_id=$1`, snap).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("feedback survived its snapshot: %d rows", n)
	}
}

// The category→verdict families are enforced in Go as they are in the DB, so a
// caller is rejected before it reaches the database: a 1-5 rating is not a
// compliance pass, and an accuracy verdict is not a rating.
func TestFeedbackCategoryVerdictFamilies(t *testing.T) {
	cases := []struct {
		category, verdict string
		want              bool
	}{
		{FeedbackCategoryAccuracy, "incorrect", true},
		{FeedbackCategoryAccuracy, "3", false},
		{FeedbackCategoryClarity, "4", true},
		{FeedbackCategoryClarity, "correct", false},
		{FeedbackCategoryCompliance, "fail", true},
		{FeedbackCategoryCompliance, "5", false},
		{FeedbackCategorySensitive, "present", true},
		{FeedbackCategorySensitive, "pass", false},
		{"vibes", "correct", false},
	}
	for _, c := range cases {
		if got := ValidFeedbackCategoryFor(c.category, c.verdict); got != c.want {
			t.Errorf("ValidFeedbackCategoryFor(%q,%q) = %v, want %v", c.category, c.verdict, got, c.want)
		}
	}
	if ValidFeedbackCategory("vibes") || ValidFeedbackVerdict("great") || ValidFeedbackSource("robot") {
		t.Fatal("unknown vocabulary accepted")
	}
}
