package db

// Integration tests for reporting-memory lifecycle (Task 3): source withdrawal,
// suspension, archival and their append-only decisions. These never test an
// activation path, because Phase 3 has none.

import (
	"errors"
	"testing"
	"time"
)

// cleanupMemoryDecisions removes the decision rows written for one revision.
// Decisions have no foreign key to memory rows, so item cleanup does not reach
// them.
func cleanupMemoryDecisions(t *testing.T, d *DB, revisionID int64) {
	t.Helper()
	t.Cleanup(func() {
		cleanupExec(t, d, `DELETE FROM report_decisions WHERE subject_kind=$1 AND subject_id=$2`,
			MemoryDecisionSubjectRevision, revisionID)
	})
}

// saveValidatedMemory saves one validated revision for feedbackIDs and arranges
// cleanup of its item and decisions.
func saveValidatedMemory(t *testing.T, d *DB, company *int64, digest string, feedbackIDs ...int64) *MemoryCandidateResult {
	t.Helper()
	res := saveMemoryCandidate(t, d, memoryInput(company, FeedbackCategoryClarity, "executive_summary", digest, MemoryStatusValidated, feedbackIDs...))
	cleanupMemoryDecisions(t, d, res.RevisionID)
	return res
}

func memoryRevisionStatus(t *testing.T, d *DB, revisionID int64) string {
	t.Helper()
	var status string
	if err := d.QueryRow(`SELECT status FROM report_memory_revisions WHERE id=$1`, revisionID).Scan(&status); err != nil {
		t.Fatalf("revision %d status: %v", revisionID, err)
	}
	return status
}

func memoryRevisionSources(t *testing.T, d *DB, revisionID int64) []*MemorySource {
	t.Helper()
	sources, err := d.ListMemorySources(revisionID)
	if err != nil {
		t.Fatalf("ListMemorySources(%d): %v", revisionID, err)
	}
	return sources
}

func memoryDecisions(t *testing.T, d *DB, revisionID int64) []*ReportDecision {
	t.Helper()
	decs, err := d.ListReportDecisions(MemoryDecisionSubjectRevision, revisionID)
	if err != nil {
		t.Fatalf("ListReportDecisions(%d): %v", revisionID, err)
	}
	return decs
}

// countDecisionsFor counts decisions about the given revisions, scoped so a
// concurrently running test's rows cannot change the result.
func countDecisionsFor(t *testing.T, d *DB, revisionIDs ...int64) int {
	t.Helper()
	total := 0
	for _, id := range revisionIDs {
		total += countMemoryRows(t, d,
			`SELECT count(*) FROM report_decisions WHERE subject_kind=$1 AND subject_id=$2`,
			MemoryDecisionSubjectRevision, id)
	}
	return total
}

// countRevisionsForItems counts revision rows for the given items.
func countRevisionsForItems(t *testing.T, d *DB, itemIDs ...int64) int {
	t.Helper()
	total := 0
	for _, id := range itemIDs {
		total += countMemoryRows(t, d, `SELECT count(*) FROM report_memory_revisions WHERE item_id=$1`, id)
	}
	return total
}

func eligibleRevisionIDs(t *testing.T, d *DB, company int64) map[int64]bool {
	t.Helper()
	eligible, err := d.EligibleMemoryRevisions(company)
	if err != nil {
		t.Fatalf("EligibleMemoryRevisions(%d): %v", company, err)
	}
	ids := make(map[int64]bool, len(eligible))
	for _, c := range eligible {
		ids[c.Revision.ID] = true
	}
	return ids
}

