package db

import (
	"encoding/json"
	"reflect"
	"testing"
)

// saveTestSnapshot is a helper: record one snapshot and fail on error.
func saveTestSnapshot(t *testing.T, d *DB, snap ReportSnapshot) int64 {
	t.Helper()
	id, err := d.SaveReportSnapshot(snap)
	if err != nil {
		t.Fatalf("SaveReportSnapshot: %v", err)
	}
	return id
}

// cleanupTaskSnapshots purges a test task's snapshot rows now and again at
// teardown: rows left by an interrupted earlier run must not change what this
// run counts.
func cleanupTaskSnapshots(t *testing.T, d *DB, taskID string) {
	t.Helper()
	if _, err := d.Exec(`DELETE FROM report_snapshots WHERE task_id=$1`, taskID); err != nil {
		t.Fatalf("purge snapshots for %s: %v", taskID, err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_snapshots WHERE task_id=$1`, taskID) })
}

// cleanupRow registers removal of one row by id from table.
func cleanupRow(t *testing.T, d *DB, table string, id int64) {
	t.Helper()
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM `+table+` WHERE id=$1`, id) })
}

// The migration must create both tables with the columns the store writes.
func TestReportSnapshotSchemaExists(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	for _, table := range []string{"report_snapshots", "report_decisions"} {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatalf("table %s missing after migrations", table)
		}
	}
	wantCols := map[string][]string{
		"report_snapshots": {"id", "task_id", "report_id", "bundle_digest", "bundle", "locale", "app_revision", "created_at"},
		"report_decisions": {"id", "subject_kind", "subject_id", "actor", "action", "reason", "before_digest", "after_digest", "created_at"},
	}
	for table, cols := range wantCols {
		for _, col := range cols {
			var n int
			if err := d.QueryRow(`SELECT count(*) FROM information_schema.columns WHERE table_name=$1 AND column_name=$2`, table, col).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 1 {
				t.Errorf("%s.%s missing", table, col)
			}
		}
	}
}

// A snapshot round-trips: the bundle JSON is returned unchanged and the digest
// is what was written.
func TestReportSnapshotRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "snapshot-roundtrip-task"
	cleanupTaskSnapshots(t, d, taskID)

	repoID, err := d.AddReport(taskID, "desc", "f.md", "/tmp/f.md", 10, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM reports WHERE id=$1`, repoID) })

	got := saveTestSnapshot(t, d, ReportSnapshot{
		TaskID:       taskID,
		ReportID:     &repoID,
		BundleDigest: "sha-abc",
		Bundle:       []byte(`{"schema_version":1,"locale":"en-US"}`),
		Locale:       "en-US",
		AppRevision:  "rev-1",
	})
	cleanupRow(t, d, "report_snapshots", got)

	s, err := d.GetReportSnapshot(got)
	if err != nil {
		t.Fatal(err)
	}
	if s == nil {
		t.Fatal("GetReportSnapshot returned nil for a saved snapshot")
	}
	if s.TaskID != taskID || s.BundleDigest != "sha-abc" || s.Locale != "en-US" || s.AppRevision != "rev-1" {
		t.Fatalf("snapshot = %+v", s)
	}
	if s.ReportID == nil || *s.ReportID != repoID {
		t.Fatalf("report_id = %v, want %d", s.ReportID, repoID)
	}
	var bundleJSON, wantBundle map[string]any
	if err := json.Unmarshal(s.Bundle, &bundleJSON); err != nil {
		t.Fatalf("bundle is not JSON: %v (%s)", err, s.Bundle)
	}
	if err := json.Unmarshal([]byte(`{"schema_version":1,"locale":"en-US"}`), &wantBundle); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bundleJSON, wantBundle) {
		t.Fatalf("bundle jsonb = %s, want %v", s.Bundle, wantBundle)
	}
}

// Saving the same (task, digest) twice keeps one row and updates it to the
// newest report — a regeneration with the same inputs must not accumulate rows.
func TestReportSnapshotIsIdempotentPerTaskDigest(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "snapshot-idempotent-task"
	cleanupTaskSnapshots(t, d, taskID)

	first := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-1", Bundle: []byte(`{}`), Locale: "zh-CN"})
	second := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-1", Bundle: []byte(`{}`), Locale: "zh-CN"})
	if first != second {
		t.Fatalf("same task+digest produced two rows: %d and %d", first, second)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM report_snapshots WHERE task_id=$1`, taskID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("snapshot rows = %d, want 1", n)
	}

	// A different digest for the same task is a different snapshot.
	third := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-2", Bundle: []byte(`{}`), Locale: "zh-CN"})
	if third == first {
		t.Fatal("different digest reused the previous row")
	}
	list, err := d.ListReportSnapshots(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("ListReportSnapshots returned %d, want 2", len(list))
	}
}

