package reportlearning

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
)

var pgTestSeq atomic.Int64

func pgTestTag(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), pgTestSeq.Add(1))
}

// openReportLearningDB opens the package's test database; the test skips when
// no database can be configured or opened.
func openReportLearningDB(t *testing.T) *db.DB {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// reportLearningTask is a task fixture with its approved company scopes.
type reportLearningTask struct {
	taskID     string
	companyIDs []int64
}

// newReportLearningTask inserts an exploration, a task and companyCount
// approved company scopes, all uniquely named. Everything is removed at
// teardown; the task goes before the exploration it references.
func newReportLearningTask(t *testing.T, d *db.DB, companyCount int) reportLearningTask {
	t.Helper()
	tag := pgTestTag("reportlearning-" + strings.ReplaceAll(t.Name(), "/", "-"))

	var expID int64
	if err := d.QueryRow(`INSERT INTO explorations(goal) VALUES ($1) RETURNING id`, tag).Scan(&expID); err != nil {
		t.Fatalf("insert exploration: %v", err)
	}
	var taskID int64
	if err := d.QueryRow(`INSERT INTO tasks(name, description, goal, exploration_id)
		VALUES ($1, $1, $1, $2) RETURNING id`, tag, expID).Scan(&taskID); err != nil {
		t.Fatalf("insert task: %v", err)
	}
	// t.Cleanup runs LIFO: the exploration cleanup registered first runs last.
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM explorations WHERE id=$1`, expID); err != nil {
			t.Errorf("cleanup exploration %d: %v", expID, err)
		}
	})
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM tasks WHERE id=$1`, taskID); err != nil {
			t.Errorf("cleanup task %d: %v", taskID, err)
		}
	})

	fx := reportLearningTask{taskID: strconv.FormatInt(taskID, 10)}
	for i := 0; i < companyCount; i++ {
		name := fmt.Sprintf("%s-c%d", tag, i)
		var companyID int64
		if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`,
			name, strings.ToLower(name)).Scan(&companyID); err != nil {
			t.Fatalf("insert company: %v", err)
		}
		t.Cleanup(func() {
			if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, companyID); err != nil {
				t.Errorf("cleanup company %d: %v", companyID, err)
			}
		})
		if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, company_id, source, approved_by_operator)
			VALUES ($1, 'company', $2, 'manual', true)`, taskID, companyID); err != nil {
			t.Fatalf("insert task_scope: %v", err)
		}
		fx.companyIDs = append(fx.companyIDs, companyID)
	}
	return fx
}

func saveReportLearningSnapshot(t *testing.T, d *db.DB, taskID, locale string) int64 {
	t.Helper()
	id, err := d.SaveReportSnapshot(db.ReportSnapshot{
		TaskID:       taskID,
		BundleDigest: "sha-" + pgTestTag("snap"),
		Bundle:       []byte(`{}`),
		Locale:       locale,
	})
	if err != nil {
		t.Fatalf("SaveReportSnapshot: %v", err)
	}
	// Deleting the snapshot cascades its feedback rows.
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM report_snapshots WHERE id=$1`, id); err != nil {
			t.Errorf("cleanup snapshot %d: %v", id, err)
		}
	})
	return id
}

func saveReportLearningFeedback(t *testing.T, d *db.DB, snapshotID int64, taskID, category, verdict, correction, reason string, redactedCount int) int64 {
	t.Helper()
	id, err := d.SaveReportFeedback(db.ReportFeedback{
		SnapshotID:    snapshotID,
		TaskID:        taskID,
		Reviewer:      "tester",
		Source:        db.FeedbackSourceHuman,
		Category:      category,
		Verdict:       verdict,
		Reason:        reason,
		Correction:    correction,
		RedactedCount: redactedCount,
	})
	if err != nil {
		t.Fatalf("SaveReportFeedback: %v", err)
	}
	return id
}

// cleanupMemoryItem removes one item by id. Deleting the company cascades
// restricted memory but never NULL-audience memory, so items are always removed
// by id; deleting an already-cascaded row is a no-op.
func cleanupMemoryItem(t *testing.T, d *db.DB, itemID int64) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM report_memory_items WHERE id=$1`, itemID); err != nil {
			t.Errorf("cleanup memory item %d: %v", itemID, err)
		}
	})
}