func TestWithdrawMemorySourceSuspendsLastSource(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	const digest = "withdraw-suspend-digest"
	res := saveValidatedMemory(t, d, &company, digest, feedback)

	sources := memoryRevisionSources(t, d, res.RevisionID)
	if len(sources) != 1 {
		t.Fatalf("sources = %d, want 1", len(sources))
	}
	if _, _, err := d.WithdrawMemorySource(sources[0].ID, "   ", "alice"); err == nil {
		t.Fatal("empty withdrawal reason was accepted")
	}
	if revID, suspended, err := d.WithdrawMemorySource(sources[0].ID, "reviewer retracted the correction", "alice"); err != nil {
		t.Fatalf("WithdrawMemorySource: %v", err)
	} else if revID != res.RevisionID {
		t.Fatalf("revision = %d, want %d", revID, res.RevisionID)
	} else if !suspended {
		t.Fatal("last source withdrawal did not suspend the revision")
	}

	if status := memoryRevisionStatus(t, d, res.RevisionID); status != MemoryStatusSuspended {
		t.Fatalf("status = %q, want suspended", status)
	}
	if ids := eligibleRevisionIDs(t, d, company); len(ids) != 0 {
		t.Fatalf("suspended revision still eligible: %v", ids)
	}

	// Withdrawal keeps the source row and records why.
	withdrawn := memoryRevisionSources(t, d, res.RevisionID)
	if len(withdrawn) != 1 {
		t.Fatalf("sources after withdrawal = %d, want the row kept", len(withdrawn))
	}
	if withdrawn[0].WithdrawnAt == nil || withdrawn[0].WithdrawalReason != "reviewer retracted the correction" {
		t.Fatalf("withdrawn source = %+v, want timestamp and reason", withdrawn[0])
	}

	decs := memoryDecisions(t, d, res.RevisionID)
	if len(decs) != 1 {
		t.Fatalf("decisions = %d, want exactly one suspend decision", len(decs))
	}
	dec := decs[0]
	if dec.SubjectKind != MemoryDecisionSubjectRevision || dec.SubjectID != res.RevisionID {
		t.Fatalf("decision subject = %q/%d", dec.SubjectKind, dec.SubjectID)
	}
	if dec.Action != MemoryDecisionSuspend || dec.Actor != "alice" || dec.Reason != "reviewer retracted the correction" {
		t.Fatalf("decision = %+v", dec)
	}
	if dec.BeforeDigest != digest || dec.AfterDigest != digest {
		t.Fatalf("decision digests = %q/%q, want %q/%q", dec.BeforeDigest, dec.AfterDigest, digest, digest)
	}
}

func TestWithdrawMemorySourceKeepsRevisionWithLiveSource(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	f1 := createMemoryFeedback(t, d)
	f2 := createMemoryFeedback(t, d)
	res := saveValidatedMemory(t, d, &company, "withdraw-live-digest", f1, f2)

	sources := memoryRevisionSources(t, d, res.RevisionID)
	if len(sources) != 2 {
		t.Fatalf("sources = %d, want 2", len(sources))
	}
	revID, suspended, err := d.WithdrawMemorySource(sources[0].ID, "one reviewer retracted", "alice")
	if err != nil {
		t.Fatalf("WithdrawMemorySource: %v", err)
	}
	if revID != res.RevisionID || suspended {
		t.Fatalf("result = %d/%v, want %d/false", revID, suspended, res.RevisionID)
	}
	if status := memoryRevisionStatus(t, d, res.RevisionID); status != MemoryStatusValidated {
		t.Fatalf("status = %q, want validated while a live source remains", status)
	}
	if ids := eligibleRevisionIDs(t, d, company); !ids[res.RevisionID] || len(ids) != 1 {
		t.Fatalf("eligible = %v, want only %d", ids, res.RevisionID)
	}
	if n := len(memoryDecisions(t, d, res.RevisionID)); n != 0 {
		t.Fatalf("decisions = %d, want 0 while the revision stays supported", n)
	}
}