// Deleting the generated-report row keeps the snapshot and nulls the link — the
// record of inputs outlives the artifact file.
func TestReportSnapshotSurvivesReportDelete(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "snapshot-survivor-task"
	cleanupTaskSnapshots(t, d, taskID)

	repoID, err := d.AddReport(taskID, "desc", "f.md", "/tmp/f.md", 10, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	id := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, ReportID: &repoID, BundleDigest: "sha-x", Bundle: []byte(`{}`)})

	if err := d.DeleteReport(repoID); err != nil {
		t.Fatal(err)
	}
	s, err := d.GetReportSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if s == nil {
		t.Fatal("snapshot disappeared with its report")
	}
	if s.ReportID != nil {
		t.Fatalf("report_id = %v after the report was deleted, want NULL", *s.ReportID)
	}
}

// A decision records before/after digests and the actor; it is append-only.
func TestReportDecisionRecorded(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	const actor = "test-owner"
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_decisions WHERE actor=$1`, actor) })

	id, err := d.RecordReportDecision(ReportDecision{
		SubjectKind: "report_snapshot", SubjectID: 42, Actor: actor,
		Action: "record", Reason: "phase 1", BeforeDigest: "", AfterDigest: "sha-new",
	})
	if err != nil {
		t.Fatalf("RecordReportDecision: %v", err)
	}

	var action, after string
	if err := d.QueryRow(`SELECT action, after_digest FROM report_decisions WHERE id=$1`, id).Scan(&action, &after); err != nil {
		t.Fatal(err)
	}
	if action != "record" || after != "sha-new" {
		t.Fatalf("decision = %q %q", action, after)
	}
}

// Two materially different reports for one task must not collapse into a single
// snapshot row: the uniqueness key includes the digest, so different findings /
// model configs stay separate records.
func TestReportSnapshotDistinguishesDifferentInputs(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "snapshot-distinct-task"
	cleanupTaskSnapshots(t, d, taskID)

	a := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-findings-12", Bundle: []byte(`{"finding_ids":[1,2]}`)})
	b := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-findings-3", Bundle: []byte(`{"finding_ids":[3]}`)})
	if a == b {
		t.Fatalf("different input sets shared row %d", a)
	}
	list, err := d.ListReportSnapshots(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("snapshots = %d, want 2 distinct rows", len(list))
	}
}

// A regeneration with the same inputs describes the newest generation: the row
// keeps one identity but its metadata moves forward with the linked artifact.
func TestReportSnapshotUpsertRefreshesMetadata(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	taskID := "snapshot-refresh-task"
	cleanupTaskSnapshots(t, d, taskID)

	id := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-r", Bundle: []byte(`{}`), Locale: "zh-CN", AppRevision: "rev-old"})
	same := saveTestSnapshot(t, d, ReportSnapshot{TaskID: taskID, BundleDigest: "sha-r", Bundle: []byte(`{}`), Locale: "en-US", AppRevision: "rev-new"})
	if id != same {
		t.Fatalf("same inputs created a second row: %d, %d", id, same)
	}
	s, err := d.GetReportSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if s.Locale != "en-US" || s.AppRevision != "rev-new" {
		t.Fatalf("row metadata = %q/%q, want the newest generation's en-US/rev-new", s.Locale, s.AppRevision)
	}
}