// findMemoryCandidate returns the candidate/validated revision for content in
// one audience. It also arranges cleanup of its item.
func findMemoryCandidate(t *testing.T, d *db.DB, company *int64, content string) *db.MemoryCandidate {
	t.Helper()
	normalized, _ := NormalizeContent(content)
	cands, err := d.ListMemoryCandidates(company)
	if err != nil {
		t.Fatalf("ListMemoryCandidates(%v): %v", company, err)
	}
	for _, c := range cands {
		if c.Revision.Content == normalized {
			cleanupMemoryItem(t, d, c.Item.ID)
			return c
		}
	}
	t.Fatalf("no candidate with content %q for audience %v (have %d)", normalized, company, len(cands))
	return nil
}

// memoryRevisionByDigest locates a revision directly, because quarantined
// revisions are deliberately absent from ListMemoryCandidates.
func memoryRevisionByDigest(t *testing.T, d *db.DB, digest string) (itemID int64, status, reason string) {
	t.Helper()
	err := d.QueryRow(`SELECT i.id, r.status, r.admission_reason
		FROM report_memory_revisions r
		JOIN report_memory_items i ON i.id = r.item_id
		WHERE r.content_digest = $1`, digest).Scan(&itemID, &status, &reason)
	if err != nil {
		t.Fatalf("lookup revision by digest %q: %v", digest, err)
	}
	return itemID, status, reason
}

func TestReflectTaskSharedRevisionTwoSources(t *testing.T) {
	d := openReportLearningDB(t)
	fx := newReportLearningTask(t, d, 1)
	company := fx.companyIDs[0]

	snap := saveReportLearningSnapshot(t, d, fx.taskID, "en-US")
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryClarity, "2",
		"Use a shorter executive summary.", "", 0)
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryClarity, "2",
		"use a shorter   EXECUTIVE summary.", "", 0)

	svc := New(d)
	first, err := svc.ReflectTask(fx.taskID)
	if err != nil {
		t.Fatalf("first reflection: %v", err)
	}
	if first != (ReflectResult{Candidates: 2, Created: 1}) {
		t.Fatalf("first reflection = %+v, want Candidates 2 Created 1", first)
	}

	cand := findMemoryCandidate(t, d, &company, "Use a shorter executive summary.")
	if cand.LiveSources != 2 {
		t.Fatalf("live sources = %d, want 2", cand.LiveSources)
	}
	if cand.Revision.Status != db.MemoryStatusValidated {
		t.Fatalf("status = %q, want validated", cand.Revision.Status)
	}
	if cand.Item.Locale != "en-US" {
		t.Fatalf("locale = %q, want en-US", cand.Item.Locale)
	}
	revs, err := d.ListMemoryRevisions(cand.Item.ID)
	if err != nil {
		t.Fatalf("ListMemoryRevisions: %v", err)
	}
	if len(revs) != 1 {
		t.Fatalf("revisions = %d, want the two rows to share one revision", len(revs))
	}

	second, err := svc.ReflectTask(fx.taskID)
	if err != nil {
		t.Fatalf("second reflection: %v", err)
	}
	if second.Created != 0 {
		t.Fatalf("second reflection created %d, want 0", second.Created)
	}
	if second.Candidates != 2 || second.Skipped != 0 {
		t.Fatalf("second reflection = %+v, want Candidates 2 Skipped 0", second)
	}

	again := findMemoryCandidate(t, d, &company, "Use a shorter executive summary.")
	if again.LiveSources != 2 {
		t.Fatalf("live sources after re-run = %d, want 2", again.LiveSources)
	}
	all, err := d.ListMemoryCandidates(&company)
	if err != nil {
		t.Fatalf("ListMemoryCandidates: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("candidates = %d, want exactly one revision", len(all))
	}
}