func TestWithdrawMemorySourceSecondCallIsNoOp(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	res := saveValidatedMemory(t, d, &company, "withdraw-noop-digest", feedback)

	sources := memoryRevisionSources(t, d, res.RevisionID)
	if _, suspended, err := d.WithdrawMemorySource(sources[0].ID, "reviewer retracted", "alice"); err != nil || !suspended {
		t.Fatalf("first withdrawal = suspended %v, err %v", suspended, err)
	}
	first := memoryRevisionSources(t, d, res.RevisionID)[0].WithdrawnAt
	if first == nil {
		t.Fatal("first withdrawal left no timestamp")
	}

	revID, suspended, err := d.WithdrawMemorySource(sources[0].ID, "a second reason", "bob")
	if err != nil {
		t.Fatalf("second WithdrawMemorySource: %v", err)
	}
	if revID != res.RevisionID || suspended {
		t.Fatalf("second call = %d/%v, want %d/false", revID, suspended, res.RevisionID)
	}
	second := memoryRevisionSources(t, d, res.RevisionID)[0].WithdrawnAt
	if second == nil || !second.Equal(*first) {
		t.Fatalf("withdrawn_at changed: %v -> %v", first, second)
	}
	decs := memoryDecisions(t, d, res.RevisionID)
	if len(decs) != 1 {
		t.Fatalf("decisions = %d, want one", len(decs))
	}
	if decs[0].Reason != "reviewer retracted" || decs[0].Actor != "alice" {
		t.Fatalf("second call rewrote the decision: %+v", decs[0])
	}
}

func TestWithdrawMemorySourceArchivedRevisionWritesNoDecision(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	res := saveValidatedMemory(t, d, &company, "withdraw-archived-digest", feedback)

	if err := d.ArchiveMemoryRevision(res.RevisionID, "retire guidance", "alice"); err != nil {
		t.Fatalf("ArchiveMemoryRevision: %v", err)
	}
	sources := memoryRevisionSources(t, d, res.RevisionID)
	if _, suspended, err := d.WithdrawMemorySource(sources[0].ID, "source retracted", "bob"); err != nil {
		t.Fatalf("WithdrawMemorySource: %v", err)
	} else if suspended {
		t.Fatal("withdrawing a source on an archived revision suspended it")
	}
	if status := memoryRevisionStatus(t, d, res.RevisionID); status != MemoryStatusArchived {
		t.Fatalf("status = %q, want archived", status)
	}
	withdrawn := memoryRevisionSources(t, d, res.RevisionID)
	if len(withdrawn) != 1 || withdrawn[0].WithdrawnAt == nil {
		t.Fatalf("source not marked withdrawn: %+v", withdrawn)
	}
	decs := memoryDecisions(t, d, res.RevisionID)
	if len(decs) != 1 || decs[0].Action != MemoryDecisionArchive {
		t.Fatalf("decisions = %+v, want only the archive decision", decs)
	}
}

func TestArchiveMemoryRevisionPinnedRefused(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	res := saveValidatedMemory(t, d, &company, "archive-pinned-digest", feedback)

	if _, err := d.Exec(`UPDATE report_memory_items SET pinned=true WHERE id=$1`, res.ItemID); err != nil {
		t.Fatalf("pin item: %v", err)
	}
	if err := d.ArchiveMemoryRevision(res.RevisionID, "retire guidance", "alice"); !errors.Is(err, ErrMemoryPinned) {
		t.Fatalf("error = %v, want ErrMemoryPinned", err)
	}
	if status := memoryRevisionStatus(t, d, res.RevisionID); status != MemoryStatusValidated {
		t.Fatalf("status = %q, want validated (nothing changed)", status)
	}
	if n := len(memoryDecisions(t, d, res.RevisionID)); n != 0 {
		t.Fatalf("decisions = %d, want 0 after a refused archive", n)
	}
	sources := memoryRevisionSources(t, d, res.RevisionID)
	if len(sources) != 1 || sources[0].WithdrawnAt != nil {
		t.Fatalf("sources changed: %+v", sources)
	}
}

