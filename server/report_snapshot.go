package server

// Reporting snapshots, Phase 1: record WHICH inputs produced a generated
// report. The recorder runs after the artifact is written and is best-effort —
// a snapshot failure is logged, never allowed to discard a report that already
// rendered. Nothing here changes report content.

import (
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

// reportSnapshotStore is the narrow db surface this feature writes through.
// *db.DB satisfies it; the interface exists so the recorder is testable and so
// a future change cannot quietly reach around the snapshot table.
type reportSnapshotStore interface {
	SaveReportSnapshot(db.ReportSnapshot) (int64, error)
}

// recordReportSnapshot stores the resolved bundle for one generation.
//
//   - A nil bundle writes nothing: there is no input set to record.
//   - An empty task id is refused: (task_id, bundle_digest) is the uniqueness
//     key, so two tasks with identical inputs would otherwise collapse into one
//     snapshot and one of them would lose its input record.
//   - A nil report row (the report-list write failed) still records the inputs
//     with a NULL link, because the digest is useful even without the artifact.
//   - An error is returned for the caller to log; callers must not treat it as
//     a generation failure.
func recordReportSnapshot(store reportSnapshotStore, rep *db.Report, taskID string, b *report.Bundle, appRevision string) error {
	if b == nil || snapshotStoreAbsent(store) {
		return nil
	}
	if strings.TrimSpace(taskID) == "" {
		return errors.New("report snapshot needs a task id")
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	var reportID *int64
	if rep != nil {
		id := rep.ID
		reportID = &id
	}
	_, err = store.SaveReportSnapshot(db.ReportSnapshot{
		TaskID:       taskID,
		ReportID:     reportID,
		BundleDigest: b.Digest(),
		Bundle:       raw,
		Locale:       b.Locale,
		AppRevision:  appRevision,
	})
	return err
}

// snapshotStoreAbsent reports whether store cannot accept a write. A nil
// interface and a typed-nil *db.DB are both absent: the latter compares
// non-nil against nil, so without this check the call would reach a method on
// a nil pointer and panic inside a job that had already succeeded.
func snapshotStoreAbsent(store reportSnapshotStore) bool {
	if store == nil {
		return true
	}
	if pg, ok := store.(*db.DB); ok && pg == nil {
		return true
	}
	return false
}

// saveReportSnapshot is the job-path wrapper: it records the snapshot when the
// configured mode records at all, and logs a failure instead of returning it,
// because at that point the artifact is already on disk. In "off" mode (the
// default) nothing is written.
func saveReportSnapshot(store reportSnapshotStore, rep *db.Report, taskID string, b *report.Bundle) {
	if !reportLearningRecordsSnapshot(reportLearningMode()) {
		return
	}
	if err := recordReportSnapshot(store, rep, taskID, b, BuildVersion); err != nil {
		log.Printf("[report] snapshot for task %s not recorded: %v", taskID, err)
	}
}