func TestReflectTaskRevisionLineage(t *testing.T) {
	d := openReportLearningDB(t)
	fx := newReportLearningTask(t, d, 1)
	company := fx.companyIDs[0]

	snap := saveReportLearningSnapshot(t, d, fx.taskID, "en")
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryCompleteness, "2",
		"Lead with the affected host.", "", 0)
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryCompleteness, "2",
		"Lead with the affected service.", "", 0)

	got, err := New(d).ReflectTask(fx.taskID)
	if err != nil {
		t.Fatalf("reflection: %v", err)
	}
	if got != (ReflectResult{Candidates: 2, Created: 2}) {
		t.Fatalf("reflection = %+v, want Candidates 2 Created 2", got)
	}

	cand := findMemoryCandidate(t, d, &company, "Lead with the affected host.")
	revs, err := d.ListMemoryRevisions(cand.Item.ID)
	if err != nil {
		t.Fatalf("ListMemoryRevisions: %v", err)
	}
	if len(revs) != 2 {
		t.Fatalf("revisions = %d, want 2", len(revs))
	}
	firstContent, _ := NormalizeContent("Lead with the affected host.")
	secondContent, _ := NormalizeContent("Lead with the affected service.")
	if revs[0].Content != firstContent || revs[1].Content != secondContent {
		t.Fatalf("revision contents = %q, %q; want oldest-first", revs[0].Content, revs[1].Content)
	}
	if revs[1].RevisionNo != 2 {
		t.Fatalf("second revision_no = %d, want 2", revs[1].RevisionNo)
	}
	if revs[1].ParentRevisionID == nil || *revs[1].ParentRevisionID != revs[0].ID {
		t.Fatalf("second parent = %v, want %d", revs[1].ParentRevisionID, revs[0].ID)
	}
	if revs[0].ParentRevisionID != nil {
		t.Fatalf("first revision parent = %v, want nil", revs[0].ParentRevisionID)
	}
}

func TestReflectTaskUnavailableAudienceWhenNoScope(t *testing.T) {
	d := openReportLearningDB(t)
	fx := newReportLearningTask(t, d, 0)

	snap := saveReportLearningSnapshot(t, d, fx.taskID, "en")
	content := fmt.Sprintf("Summarize findings for task %s.", fx.taskID)
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryClarity, "2", content, "", 0)

	got, err := New(d).ReflectTask(fx.taskID)
	if err != nil {
		t.Fatalf("reflection: %v", err)
	}
	if got != (ReflectResult{Candidates: 1, Created: 1}) {
		t.Fatalf("reflection = %+v, want Candidates 1 Created 1", got)
	}

	_, digest := NormalizeContent(content)
	itemID, status, reason := memoryRevisionByDigest(t, d, digest)
	cleanupMemoryItem(t, d, itemID)
	if status != db.MemoryStatusQuarantined || reason != "ambiguous_audience" {
		t.Fatalf("status/reason = %q/%q, want quarantined/ambiguous_audience", status, reason)
	}
	item, err := d.GetMemoryItem(itemID)
	if err != nil {
		t.Fatalf("GetMemoryItem: %v", err)
	}
	if item == nil || item.CompanyID != nil {
		t.Fatalf("item = %+v, want non-nil with NULL company", item)
	}

	// A quarantined revision is not an admitted candidate for any audience.
	cands, err := d.ListMemoryCandidates(nil)
	if err != nil {
		t.Fatalf("ListMemoryCandidates(nil): %v", err)
	}
	for _, c := range cands {
		if c.Revision.ContentDigest == digest {
			t.Fatal("quarantined unavailable-audience revision surfaced as a candidate")
		}
	}
}

func TestReflectTaskUnavailableAudienceWhenAmbiguous(t *testing.T) {
	d := openReportLearningDB(t)
	fx := newReportLearningTask(t, d, 2)

	snap := saveReportLearningSnapshot(t, d, fx.taskID, "en")
	content := fmt.Sprintf("Avoid speculation in task %s.", fx.taskID)
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryAccuracy, "incorrect", content, "", 0)

	got, err := New(d).ReflectTask(fx.taskID)
	if err != nil {
		t.Fatalf("reflection: %v", err)
	}
	if got != (ReflectResult{Candidates: 1, Created: 1}) {
		t.Fatalf("reflection = %+v, want Candidates 1 Created 1", got)
	}

	_, digest := NormalizeContent(content)
	itemID, status, reason := memoryRevisionByDigest(t, d, digest)
	cleanupMemoryItem(t, d, itemID)
	if status != db.MemoryStatusQuarantined || reason != "ambiguous_audience" {
		t.Fatalf("status/reason = %q/%q, want quarantined/ambiguous_audience", status, reason)
	}
	item, err := d.GetMemoryItem(itemID)
	if err != nil {
		t.Fatalf("GetMemoryItem: %v", err)
	}
	if item == nil || item.CompanyID != nil {
		t.Fatalf("item = %+v, want non-nil with NULL company", item)
	}

	// Ambiguous scope must not widen to either company.
	for _, company := range fx.companyIDs {
		cands, err := d.ListMemoryCandidates(&company)
		if err != nil {
			t.Fatalf("ListMemoryCandidates(%d): %v", company, err)
		}
		for _, c := range cands {
			if c.Revision.ContentDigest == digest {
				t.Fatalf("ambiguous-audience revision leaked to company %d", company)
			}
		}
	}
}