func TestArchiveMemoryRevisionKeepsHistory(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	const digest = "archive-keeps-digest"
	res := saveValidatedMemory(t, d, &company, digest, feedback)

	if err := d.ArchiveMemoryRevision(res.RevisionID, "superseded guidance", "alice"); err != nil {
		t.Fatalf("ArchiveMemoryRevision: %v", err)
	}
	if status := memoryRevisionStatus(t, d, res.RevisionID); status != MemoryStatusArchived {
		t.Fatalf("status = %q, want archived", status)
	}
	revs, err := d.ListMemoryRevisions(res.ItemID)
	if err != nil {
		t.Fatalf("ListMemoryRevisions: %v", err)
	}
	if len(revs) != 1 || revs[0].ID != res.RevisionID {
		t.Fatalf("revision row not kept: %+v", revs)
	}
	sources := memoryRevisionSources(t, d, res.RevisionID)
	if len(sources) != 1 || sources[0].WithdrawnAt != nil {
		t.Fatalf("archival touched sources: %+v", sources)
	}

	decs := memoryDecisions(t, d, res.RevisionID)
	if len(decs) != 1 {
		t.Fatalf("decisions = %d, want exactly one archive decision", len(decs))
	}
	dec := decs[0]
	if dec.Action != MemoryDecisionArchive || dec.Actor != "alice" || dec.Reason != "superseded guidance" {
		t.Fatalf("decision = %+v", dec)
	}
	if dec.SubjectKind != MemoryDecisionSubjectRevision || dec.SubjectID != res.RevisionID {
		t.Fatalf("decision subject = %q/%d", dec.SubjectKind, dec.SubjectID)
	}
	if dec.BeforeDigest != digest || dec.AfterDigest != digest {
		t.Fatalf("decision digests = %q/%q, want %q/%q", dec.BeforeDigest, dec.AfterDigest, digest, digest)
	}
}

func TestArchiveMemoryRevisionAlreadyArchivedIsNoOp(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	res := saveValidatedMemory(t, d, &company, "archive-noop-digest", feedback)

	if err := d.ArchiveMemoryRevision(res.RevisionID, "first archival", "alice"); err != nil {
		t.Fatalf("first ArchiveMemoryRevision: %v", err)
	}
	if err := d.ArchiveMemoryRevision(res.RevisionID, "second archival", "bob"); err != nil {
		t.Fatalf("second ArchiveMemoryRevision: %v", err)
	}
	if status := memoryRevisionStatus(t, d, res.RevisionID); status != MemoryStatusArchived {
		t.Fatalf("status = %q, want archived", status)
	}
	decs := memoryDecisions(t, d, res.RevisionID)
	if len(decs) != 1 {
		t.Fatalf("decisions = %d, want one (a no-op writes none)", len(decs))
	}
	if decs[0].Reason != "first archival" || decs[0].Actor != "alice" {
		t.Fatalf("second archival rewrote the decision: %+v", decs[0])
	}
}

func TestArchivalCandidatesRecommendsButWritesNothing(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	liveFeedback := createMemoryFeedback(t, d)

	unsourced := saveMemoryCandidate(t, d,
		memoryInput(&company, FeedbackCategoryEvidence, "findings", "archival-unsourced-digest", MemoryStatusValidated))
	cleanupMemoryDecisions(t, d, unsourced.RevisionID)
	pinned := saveMemoryCandidate(t, d,
		memoryInput(&company, FeedbackCategoryCompliance, "compliance", "archival-pinned-digest", MemoryStatusValidated))
	if _, err := d.Exec(`UPDATE report_memory_items SET pinned=true WHERE id=$1`, pinned.ItemID); err != nil {
		t.Fatalf("pin item: %v", err)
	}
	archived := saveMemoryCandidate(t, d,
		memoryInput(&company, FeedbackCategoryPresentation, "formatting", "archival-archived-digest", MemoryStatusValidated))
	cleanupMemoryDecisions(t, d, archived.RevisionID)
	if err := d.ArchiveMemoryRevision(archived.RevisionID, "retire", "alice"); err != nil {
		t.Fatalf("ArchiveMemoryRevision: %v", err)
	}

	// A candidate older than the cutoff is recommended even with a live source.
	old := saveMemoryCandidate(t, d,
		memoryInput(&company, FeedbackCategoryRemediation, "remediation", "archival-old-digest", MemoryStatusCandidate, liveFeedback))
	cleanupMemoryDecisions(t, d, old.RevisionID)
	if _, err := d.Exec(`UPDATE report_memory_revisions SET created_at=$2 WHERE id=$1`,
		old.RevisionID, time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatalf("age revision: %v", err)
	}
	// A recently supported validated revision is not generic archival material.
	fresh := saveValidatedMemory(t, d, &company, "archival-fresh-digest", liveFeedback)

	itemIDs := []int64{unsourced.ItemID, pinned.ItemID, archived.ItemID, old.ItemID, fresh.ItemID}
	revisionIDs := []int64{unsourced.RevisionID, pinned.RevisionID, archived.RevisionID, old.RevisionID, fresh.RevisionID}
	beforeDecisions := countDecisionsFor(t, d, revisionIDs...)
	beforeRevisions := countRevisionsForItems(t, d, itemIDs...)

	got, err := d.ArchivalCandidates(time.Now())
	if err != nil {
		t.Fatalf("ArchivalCandidates: %v", err)
	}
	recommended := make(map[int64]bool, len(got))
	for _, r := range got {
		recommended[r.ID] = true
	}
	if !recommended[unsourced.RevisionID] {
		t.Error("unsourced revision not recommended")
	}
	if !recommended[old.RevisionID] {
		t.Error("candidate older than the cutoff not recommended")
	}
	if recommended[pinned.RevisionID] {
		t.Error("pinned revision recommended")
	}
	if recommended[archived.RevisionID] {
		t.Error("archived revision recommended")
	}
	if recommended[fresh.RevisionID] {
		t.Error("fresh supported revision recommended")
	}

	if after := countDecisionsFor(t, d, revisionIDs...); after != beforeDecisions {
		t.Fatalf("decisions %d -> %d; recommendation must not write", beforeDecisions, after)
	}
	if after := countRevisionsForItems(t, d, itemIDs...); after != beforeRevisions {
		t.Fatalf("revisions %d -> %d; recommendation must not write", beforeRevisions, after)
	}
	if status := memoryRevisionStatus(t, d, unsourced.RevisionID); status != MemoryStatusValidated {
		t.Fatalf("recommendation changed status to %q", status)
	}
}

