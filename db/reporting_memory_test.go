package db

// Integration tests for candidate reporting memory (migration 0040): the
// durable item/revision/source store. These deliberately never test an
// activation path, because Phase 3 has none.

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var memoryTestSeq atomic.Int64

func memoryTestTag(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), memoryTestSeq.Add(1))
}

func openMemoryTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// createMemoryCompany inserts a uniquely named company and deletes it at
// teardown; deleting the company cascades its restricted memory.
func createMemoryCompany(t *testing.T, d *DB) int64 {
	t.Helper()
	name := memoryTestTag("mem-" + strings.ReplaceAll(t.Name(), "/", "-"))
	var id int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`,
		name, strings.ToLower(name)).Scan(&id); err != nil {
		t.Fatalf("insert company: %v", err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM companies WHERE id=$1`, id) })
	return id
}

// createMemoryFeedback appends one feedback row (with the snapshot it needs) and
// returns its id. Its task rows are purged at teardown.
func createMemoryFeedback(t *testing.T, d *DB) int64 {
	t.Helper()
	taskID := memoryTestTag("mem-feedback-" + strings.ReplaceAll(t.Name(), "/", "-"))
	cleanupTaskFeedback(t, d, taskID)
	cleanupTaskSnapshots(t, d, taskID)
	snap := saveTestSnapshot(t, d, ReportSnapshot{
		TaskID: taskID, BundleDigest: "sha-" + taskID, Bundle: []byte(`{}`),
	})
	return saveTestFeedback(t, d, ReportFeedback{
		SnapshotID: snap, TaskID: taskID, Reviewer: "tester", Source: FeedbackSourceHuman,
		Category: FeedbackCategoryClarity, Verdict: "3",
	})
}

// createMemoryTask inserts an exploration and a task for task_scope fixtures.
func createMemoryTask(t *testing.T, d *DB) int64 {
	t.Helper()
	tag := memoryTestTag("mem-task-" + strings.ReplaceAll(t.Name(), "/", "-"))
	var expID int64
	if err := d.QueryRow(`INSERT INTO explorations(goal) VALUES ($1) RETURNING id`, tag).Scan(&expID); err != nil {
		t.Fatalf("insert exploration: %v", err)
	}
	var taskID int64
	if err := d.QueryRow(`INSERT INTO tasks(name, description, goal, exploration_id)
		VALUES ($1, $1, $1, $2) RETURNING id`, tag, expID).Scan(&taskID); err != nil {
		t.Fatalf("insert task: %v", err)
	}
	t.Cleanup(func() {
		cleanupExec(t, d, `DELETE FROM tasks WHERE id=$1`, taskID)
		cleanupExec(t, d, `DELETE FROM explorations WHERE id=$1`, expID)
	})
	return taskID
}

