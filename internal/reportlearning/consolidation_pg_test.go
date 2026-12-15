package reportlearning

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// newConsolidationCompany inserts a uniquely named company; deleting it
// cascades its restricted memory, so fixtures never outlive the test.
func newConsolidationCompany(t *testing.T, d *db.DB) int64 {
	t.Helper()
	tag := pgTestTag("consolidation-company-" + strings.ReplaceAll(t.Name(), "/", "-"))
	var id int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`,
		tag, strings.ToLower(tag)).Scan(&id); err != nil {
		t.Fatalf("insert company: %v", err)
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, id); err != nil {
			t.Errorf("cleanup company %d: %v", id, err)
		}
	})
	return id
}

// consolidationFeedback appends one feedback row (with the snapshot it needs)
// for use as a memory source. Deleting the snapshot cascades the feedback row.
func consolidationFeedback(t *testing.T, d *db.DB) int64 {
	t.Helper()
	taskID := pgTestTag("consolidation-feedback")
	snap := saveReportLearningSnapshot(t, d, taskID, "en")
	return saveReportLearningFeedback(t, d, snap, taskID,
		db.FeedbackCategoryClarity, "2", "consolidation fixture", "", 0)
}

// consolidationSave saves one candidate and arranges item cleanup. Company
// cascade would also remove company-scoped rows; the explicit cleanup covers
// the unavailable audience, which has no company to cascade from.
func consolidationSave(t *testing.T, d *db.DB, in db.MemoryCandidateInput) *db.MemoryCandidateResult {
	t.Helper()
	res, err := d.SaveMemoryCandidate(in)
	if err != nil {
		t.Fatalf("SaveMemoryCandidate: %v", err)
	}
	cleanupMemoryItem(t, d, res.ItemID)
	return res
}

// consolidationInput normalizes content and derives its digest, so distinct
// texts become distinct revisions and repeated text stays one revision.
func consolidationInput(company *int64, category, section, locale, content, status string, feedbackIDs ...int64) db.MemoryCandidateInput {
	normalized, digest := NormalizeContent(content)
	return db.MemoryCandidateInput{
		Category:      category,
		Section:       section,
		Locale:        locale,
		CompanyID:     company,
		Content:       normalized,
		ContentDigest: digest,
		Status:        status,
		CreatedBy:     "tester",
		FeedbackIDs:   feedbackIDs,
	}
}

// addManualMemorySource adds one live manual source to a revision and returns
// its id. Manual sources avoid feedback fixtures for tests that only need
// support, not provenance.
func addManualMemorySource(t *testing.T, d *db.DB, revisionID int64) int64 {
	t.Helper()
	var id int64
	if err := d.QueryRow(`INSERT INTO report_memory_sources(revision_id, source_kind, evidence_ref)
		VALUES ($1, 'manual', $2) RETURNING id`, revisionID, fmt.Sprintf("evidence-%d", revisionID)).Scan(&id); err != nil {
		t.Fatalf("insert manual source for revision %d: %v", revisionID, err)
	}
	return id
}

// reportingCounts is a whole-table census used to prove a preview writes
// nothing.
type reportingCounts struct {
	items, revisions, sources, decisions int
}

func snapshotReportingCounts(t *testing.T, d *db.DB) reportingCounts {
	t.Helper()
	count := func(table string) int {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return n
	}
	return reportingCounts{
		items:     count("report_memory_items"),
		revisions: count("report_memory_revisions"),
		sources:   count("report_memory_sources"),
		decisions: count("report_decisions"),
	}
}

// candidateRevisionIDs returns an audience's candidate/validated revision ids
// in ascending order.
func candidateRevisionIDs(t *testing.T, d *db.DB, company int64) []int64 {
	t.Helper()
	cands, err := d.ListMemoryCandidates(&company)
	if err != nil {
		t.Fatalf("ListMemoryCandidates(%d): %v", company, err)
	}
	ids := make([]int64, 0, len(cands))
	for _, c := range cands {
		ids = append(ids, c.Revision.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// TestConsolidationNearDuplicate proves three paraphrases of one instruction in
// one slot classify as near_duplicate, that the most-supported paraphrase is
// suggested, and that two previews are identical.
func TestConsolidationNearDuplicate(t *testing.T) {
	d := openReportLearningDB(t)
	company := newConsolidationCompany(t, d)

	f1 := consolidationFeedback(t, d)
	f2 := consolidationFeedback(t, d)
	f3 := consolidationFeedback(t, d)
	f4 := consolidationFeedback(t, d)

	const brief = "keep the executive summary brief and concise"
	const short = "keep the executive summary short and concise"
	const plain = "keep the executive summary concise"

	save := func(content string, feedbackIDs ...int64) *db.MemoryCandidateResult {
		return consolidationSave(t, d, consolidationInput(&company,
			db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en-US",
			content, db.MemoryStatusValidated, feedbackIDs...))
	}
	plainRev := save(plain, f1)
	// Two feedback rows with the same digest support one revision twice.
	briefRev := save(brief, f2, f3)
	shortRev := save(short, f4)

	for _, rev := range []*db.MemoryCandidateResult{plainRev, briefRev, shortRev} {
		if rev.ItemID != plainRev.ItemID {
			t.Fatalf("paraphrases landed in items %d/%d, want one slot", rev.ItemID, plainRev.ItemID)
		}
	}

	svc := New(d)
	groups, err := svc.PreviewConsolidation(company)
	if err != nil {
		t.Fatalf("PreviewConsolidation: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want one slot", len(groups))
	}
	group := groups[0]
	if group.Classification != consolidationNearDuplicate {
		t.Fatalf("classification = %q, want near_duplicate", group.Classification)
	}
	if len(group.Members) != 3 {
		t.Fatalf("members = %d, want 3", len(group.Members))
	}
	wantIDs := []int64{plainRev.RevisionID, briefRev.RevisionID, shortRev.RevisionID}
	sort.Slice(wantIDs, func(i, j int) bool { return wantIDs[i] < wantIDs[j] })
	for i, id := range wantIDs {
		if group.Members[i].RevisionID != id {
			t.Fatalf("member order = %+v, want ascending ids %v", group.Members, wantIDs)
		}
	}
	for _, m := range group.Members {
		if m.RevisionID == briefRev.RevisionID && m.LiveSources != 2 {
			t.Fatalf("brief revision live sources = %d, want 2", m.LiveSources)
		}
	}
	wantSuggestion, _ := NormalizeContent(brief)
	if group.SuggestedContent != wantSuggestion {
		t.Fatalf("suggestion = %q, want most-supported %q", group.SuggestedContent, wantSuggestion)
	}

	again, err := svc.PreviewConsolidation(company)
	if err != nil {
		t.Fatalf("second PreviewConsolidation: %v", err)
	}
	if !reflect.DeepEqual(groups, again) {
		t.Fatalf("previews differ:\n first = %#v\nsecond = %#v", groups, again)
	}
}

// TestConsolidationDistinct proves unrelated guidance in one slot stays
// distinct with no suggestion.
func TestConsolidationDistinct(t *testing.T) {
	d := openReportLearningDB(t)
	company := newConsolidationCompany(t, d)

	first := consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"keep the executive summary concise", db.MemoryStatusValidated, consolidationFeedback(t, d)))
	second := consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"cite every finding with a stable reference identifier", db.MemoryStatusValidated, consolidationFeedback(t, d)))
	if first.ItemID != second.ItemID {
		t.Fatalf("items = %d/%d, want one slot", first.ItemID, second.ItemID)
	}

	groups, err := New(d).PreviewConsolidation(company)
	if err != nil {
		t.Fatalf("PreviewConsolidation: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want one slot", len(groups))
	}
	if groups[0].Classification != consolidationDistinct {
		t.Fatalf("classification = %q, want distinct", groups[0].Classification)
	}
	if groups[0].SuggestedContent != "" {
		t.Fatalf("suggestion = %q, want none", groups[0].SuggestedContent)
	}
}

// TestExitGateConflictRequiresReview proves a contradiction in one slot is
// reported as a conflict with no suggestion, and that detecting it merges and
// changes nothing.
func TestExitGateConflictRequiresReview(t *testing.T) {
	d := openReportLearningDB(t)
	company := newConsolidationCompany(t, d)

	negative := consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"do not include technical detail in the executive summary",
		db.MemoryStatusValidated, consolidationFeedback(t, d)))
	positive := consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"include technical detail in the executive summary",
		db.MemoryStatusValidated, consolidationFeedback(t, d)))
	if negative.ItemID != positive.ItemID {
		t.Fatalf("items = %d/%d, want one slot", negative.ItemID, positive.ItemID)
	}

	before := snapshotReportingCounts(t, d)
	groups, err := New(d).PreviewConsolidation(company)
	if err != nil {
		t.Fatalf("PreviewConsolidation: %v", err)
	}
	after := snapshotReportingCounts(t, d)
	if before != after {
		t.Fatalf("counts changed by preview: before %+v, after %+v", before, after)
	}

	if len(groups) != 1 {
		t.Fatalf("groups = %d, want one slot", len(groups))
	}
	if groups[0].Classification != consolidationConflict {
		t.Fatalf("classification = %q, want conflict", groups[0].Classification)
	}
	if groups[0].SuggestedContent != "" {
		t.Fatalf("conflict has suggestion %q; a contradiction needs review", groups[0].SuggestedContent)
	}
	if len(groups[0].Members) != 2 {
		t.Fatalf("members = %d, want both revisions", len(groups[0].Members))
	}
}

// TestPreviewConsolidationIsReadOnly proves a preview changes no item,
// revision, source or decision row.
func TestPreviewConsolidationIsReadOnly(t *testing.T) {
	d := openReportLearningDB(t)
	company := newConsolidationCompany(t, d)

	consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"keep the executive summary concise", db.MemoryStatusValidated, consolidationFeedback(t, d)))
	consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"keep the executive summary brief and concise", db.MemoryStatusCandidate, consolidationFeedback(t, d)))

	before := snapshotReportingCounts(t, d)
	groups, err := New(d).PreviewConsolidation(company)
	if err != nil {
		t.Fatalf("PreviewConsolidation: %v", err)
	}
	after := snapshotReportingCounts(t, d)
	if before != after {
		t.Fatalf("counts changed by preview: before %+v, after %+v", before, after)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want one slot", len(groups))
	}
}

// TestExitGateIdempotentReprocessing reflects the same task twice: the candidate
// revision set is identical and the second pass creates nothing.
func TestExitGateIdempotentReprocessing(t *testing.T) {
	d := openReportLearningDB(t)
	fx := newReportLearningTask(t, d, 1)
	company := fx.companyIDs[0]

	snap := saveReportLearningSnapshot(t, d, fx.taskID, "en")
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryClarity, "2",
		"Lead with the affected host.", "", 0)
	saveReportLearningFeedback(t, d, snap, fx.taskID, db.FeedbackCategoryClarity, "2",
		"Name the affected endpoint.", "", 0)

	svc := New(d)
	first, err := svc.ReflectTask(fx.taskID)
	if err != nil {
		t.Fatalf("first reflection: %v", err)
	}
	if first != (ReflectResult{Candidates: 2, Created: 2}) {
		t.Fatalf("first reflection = %+v, want Candidates 2 Created 2", first)
	}
	firstIDs := candidateRevisionIDs(t, d, company)
	if len(firstIDs) != 2 {
		t.Fatalf("candidate revisions = %d, want 2", len(firstIDs))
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
	secondIDs := candidateRevisionIDs(t, d, company)
	if !reflect.DeepEqual(firstIDs, secondIDs) {
		t.Fatalf("candidate set changed: first %v, second %v", firstIDs, secondIDs)
	}
}

// TestExitGateCandidatesNeverEnterProduction seeds every revision state and
// proves eligibility is exactly the validated, live-source, available-audience
// revision.
func TestExitGateCandidatesNeverEnterProduction(t *testing.T) {
	d := openReportLearningDB(t)
	company := newConsolidationCompany(t, d)

	seed := func(content, status string, withSource bool) *db.MemoryCandidateResult {
		res := consolidationSave(t, d, consolidationInput(&company,
			db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
			content, status))
		if withSource {
			addManualMemorySource(t, d, res.RevisionID)
		}
		return res
	}

	validated := seed("keep the executive summary concise", db.MemoryStatusValidated, true)
	candidate := seed("keep the executive summary short", db.MemoryStatusCandidate, true)
	quarantined := seed("keep the executive summary terse", db.MemoryStatusQuarantined, true)
	suspended := seed("keep the executive summary tight", db.MemoryStatusSuspended, true)
	archived := seed("keep the executive summary compact", db.MemoryStatusArchived, true)
	withdrawn := seed("keep the executive summary brief", db.MemoryStatusValidated, false)
	withdrawnSource := addManualMemorySource(t, d, withdrawn.RevisionID)
	if _, err := d.Exec(`UPDATE report_memory_sources
		SET withdrawn_at=now(), withdrawal_reason='retracted' WHERE id=$1`, withdrawnSource); err != nil {
		t.Fatalf("withdraw seeded source: %v", err)
	}

	// An unavailable audience is quarantined rather than widened to global.
	unavailable := consolidationSave(t, d, consolidationInput(nil,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"keep the executive summary unavailable", db.MemoryStatusValidated))
	addManualMemorySource(t, d, unavailable.RevisionID)

	eligible, err := d.EligibleMemoryRevisions(company)
	if err != nil {
		t.Fatalf("EligibleMemoryRevisions: %v", err)
	}
	if len(eligible) != 1 {
		t.Fatalf("eligible = %d rows, want only the validated live-source row: %+v", len(eligible), eligible)
	}
	if eligible[0].Revision.ID != validated.RevisionID {
		t.Fatalf("eligible revision = %d, want %d", eligible[0].Revision.ID, validated.RevisionID)
	}
	if eligible[0].Item.CompanyID == nil || *eligible[0].Item.CompanyID != company {
		t.Fatalf("eligible audience = %+v, want company %d", eligible[0].Item.CompanyID, company)
	}
	if eligible[0].LiveSources < 1 {
		t.Fatalf("eligible revision has no live source: %+v", eligible[0])
	}

	forbidden := map[int64]string{
		candidate.RevisionID:   "candidate",
		quarantined.RevisionID: "quarantined",
		suspended.RevisionID:   "suspended",
		archived.RevisionID:    "archived",
		withdrawn.RevisionID:   "validated without a live source",
		unavailable.RevisionID: "unavailable audience",
	}
	for _, got := range eligible {
		if label, bad := forbidden[got.Revision.ID]; bad {
			t.Fatalf("ineligible %s revision %d was eligible", label, got.Revision.ID)
		}
		if got.Item.CompanyID == nil {
			t.Fatalf("unavailable-audience revision %d was eligible", got.Revision.ID)
		}
	}

	item, err := d.GetMemoryItem(unavailable.ItemID)
	if err != nil {
		t.Fatalf("GetMemoryItem: %v", err)
	}
	if item == nil || item.CompanyID != nil {
		t.Fatalf("unavailable item = %+v, want non-nil with NULL company", item)
	}
}

// TestExitGateScopeDeletionCannotWiden deletes a company and proves its memory
// is gone rather than re-homed to the unavailable audience.
func TestExitGateScopeDeletionCannotWiden(t *testing.T) {
	d := openReportLearningDB(t)
	company := newConsolidationCompany(t, d)
	locale := fmt.Sprintf("zz-%s", pgTestTag("scope"))

	res := consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, locale,
		"keep the executive summary concise", db.MemoryStatusValidated))
	addManualMemorySource(t, d, res.RevisionID)

	if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, company); err != nil {
		t.Fatalf("delete company: %v", err)
	}

	// (a) the item is gone, and nothing with this unique locale survived.
	var items int
	if err := d.QueryRow(`SELECT count(*) FROM report_memory_items WHERE id=$1`, res.ItemID).Scan(&items); err != nil {
		t.Fatalf("count item: %v", err)
	}
	if items != 0 {
		t.Fatalf("item %d survived its company", res.ItemID)
	}

	// (b) the deleted company has no eligible memory.
	eligible, err := d.EligibleMemoryRevisions(company)
	if err != nil {
		t.Fatalf("EligibleMemoryRevisions: %v", err)
	}
	if len(eligible) != 0 {
		t.Fatalf("eligible after company delete = %+v, want none", eligible)
	}

	// (c) no row with the deleted scope's unique locale was re-homed to NULL.
	unavailable, err := d.ListMemoryCandidates(nil)
	if err != nil {
		t.Fatalf("ListMemoryCandidates(nil): %v", err)
	}
	for _, c := range unavailable {
		if c.Item.Locale == locale {
			t.Fatalf("deleted scope's memory reappeared with a NULL audience: %+v", c.Item)
		}
	}
	var rehomed int
	if err := d.QueryRow(`SELECT count(*) FROM report_memory_items WHERE locale=$1 AND company_id IS NULL`, locale).Scan(&rehomed); err != nil {
		t.Fatalf("count rehomed items: %v", err)
	}
	if rehomed != 0 {
		t.Fatalf("%d items with locale %q survived with a NULL audience", rehomed, locale)
	}
}

// TestExitGateConsolidationPreservesLineage previews, withdraws and archives a
// child revision, then proves both revisions and their parent link survive.
func TestExitGateConsolidationPreservesLineage(t *testing.T) {
	d := openReportLearningDB(t)
	company := newConsolidationCompany(t, d)

	parent := consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"Lead with the affected host.", db.MemoryStatusValidated))
	addManualMemorySource(t, d, parent.RevisionID)
	child := consolidationSave(t, d, consolidationInput(&company,
		db.FeedbackCategoryClarity, db.MemorySectionExecutiveSummary, "en",
		"Lead with the affected service.", db.MemoryStatusValidated))
	cleanupMemoryDecisions(t, d, child.RevisionID)
	addManualMemorySource(t, d, child.RevisionID)

	if parent.ItemID != child.ItemID {
		t.Fatalf("items = %d/%d, want one slot", parent.ItemID, child.ItemID)
	}
	revs, err := d.ListMemoryRevisions(parent.ItemID)
	if err != nil {
		t.Fatalf("ListMemoryRevisions: %v", err)
	}
	if len(revs) != 2 {
		t.Fatalf("revisions = %d, want 2", len(revs))
	}
	if revs[1].ID != child.RevisionID || revs[1].ParentRevisionID == nil || *revs[1].ParentRevisionID != parent.RevisionID {
		t.Fatalf("child lineage = id %d parent %v, want %d -> %d",
			revs[1].ID, revs[1].ParentRevisionID, child.RevisionID, parent.RevisionID)
	}

	svc := New(d)
	groups, err := svc.PreviewConsolidation(company)
	if err != nil {
		t.Fatalf("PreviewConsolidation: %v", err)
	}
	if len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("preview = %+v, want one slot with both revisions", groups)
	}

	sources, err := d.ListMemorySources(child.RevisionID)
	if err != nil {
		t.Fatalf("ListMemorySources: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("child sources = %d, want 1", len(sources))
	}
	if err := svc.WithdrawSource(sources[0].ID, "reviewer retracted", "tester"); err != nil {
		t.Fatalf("WithdrawSource: %v", err)
	}
	if err := svc.ArchiveRevision(child.RevisionID, "retire the superseded revision", "tester"); err != nil {
		t.Fatalf("ArchiveRevision: %v", err)
	}

	after, err := d.ListMemoryRevisions(parent.ItemID)
	if err != nil {
		t.Fatalf("ListMemoryRevisions after lifecycle: %v", err)
	}
	if len(after) != 2 {
		t.Fatalf("revisions after withdrawal/archival = %d, want both kept", len(after))
	}
	childAfter := after[1]
	if childAfter.ID != child.RevisionID {
		t.Fatalf("revision order changed: %+v", after)
	}
	if childAfter.ParentRevisionID == nil || *childAfter.ParentRevisionID != parent.RevisionID {
		t.Fatalf("child parent after archival = %v, want %d", childAfter.ParentRevisionID, parent.RevisionID)
	}
	if childAfter.Status != db.MemoryStatusArchived {
		t.Fatalf("child status = %q, want archived", childAfter.Status)
	}

	decs, err := d.ListReportDecisions(db.MemoryDecisionSubjectRevision, child.RevisionID)
	if err != nil {
		t.Fatalf("ListReportDecisions: %v", err)
	}
	if len(decs) != 2 {
		t.Fatalf("decisions = %d, want suspend then archive", len(decs))
	}
	if decs[0].Action != db.MemoryDecisionSuspend || decs[1].Action != db.MemoryDecisionArchive {
		t.Fatalf("decision actions = %q,%q, want %q,%q",
			decs[0].Action, decs[1].Action, db.MemoryDecisionSuspend, db.MemoryDecisionArchive)
	}
}