func TestListReportDecisionsOrderAndFilter(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	f1 := createMemoryFeedback(t, d)
	f2 := createMemoryFeedback(t, d)

	res := saveValidatedMemory(t, d, &company, "decisions-order-digest", f1)
	sources := memoryRevisionSources(t, d, res.RevisionID)
	if _, _, err := d.WithdrawMemorySource(sources[0].ID, "retracted", "alice"); err != nil {
		t.Fatalf("WithdrawMemorySource: %v", err)
	}
	if err := d.ArchiveMemoryRevision(res.RevisionID, "retire", "bob"); err != nil {
		t.Fatalf("ArchiveMemoryRevision: %v", err)
	}

	other := saveValidatedMemory(t, d, &company, "decisions-other-digest", f2)
	if err := d.ArchiveMemoryRevision(other.RevisionID, "retire other", "carol"); err != nil {
		t.Fatalf("ArchiveMemoryRevision(other): %v", err)
	}

	// A decision about another subject kind with the same id must not leak in.
	otherKindID, err := d.RecordReportDecision(ReportDecision{
		SubjectKind: "report_snapshot", SubjectID: res.RevisionID, Actor: "tester", Action: "snapshot",
	})
	if err != nil {
		t.Fatalf("RecordReportDecision: %v", err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_decisions WHERE id=$1`, otherKindID) })

	decs := memoryDecisions(t, d, res.RevisionID)
	if len(decs) != 2 {
		t.Fatalf("decisions = %d, want suspend then archive", len(decs))
	}
	if decs[0].Action != MemoryDecisionSuspend || decs[1].Action != MemoryDecisionArchive {
		t.Fatalf("actions = %q,%q; want oldest first", decs[0].Action, decs[1].Action)
	}
	if decs[0].CreatedAt.After(decs[1].CreatedAt) {
		t.Fatalf("decision order = %v then %v", decs[0].CreatedAt, decs[1].CreatedAt)
	}
	for _, dec := range decs {
		if dec.SubjectKind != MemoryDecisionSubjectRevision {
			t.Fatalf("foreign subject kind returned: %q", dec.SubjectKind)
		}
	}

	otherDecs := memoryDecisions(t, d, other.RevisionID)
	if len(otherDecs) != 1 || otherDecs[0].Action != MemoryDecisionArchive {
		t.Fatalf("other decisions = %+v, want one archive", otherDecs)
	}
	if otherDecs[0].SubjectID != other.RevisionID {
		t.Fatalf("other subject id = %d, want %d", otherDecs[0].SubjectID, other.RevisionID)
	}
}
