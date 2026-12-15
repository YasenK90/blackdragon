package reportlearning

import (
	"errors"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
)

// cleanupMemoryDecisions removes the decision rows written for one revision.
// Decisions have no foreign key to memory rows, so item cleanup does not reach
// them.
func cleanupMemoryDecisions(t *testing.T, d *db.DB, revisionID int64) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM report_decisions WHERE subject_kind=$1 AND subject_id=$2`,
			db.MemoryDecisionSubjectRevision, revisionID); err != nil {
			t.Errorf("cleanup decisions for revision %d: %v", revisionID, err)
		}
	})
}

func memoryRevisionStatus(t *testing.T, d *db.DB, revisionID int64) string {
	t.Helper()
	var status string
	if err := d.QueryRow(`SELECT status FROM report_memory_revisions WHERE id=$1`, revisionID).Scan(&status); err != nil {
		t.Fatalf("revision %d status: %v", revisionID, err)
	}
	return status
}

// TestServiceWithdrawalRemovesEligibility reflects a validated candidate, then
// withdraws its only source through the Service: eligibility is gone, one
// decision records the suspension, and the read-only recommendation sees it
// without writing anything.
func TestServiceWithdrawalRemovesEligibility(t *testing.T) {
	d := openReportLearningDB(t)
	fx := newReportLearningTask(t, d, 1)
	company := fx.companyIDs[0]

	snap := saveReportLearningSnapshot(t, d, fx.taskID, "en")
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryClarity, "2",
		"Use a shorter executive summary.", "", 0)

	svc := New(d)
	got, err := svc.ReflectTask(fx.taskID)
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	if got != (ReflectResult{Candidates: 1, Created: 1}) {
		t.Fatalf("reflection = %+v, want Candidates 1 Created 1", got)
	}

	cand := findMemoryCandidate(t, d, &company, "Use a shorter executive summary.")
	cleanupMemoryDecisions(t, d, cand.Revision.ID)
	if cand.Revision.Status != db.MemoryStatusValidated {
		t.Fatalf("status = %q, want validated", cand.Revision.Status)
	}
	sources, err := d.ListMemorySources(cand.Revision.ID)
	if err != nil {
		t.Fatalf("ListMemorySources: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %d, want 1", len(sources))
	}

	if err := svc.WithdrawSource(sources[0].ID, "reviewer retracted", "tester"); err != nil {
		t.Fatalf("WithdrawSource: %v", err)
	}

	eligible, err := d.EligibleMemoryRevisions(company)
	if err != nil {
		t.Fatalf("EligibleMemoryRevisions: %v", err)
	}
	if len(eligible) != 0 {
		t.Fatalf("eligible = %d, want none after withdrawing the only source", len(eligible))
	}
	if status := memoryRevisionStatus(t, d, cand.Revision.ID); status != db.MemoryStatusSuspended {
		t.Fatalf("status = %q, want suspended", status)
	}

	decs, err := d.ListReportDecisions(db.MemoryDecisionSubjectRevision, cand.Revision.ID)
	if err != nil {
		t.Fatalf("ListReportDecisions: %v", err)
	}
	if len(decs) != 1 {
		t.Fatalf("decisions = %d, want exactly one", len(decs))
	}
	if decs[0].Action != db.MemoryDecisionSuspend || decs[0].Actor != "tester" || decs[0].Reason != "reviewer retracted" {
		t.Fatalf("decision = %+v", decs[0])
	}

	// The recommendation sees the revision (no live source) but never writes.
	found := false
	recs, err := svc.ArchivalCandidates(time.Now())
	if err != nil {
		t.Fatalf("ArchivalCandidates: %v", err)
	}
	for _, r := range recs {
		if r.ID == cand.Revision.ID {
			found = true
			if r.Status != db.MemoryStatusSuspended {
				t.Fatalf("recommended revision status = %q, want suspended", r.Status)
			}
		}
	}
	if !found {
		t.Fatal("revision with no live source not recommended for archival")
	}
	after, err := d.ListReportDecisions(db.MemoryDecisionSubjectRevision, cand.Revision.ID)
	if err != nil {
		t.Fatalf("ListReportDecisions after preview: %v", err)
	}
	if len(after) != len(decs) {
		t.Fatalf("decisions %d -> %d; recommendation must not write", len(decs), len(after))
	}
	if status := memoryRevisionStatus(t, d, cand.Revision.ID); status != db.MemoryStatusSuspended {
		t.Fatalf("recommendation changed status to %q", status)
	}
}

// TestServiceArchivePinnedRevisionRefused archives through the Service and must
// inherit the store's pin protection.
func TestServiceArchivePinnedRevisionRefused(t *testing.T) {
	d := openReportLearningDB(t)
	fx := newReportLearningTask(t, d, 1)
	company := fx.companyIDs[0]

	snap := saveReportLearningSnapshot(t, d, fx.taskID, "en")
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryClarity, "2",
		"Lead with the affected endpoint.", "", 0)

	svc := New(d)
	if _, err := svc.ReflectTask(fx.taskID); err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	cand := findMemoryCandidate(t, d, &company, "Lead with the affected endpoint.")
	cleanupMemoryDecisions(t, d, cand.Revision.ID)
	if _, err := d.Exec(`UPDATE report_memory_items SET pinned=true WHERE id=$1`, cand.Item.ID); err != nil {
		t.Fatalf("pin item: %v", err)
	}

	if err := svc.ArchiveRevision(cand.Revision.ID, "retire", "tester"); !errors.Is(err, db.ErrMemoryPinned) {
		t.Fatalf("error = %v, want db.ErrMemoryPinned", err)
	}
	if status := memoryRevisionStatus(t, d, cand.Revision.ID); status != db.MemoryStatusValidated {
		t.Fatalf("status = %q, want validated (nothing changed)", status)
	}
	decs, err := d.ListReportDecisions(db.MemoryDecisionSubjectRevision, cand.Revision.ID)
	if err != nil {
		t.Fatalf("ListReportDecisions: %v", err)
	}
	if len(decs) != 0 {
		t.Fatalf("decisions = %d, want 0 after a refused archive", len(decs))
	}
}