func saveMemoryCandidate(t *testing.T, d *DB, in MemoryCandidateInput) *MemoryCandidateResult {
	t.Helper()
	res, err := d.SaveMemoryCandidate(in)
	if err != nil {
		t.Fatalf("SaveMemoryCandidate: %v", err)
	}
	// An unavailable-audience item has no company to cascade from, so every
	// saved item is removed by id regardless of audience. Deleting a row that
	// is already gone (company cascade) is a no-op.
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_memory_items WHERE id=$1`, res.ItemID) })
	return res
}

func countMemoryRows(t *testing.T, d *DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count (%s): %v", query, err)
	}
	return n
}

func memoryInput(company *int64, category, section, digest, status string, feedbackIDs ...int64) MemoryCandidateInput {
	return MemoryCandidateInput{
		Category:      category,
		Section:       section,
		CompanyID:     company,
		Content:       "guidance for " + digest,
		ContentDigest: digest,
		Status:        status,
		CreatedBy:     "tester",
		FeedbackIDs:   feedbackIDs,
	}
}

func TestReportingMemorySchemaExists(t *testing.T) {
	d := openMemoryTestDB(t)

	for _, table := range []string{"report_memory_items", "report_memory_revisions", "report_memory_sources"} {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatalf("%s missing after migrations", table)
		}
	}
	for table, cols := range map[string][]string{
		"report_memory_items":     {"id", "category", "company_id", "section", "locale", "pinned", "created_at"},
		"report_memory_revisions": {"id", "item_id", "revision_no", "parent_revision_id", "content", "content_digest", "status", "admission_reason", "created_by", "created_at"},
		"report_memory_sources":   {"id", "revision_id", "source_kind", "feedback_id", "evidence_ref", "withdrawn_at", "withdrawal_reason", "created_at"},
	} {
		for _, col := range cols {
			if n := countMemoryRows(t, d,
				`SELECT count(*) FROM information_schema.columns WHERE table_name=$1 AND column_name=$2`,
				table, col); n != 1 {
				t.Errorf("%s.%s missing", table, col)
			}
		}
	}

	var itemID, revID int64
	if err := d.QueryRow(`INSERT INTO report_memory_items(category, section) VALUES ('clarity', 'findings') RETURNING id`).Scan(&itemID); err != nil {
		t.Fatalf("insert valid item: %v", err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_memory_items WHERE id=$1`, itemID) })
	if err := d.QueryRow(`INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, created_by)
		VALUES ($1, 1, 'content', 'digest-valid', 'tester') RETURNING id`, itemID).Scan(&revID); err != nil {
		t.Fatalf("insert valid revision: %v", err)
	}

	for _, tc := range []struct {
		name string
		stmt string
		args []any
	}{
		{"unknown category", `INSERT INTO report_memory_items(category, section) VALUES ('vibes', 'findings')`, nil},
		{"unknown section", `INSERT INTO report_memory_items(category, section) VALUES ('clarity', 'cover_page')`, nil},
		{"zero revision_no", `INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, created_by)
			VALUES ($1, 0, 'x', 'digest-zero', 'tester')`, []any{itemID}},
		{"empty content", `INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, created_by)
			VALUES ($1, 2, '   ', 'digest-empty-content', 'tester')`, []any{itemID}},
		{"empty digest", `INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, created_by)
			VALUES ($1, 2, 'x', ' ', 'tester')`, []any{itemID}},
		{"empty created_by", `INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, created_by)
			VALUES ($1, 2, 'x', 'digest-empty-actor', '')`, []any{itemID}},
		{"unknown status", `INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, status, created_by)
			VALUES ($1, 2, 'x', 'digest-bad-status', 'vibes', 'tester')`, []any{itemID}},
		{"unknown source kind", `INSERT INTO report_memory_sources(revision_id, source_kind) VALUES ($1, 'robot')`, []any{revID}},
		{"feedback without feedback_id", `INSERT INTO report_memory_sources(revision_id, source_kind, evidence_ref)
			VALUES ($1, 'feedback', 'ref')`, []any{revID}},
		{"manual without evidence", `INSERT INTO report_memory_sources(revision_id, source_kind) VALUES ($1, 'manual')`, []any{revID}},
		{"withdrawal without reason", `INSERT INTO report_memory_sources(revision_id, source_kind, evidence_ref, withdrawn_at)
			VALUES ($1, 'manual', 'ref', now())`, []any{revID}},
		{"duplicate revision digest", `INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, created_by)
			VALUES ($1, 2, 'other', 'digest-valid', 'tester')`, []any{itemID}},
	} {
		if _, err := d.Exec(tc.stmt, tc.args...); err == nil {
			t.Errorf("%s: accepted by the database", tc.name)
		}
	}
}

