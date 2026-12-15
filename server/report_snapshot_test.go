package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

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
// never panic or log a failure into a generation that otherwise succeeded. The
// mode is enabled so the call actually reaches the nil-store branch.
func TestSaveReportSnapshotNilStoreIsNoop(t *testing.T) {
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "observe")
	saveReportSnapshot(nil, &db.Report{ID: 1}, "t", &report.Bundle{SchemaVersion: 1})
}

// Off mode writes nothing; an enabled mode writes exactly one snapshot. This is
// the switch's whole effect in Phases 0-1.
func TestSaveReportSnapshotHonoursMode(t *testing.T) {
	for mode, want := range map[string]int{"": 0, "off": 0, "bogus": 0, "observe": 1, "shadow": 1, "approved": 1} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("BLACKDRAGON_REPORT_LEARNING", mode)
			f := &fakeSnapshotStore{}
			saveReportSnapshot(f, &db.Report{ID: 3}, "task-mode", &report.Bundle{SchemaVersion: 1, Locale: "en-US"})
			if f.calls != want {
				t.Fatalf("mode %q wrote %d snapshots, want %d", mode, f.calls, want)
			}
		})
	}
}

// The stored row must be enough to reproduce the digest later: unmarshalling
// the bundle JSON that was written and hashing it again must yield the stored
// digest. Without this, a snapshot identifies nothing.
func TestStoredSnapshotReproducesDigest(t *testing.T) {
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "observe")
	f := &fakeSnapshotStore{}
	b := &report.Bundle{
		SchemaVersion:     1,
		Locale:            "zh-CN",
		TemplateDigests:   map[string]string{"skeleton/zh-CN/tools.json": "abc", "skeleton/zh-CN/standards.json": "def"},
		FallbackDecisions: []report.FallbackDecision{{File: "prompts/vuln-narrative.tmpl", Source: "builtin", Reason: "missing"}},
		MemoryRevisionIDs: []int64{9, 3},
		ModelConfigID:     "profile-4",
	}
	saveReportSnapshot(f, &db.Report{ID: 1}, "t", b)
	if len(f.saved) != 1 {
		t.Fatalf("saved %d", len(f.saved))
	}
	var loaded report.Bundle
	if err := json.Unmarshal(f.saved[0].Bundle, &loaded); err != nil {
		t.Fatalf("stored bundle is not loadable: %v", err)
	}
	if got := loaded.Digest(); got != f.saved[0].BundleDigest {
		t.Fatalf("recomputed digest %q != stored %q", got, f.saved[0].BundleDigest)
	}
}

// A typed nil *db.DB passed through the interface must not panic: the
// interface value is non-nil, so a plain `store == nil` check would let the
// call through to a method on a nil pointer.
func TestSaveReportSnapshotTypedNilStoreIsNoop(t *testing.T) {
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "observe")
	var pg *db.DB
	saveReportSnapshot(pg, &db.Report{ID: 1}, "t", &report.Bundle{SchemaVersion: 1})
}

// A snapshot with no task identity must be refused: (task_id, bundle_digest) is
// the uniqueness key, so an empty task id would let two different tasks with
// identical inputs collapse into one row.
func TestRecordReportSnapshotRequiresTaskID(t *testing.T) {
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "observe")
	f := &fakeSnapshotStore{}
	err := recordReportSnapshot(f, &db.Report{ID: 1}, "", &report.Bundle{SchemaVersion: 1}, "")
	if err == nil {
		t.Fatal("empty task id was accepted")
	}
	if f.calls != 0 {
		t.Fatalf("store called %d times with an empty task id, want 0", f.calls)
	}
}

// Reproduction means hashing the STORED BYTES and comparing, not reloading and
// re-canonicalizing. The stored bytes must therefore be exactly what the digest
// covers.
func TestStoredSnapshotBytesHashToDigest(t *testing.T) {
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "observe")
	f := &fakeSnapshotStore{}
	b := &report.Bundle{
		SchemaVersion:     1,
		Locale:            "en-US",
		TemplateDigests:   map[string]string{"b": "2", "a": "1"},
		FallbackDecisions: []report.FallbackDecision{{File: "skeleton/en-US/tools.json"}, {File: "prompts/vuln-narrative.tmpl"}},
		FindingIDs:        []int64{5, 4},
	}
	saveReportSnapshot(f, &db.Report{ID: 1}, "t", b)
	if len(f.saved) != 1 {
		t.Fatalf("saved %d", len(f.saved))
	}
	sum := sha256.Sum256(f.saved[0].Bundle)
	if got := hex.EncodeToString(sum[:]); got != f.saved[0].BundleDigest {
		t.Fatalf("sha256(stored bytes) = %s, stored digest = %s\nstored: %s", got, f.saved[0].BundleDigest, f.saved[0].Bundle)
	}
}
