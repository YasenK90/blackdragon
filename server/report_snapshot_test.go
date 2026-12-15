package server

import (
	"errors"
	"testing"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

// snapshottablePg is the part of the report store the snapshot recorder needs.
// Declaring it here keeps the recorder testable without a live database and
// states the narrow surface this feature is allowed to touch.
type snapshottablePg interface {
	SaveReportSnapshot(db.ReportSnapshot) (int64, error)
}

// A generation that produced a report records exactly one snapshot, and the
// digest it stores is the bundle's own digest.
func TestRecordReportSnapshotStoresBundleDigest(t *testing.T) {
	f := &fakeSnapshotStore{}
	b := &report.Bundle{SchemaVersion: 1, Locale: "en-US"}
	err := recordReportSnapshot(f, &db.Report{ID: 7}, "task-1", b, "rev-9")
	if err != nil {
		t.Fatalf("recordReportSnapshot: %v", err)
	}
	if len(f.saved) != 1 {
		t.Fatalf("saved %d snapshots, want 1", len(f.saved))
	}
	s := f.saved[0]
	if s.BundleDigest != b.Digest() {
		t.Fatalf("stored digest = %q, want %q", s.BundleDigest, b.Digest())
	}
	if s.ReportID == nil || *s.ReportID != 7 {
		t.Fatalf("report_id = %v, want 7", s.ReportID)
	}
	if s.TaskID != "task-1" || s.Locale != "en-US" || s.AppRevision != "rev-9" {
		t.Fatalf("snapshot = %+v", s)
	}
	if len(s.Bundle) == 0 {
		t.Fatal("stored no bundle JSON")
	}
}

// A snapshot write failure is reported to the caller but must never be the
// reason a generated report is discarded — the artifact already succeeded.
func TestRecordReportSnapshotFailureIsNotFatal(t *testing.T) {
	f := &fakeSnapshotStore{err: errors.New("boom")}
	if err := recordReportSnapshot(f, &db.Report{ID: 7}, "t", &report.Bundle{}, ""); err == nil {
		t.Fatal("expected the write error to be returned for logging")
	}
	if f.calls != 1 {
		t.Fatalf("store called %d times, want 1", f.calls)
	}
}

// A nil bundle (resolution did not happen, e.g. a feature-disabled path) writes
// nothing: a snapshot with no digest would be a record of nothing.
func TestRecordReportSnapshotSkipsNilBundle(t *testing.T) {
	f := &fakeSnapshotStore{}
	if err := recordReportSnapshot(f, &db.Report{ID: 7}, "t", nil, ""); err != nil {
		t.Fatalf("nil bundle returned error: %v", err)
	}
	if f.calls != 0 {
		t.Fatalf("store called %d times for a nil bundle, want 0", f.calls)
	}
}

// A nil report row (report-list persistence failed) still records the inputs
// with a NULL report link, so the digest is not lost.
func TestRecordReportSnapshotWithoutReportRow(t *testing.T) {
	f := &fakeSnapshotStore{}
	if err := recordReportSnapshot(f, nil, "t", &report.Bundle{SchemaVersion: 1}, ""); err != nil {
		t.Fatal(err)
	}
	if len(f.saved) != 1 || f.saved[0].ReportID != nil {
		t.Fatalf("saved = %+v", f.saved)
	}
}

type fakeSnapshotStore struct {
	saved []db.ReportSnapshot
	calls int
	err   error
}

func (f *fakeSnapshotStore) SaveReportSnapshot(s db.ReportSnapshot) (int64, error) {
	f.calls++
	if f.err != nil {
		return 0, f.err
	}
	f.saved = append(f.saved, s)
	return int64(len(f.saved)), nil
}

// The job-path wrapper must tolerate a nil store (a server without a DB) and
// never panic or log a failure into a generation that otherwise succeeded.
func TestSaveReportSnapshotNilStoreIsNoop(t *testing.T) {
	saveReportSnapshot(nil, &db.Report{ID: 1}, "t", &report.Bundle{SchemaVersion: 1})
}