// Phase 3 has no active state: the vocabulary has no 'active', and the item
// table has no column that could point at a live revision.
func TestReportingMemoryHasNoActiveState(t *testing.T) {
	d := openMemoryTestDB(t)

	var itemID int64
	if err := d.QueryRow(`INSERT INTO report_memory_items(category, section) VALUES ('evidence', 'appendix') RETURNING id`).Scan(&itemID); err != nil {
		t.Fatalf("insert item: %v", err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_memory_items WHERE id=$1`, itemID) })

	if _, err := d.Exec(`INSERT INTO report_memory_revisions(item_id, revision_no, content, content_digest, status, created_by)
		VALUES ($1, 1, 'x', 'digest-active', 'active', 'tester')`, itemID); err == nil {
		t.Fatal("a revision with status 'active' was accepted")
	}

	rows, err := d.Query(`SELECT column_name FROM information_schema.columns WHERE table_name='report_memory_items'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(col), "active") {
			t.Fatalf("report_memory_items has activation column %q", col)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	if n := countMemoryRows(t, d, `SELECT count(*) FROM report_memory_items WHERE id=$1`, itemID); n != 1 {
		t.Fatalf("item rows = %d", n)
	}
}

func TestMemoryItemSlotUniqueness(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	first := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryClarity, "findings", "slot-digest-1", "candidate", feedback))
	second := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryClarity, "findings", "slot-digest-2", "candidate", feedback))
	if first.ItemID != second.ItemID {
		t.Fatalf("same slot produced items %d and %d, want one item", first.ItemID, second.ItemID)
	}
	if revs, err := d.ListMemoryRevisions(first.ItemID); err != nil {
		t.Fatal(err)
	} else if len(revs) != 2 {
		t.Fatalf("revisions = %d, want 2", len(revs))
	}

	// An unavailable-audience item occupies the same logical slot textually but
	// is a different audience, so it does not block the company item.
	unavailable := saveMemoryCandidate(t, d, memoryInput(nil, FeedbackCategoryClarity, "findings", "slot-digest-null", "candidate", feedback))
	if unavailable.ItemID == first.ItemID {
		t.Fatal("NULL-company item reused the company item")
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM report_memory_items WHERE id=$1`, unavailable.ItemID) })
	item, err := d.GetMemoryItem(unavailable.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if item == nil || item.CompanyID != nil {
		t.Fatalf("unavailable item = %+v, want non-nil with NULL company", item)
	}
}

func TestMemoryCompanyDeleteCascades(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	res := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryEvidence, "findings", "cascade-digest", "candidate", feedback))

	if n := countMemoryRows(t, d, `SELECT count(*) FROM report_memory_sources WHERE revision_id=$1`, res.RevisionID); n != 1 {
		t.Fatalf("sources = %d, want 1", n)
	}
	if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, company); err != nil {
		t.Fatal(err)
	}
	if n := countMemoryRows(t, d, `SELECT count(*) FROM report_memory_items WHERE id=$1`, res.ItemID); n != 0 {
		t.Fatalf("items survived company delete: %d", n)
	}
	if n := countMemoryRows(t, d, `SELECT count(*) FROM report_memory_revisions WHERE id=$1`, res.RevisionID); n != 0 {
		t.Fatalf("revisions survived company delete: %d", n)
	}
	if n := countMemoryRows(t, d, `SELECT count(*) FROM report_memory_sources WHERE revision_id=$1`, res.RevisionID); n != 0 {
		t.Fatalf("sources survived company delete: %d", n)
	}
}

// A feedback row is evidence for a revision, not its content: deleting the
// feedback removes only the link.
func TestMemoryFeedbackDeleteKeepsRevision(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)
	res := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryRemediation, "remediation", "feedback-delete-digest", "candidate", feedback))

	if _, err := d.Exec(`DELETE FROM report_feedback WHERE id=$1`, feedback); err != nil {
		t.Fatal(err)
	}
	if n := countMemoryRows(t, d, `SELECT count(*) FROM report_memory_sources WHERE revision_id=$1`, res.RevisionID); n != 0 {
		t.Fatalf("sources = %d after feedback delete, want 0", n)
	}
	revs, err := d.ListMemoryRevisions(res.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 || revs[0].ID != res.RevisionID {
		t.Fatalf("revision removed with its feedback: %+v", revs)
	}
	item, err := d.GetMemoryItem(res.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if item == nil {
		t.Fatal("item removed with a feedback row")
	}
}

func TestSaveMemoryCandidateIdempotent(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	f1 := createMemoryFeedback(t, d)
	f2 := createMemoryFeedback(t, d)
	in := memoryInput(&company, FeedbackCategoryPresentation, "formatting", "idempotent-digest", "candidate", f1, f2)

	first := saveMemoryCandidate(t, d, in)
	second := saveMemoryCandidate(t, d, in)
	if !first.CreatedItem || !first.CreatedRevision {
		t.Fatalf("first call created item=%v revision=%v, want both true", first.CreatedItem, first.CreatedRevision)
	}
	if second.CreatedItem || second.CreatedRevision || second.AddedSources != 0 {
		t.Fatalf("second call = %+v, want nothing created", second)
	}
	if second.ItemID != first.ItemID || second.RevisionID != first.RevisionID {
		t.Fatalf("second call ids = %d/%d, want %d/%d", second.ItemID, second.RevisionID, first.ItemID, first.RevisionID)
	}
	if n := countMemoryRows(t, d, `SELECT count(*) FROM report_memory_items WHERE id=$1`, first.ItemID); n != 1 {
		t.Fatalf("items = %d, want 1", n)
	}
	if revs, err := d.ListMemoryRevisions(first.ItemID); err != nil {
		t.Fatal(err)
	} else if len(revs) != 1 {
		t.Fatalf("revisions = %d, want 1", len(revs))
	}
	sources, err := d.ListMemorySources(first.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 {
		t.Fatalf("sources = %d, want 2", len(sources))
	}
}

func TestSaveMemoryCandidateRevisionLineage(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	first := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryCompleteness, "findings", "lineage-digest-1", "candidate", feedback))
	second := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryCompleteness, "findings", "lineage-digest-2", "candidate", feedback))
	if first.ItemID != second.ItemID {
		t.Fatalf("different items %d/%d for one slot", first.ItemID, second.ItemID)
	}
	revs, err := d.ListMemoryRevisions(first.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 2 {
		t.Fatalf("revisions = %d, want 2", len(revs))
	}
	if revs[0].ID != first.RevisionID || revs[1].ID != second.RevisionID {
		t.Fatalf("revision order = %d,%d", revs[0].ID, revs[1].ID)
	}
	if revs[1].RevisionNo != 2 {
		t.Fatalf("second revision_no = %d, want 2", revs[1].RevisionNo)
	}
	if revs[1].ParentRevisionID == nil || *revs[1].ParentRevisionID != first.RevisionID {
		t.Fatalf("second parent = %v, want %d", revs[1].ParentRevisionID, first.RevisionID)
	}
	if revs[0].ParentRevisionID != nil {
		t.Fatalf("first revision parent = %v, want nil", revs[0].ParentRevisionID)
	}
}

// Re-saving a quarantined revision with a different requested status must not
// promote it: an identical digest is the same immutable revision.
func TestMemoryCandidateStatusNeverPromoted(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	if res := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryCompliance, "compliance", "quarantine-digest", "quarantined", feedback)); !res.CreatedRevision {
		t.Fatal("first call did not create the revision")
	}
	second := saveMemoryCandidate(t, d, memoryInput(&company, FeedbackCategoryCompliance, "compliance", "quarantine-digest", "validated", feedback))
	if second.CreatedRevision {
		t.Fatal("duplicate digest created a second revision")
	}
	revs, err := d.ListMemoryRevisions(second.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 {
		t.Fatalf("revisions = %d, want 1", len(revs))
	}
	if revs[0].Status != "quarantined" {
		t.Fatalf("status = %q after a duplicate 'validated' save, want quarantined", revs[0].Status)
	}
}

func TestListMemoryCandidatesAudience(t *testing.T) {
	d := openMemoryTestDB(t)
	companyA := createMemoryCompany(t, d)
	companyB := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	firstA := saveMemoryCandidate(t, d, memoryInput(&companyA, FeedbackCategoryClarity, "findings", "aud-a-1", "candidate", feedback))
	secondA := saveMemoryCandidate(t, d, memoryInput(&companyA, FeedbackCategoryClarity, "executive_summary", "aud-a-2", "validated", feedback))
	saveMemoryCandidate(t, d, memoryInput(&companyB, FeedbackCategoryClarity, "findings", "aud-b-1", "candidate", feedback))
	saveMemoryCandidate(t, d, memoryInput(nil, FeedbackCategoryClarity, "findings", "aud-null-1", "candidate", feedback))

	gotA, err := d.ListMemoryCandidates(&companyA)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotA) != 2 {
		t.Fatalf("company A candidates = %d, want 2", len(gotA))
	}
	if gotA[0].Revision.ID != secondA.RevisionID || gotA[1].Revision.ID != firstA.RevisionID {
		t.Fatalf("company A order = %d,%d, want newest first", gotA[0].Revision.ID, gotA[1].Revision.ID)
	}
	for _, c := range gotA {
		if c.Item.CompanyID == nil || *c.Item.CompanyID != companyA {
			t.Fatalf("company A audience leaked: %+v", c.Item)
		}
		if c.LiveSources != 1 {
			t.Fatalf("live sources = %d, want 1", c.LiveSources)
		}
	}

	gotB, err := d.ListMemoryCandidates(&companyB)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotB) != 1 || gotB[0].Item.CompanyID == nil || *gotB[0].Item.CompanyID != companyB {
		t.Fatalf("company B candidates = %+v", gotB)
	}

	gotNull, err := d.ListMemoryCandidates(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotNull) != 1 || gotNull[0].Item.CompanyID != nil {
		t.Fatalf("NULL audience candidates = %+v", gotNull)
	}
}

func TestEligibleMemoryRevisions(t *testing.T) {
	d := openMemoryTestDB(t)
	companyA := createMemoryCompany(t, d)
	companyB := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	save := func(digest, status string, company *int64) *MemoryCandidateResult {
		return saveMemoryCandidate(t, d, memoryInput(company, FeedbackCategoryEvidence, "findings", digest, status, feedback))
	}

	valid := save("elig-valid", "validated", &companyA)
	save("elig-candidate", "candidate", &companyA)
	save("elig-quarantined", "quarantined", &companyA)
	save("elig-suspended", "suspended", &companyA)
	save("elig-archived", "archived", &companyA)
	save("elig-rejected", "rejected", &companyA)
	withdrawn := save("elig-withdrawn", "validated", &companyA)
	if _, err := d.Exec(`UPDATE report_memory_sources SET withdrawn_at=now(), withdrawal_reason='retracted'
		WHERE revision_id=$1 AND feedback_id=$2`, withdrawn.RevisionID, feedback); err != nil {
		t.Fatal(err)
	}
	save("elig-null-company", "validated", nil)
	save("elig-other-company", "validated", &companyB)

	got, err := d.EligibleMemoryRevisions(companyA)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("eligible = %d, want 1", len(got))
	}
	if got[0].Revision.ID != valid.RevisionID {
		t.Fatalf("eligible revision = %d, want %d", got[0].Revision.ID, valid.RevisionID)
	}
	if got[0].Revision.Status != "validated" || got[0].LiveSources < 1 {
		t.Fatalf("eligible candidate = %+v", got[0])
	}
	if got[0].Item.CompanyID == nil || *got[0].Item.CompanyID != companyA {
		t.Fatalf("eligible item company = %+v", got[0].Item)
	}

	for _, id := range []int64{0, -1} {
		none, err := d.EligibleMemoryRevisions(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(none) != 0 {
			t.Fatalf("companyID %d returned %d eligible revisions, want 0", id, len(none))
		}
	}
}

func TestReportTaskAudience(t *testing.T) {
	d := openMemoryTestDB(t)
	audience := func(taskID string) *int64 {
		t.Helper()
		got, err := d.ReportTaskAudience(taskID)
		if err != nil {
			t.Fatalf("ReportTaskAudience(%q): %v", taskID, err)
		}
		return got
	}
	addCompany := func(taskID, companyID int64, source string, approved bool) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, company_id, source, approved_by_operator)
			VALUES ($1, 'company', $2, $3, $4)`, taskID, companyID, source, approved); err != nil {
			t.Fatalf("insert task_scope: %v", err)
		}
	}

	none := createMemoryTask(t, d)
	if got := audience(fmt.Sprint(none)); got != nil {
		t.Fatalf("task with no company scope returned %d, want nil", *got)
	}

	only := createMemoryTask(t, d)
	companyOnly := createMemoryCompany(t, d)
	addCompany(only, companyOnly, "manual", true)
	if got := audience(fmt.Sprint(only)); got == nil || *got != companyOnly {
		t.Fatalf("single approved company = %v, want %d", got, companyOnly)
	}

	ambiguous := createMemoryTask(t, d)
	addCompany(ambiguous, createMemoryCompany(t, d), "manual", true)
	addCompany(ambiguous, createMemoryCompany(t, d), "manual", true)
	if got := audience(fmt.Sprint(ambiguous)); got != nil {
		t.Fatalf("two approved companies returned %d, want nil", *got)
	}

	// Agent/auto coverage rows are not operator approval and must not count.
	mixed := createMemoryTask(t, d)
	companyApproved := createMemoryCompany(t, d)
	addCompany(mixed, companyApproved, "manual", true)
	addCompany(mixed, createMemoryCompany(t, d), "agent", false)
	if got := audience(fmt.Sprint(mixed)); got == nil || *got != companyApproved {
		t.Fatalf("approved + agent rows = %v, want %d", got, companyApproved)
	}

	if got, err := d.ReportTaskAudience("not-a-number"); err != nil || got != nil {
		t.Fatalf("non-numeric task id = %v, %v; want nil, nil", got, err)
	}
}
