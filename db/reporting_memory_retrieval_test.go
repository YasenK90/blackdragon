package db

// Integration tests for scoped reporting-memory retrieval (migration 0041 and
// SelectMemoryRevisions): the Phase 4 selector's only read. They pin the
// approved bar — validated, live source, exact audience, exact locale, exact
// sections — and the total ordering the selector relies on.

import (
	"database/sql"
	"sort"
	"strings"
	"testing"
)

// retrievalInput is memoryInput with an explicit locale; the Phase 3 helper
// leaves locale empty, which SelectMemoryRevisions rejects by design.
func retrievalInput(company *int64, section, locale, digest, status string, feedbackIDs ...int64) MemoryCandidateInput {
	in := memoryInput(company, FeedbackCategoryClarity, section, digest, status, feedbackIDs...)
	in.Locale = locale
	return in
}

func withdrawMemoryAssistantSource(t *testing.T, d *DB, revisionID int64) {
	t.Helper()
	if _, err := d.Exec(`UPDATE report_memory_sources SET withdrawn_at=now(), withdrawal_reason='retracted'
		WHERE revision_id=$1 AND withdrawn_at IS NULL`, revisionID); err != nil {
		t.Fatalf("withdraw source: %v", err)
	}
}

func selectRevisionIDs(t *testing.T, got []*MemoryCandidate) []int64 {
	t.Helper()
	ids := make([]int64, len(got))
	for i, c := range got {
		ids[i] = c.Revision.ID
	}
	return ids
}

func TestSelectMemoryRevisionsEligibleOnly(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	valid := saveMemoryCandidate(t, d, retrievalInput(&company, MemorySectionFindings, "en", "ret-valid", MemoryStatusValidated, feedback))
	for _, status := range []string{
		MemoryStatusCandidate, MemoryStatusQuarantined, MemoryStatusRejected,
		MemoryStatusSuspended, MemoryStatusArchived,
	} {
		saveMemoryCandidate(t, d, retrievalInput(&company, MemorySectionFindings, "en", "ret-status-"+status, status, feedback))
	}
	withdrawn := saveMemoryCandidate(t, d, retrievalInput(&company, MemorySectionFindings, "en", "ret-withdrawn", MemoryStatusValidated, feedback))
	withdrawMemoryAssistantSource(t, d, withdrawn.RevisionID)

	got, err := d.SelectMemoryRevisions(company, "en", []string{MemorySectionFindings}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Revision.ID != valid.RevisionID {
		t.Fatalf("selected = %v, want only revision %d", selectRevisionIDs(t, got), valid.RevisionID)
	}
	if got[0].Revision.Status != MemoryStatusValidated || got[0].LiveSources != 1 {
		t.Fatalf("selected candidate = %+v, want validated with 1 live source", got[0])
	}
	if got[0].Item.CompanyID == nil || *got[0].Item.CompanyID != company || got[0].Item.Locale != "en" {
		t.Fatalf("selected item = %+v, want company %d locale en", got[0].Item, company)
	}
}

func TestSelectMemoryRevisionsAudience(t *testing.T) {
	d := openMemoryTestDB(t)
	companyA := createMemoryCompany(t, d)
	companyB := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	mine := saveMemoryCandidate(t, d, retrievalInput(&companyA, MemorySectionRemediation, "en", "ret-aud-mine", MemoryStatusValidated, feedback))
	saveMemoryCandidate(t, d, retrievalInput(&companyB, MemorySectionRemediation, "en", "ret-aud-other", MemoryStatusValidated, feedback))
	saveMemoryCandidate(t, d, retrievalInput(nil, MemorySectionRemediation, "en", "ret-aud-null", MemoryStatusValidated, feedback))

	got, err := d.SelectMemoryRevisions(companyA, "en", []string{MemorySectionRemediation}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Revision.ID != mine.RevisionID {
		t.Fatalf("selected = %v, want only revision %d", selectRevisionIDs(t, got), mine.RevisionID)
	}
	for _, c := range got {
		if c.Item.CompanyID == nil || *c.Item.CompanyID != companyA {
			t.Fatalf("another audience leaked: %+v", c.Item)
		}
	}
}

func TestSelectMemoryRevisionsExactFilters(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	enFindings := saveMemoryCandidate(t, d, retrievalInput(&company, MemorySectionFindings, "en", "ret-filter-en", MemoryStatusValidated, feedback))
	saveMemoryCandidate(t, d, retrievalInput(&company, MemorySectionFindings, "fr", "ret-filter-fr", MemoryStatusValidated, feedback))
	saveMemoryCandidate(t, d, retrievalInput(&company, MemorySectionAppendix, "en", "ret-filter-appendix", MemoryStatusValidated, feedback))

	got, err := d.SelectMemoryRevisions(company, "en", []string{MemorySectionFindings}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Revision.ID != enFindings.RevisionID {
		t.Fatalf("selected = %v, want only revision %d", selectRevisionIDs(t, got), enFindings.RevisionID)
	}

	// Both requested sections return, still filtered to locale en.
	both, err := d.SelectMemoryRevisions(company, "en", []string{MemorySectionFindings, MemorySectionAppendix}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(both) != 2 {
		t.Fatalf("two-section selection = %v, want 2", selectRevisionIDs(t, both))
	}
	for _, c := range both {
		if c.Item.Locale != "en" {
			t.Fatalf("locale filter leaked: %+v", c.Item)
		}
		if c.Item.Section != MemorySectionFindings && c.Item.Section != MemorySectionAppendix {
			t.Fatalf("section filter leaked: %+v", c.Item)
		}
	}
}

func TestSelectMemoryRevisionsOrdering(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	// Insert in an order that is neither section order nor revision-id order.
	type seeded struct {
		section string
		id      int64
	}
	var want []seeded
	add := func(section, digest string) {
		res := saveMemoryCandidate(t, d, retrievalInput(&company, section, "en", digest, MemoryStatusValidated, feedback))
		want = append(want, seeded{section: section, id: res.RevisionID})
	}
	add(MemorySectionMethodology, "ret-order-1")
	add(MemorySectionAppendix, "ret-order-2")
	add(MemorySectionFindings, "ret-order-3")
	add(MemorySectionAppendix, "ret-order-4")
	add(MemorySectionMethodology, "ret-order-5")

	sections := []string{MemorySectionMethodology, MemorySectionAppendix, MemorySectionFindings}
	got, err := d.SelectMemoryRevisions(company, "en", sections, 0)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(want, func(i, j int) bool {
		if want[i].section != want[j].section {
			return want[i].section < want[j].section
		}
		return want[i].id < want[j].id
	})
	wantIDs := make([]int64, len(want))
	for i, s := range want {
		wantIDs[i] = s.id
	}
	gotIDs := selectRevisionIDs(t, got)
	if len(gotIDs) != len(wantIDs) {
		t.Fatalf("selected %d rows, want %d", len(gotIDs), len(wantIDs))
	}
	for i := range wantIDs {
		if gotIDs[i] != wantIDs[i] {
			t.Fatalf("order = %v, want %v", gotIDs, wantIDs)
		}
	}
}

func TestSelectMemoryRevisionsLimit(t *testing.T) {
	d := openMemoryTestDB(t)
	company := createMemoryCompany(t, d)
	feedback := createMemoryFeedback(t, d)

	var seededIDs []int64
	for _, digest := range []string{"ret-limit-1", "ret-limit-2", "ret-limit-3", "ret-limit-4", "ret-limit-5"} {
		res := saveMemoryCandidate(t, d, retrievalInput(&company, MemorySectionCompliance, "en", digest, MemoryStatusValidated, feedback))
		seededIDs = append(seededIDs, res.RevisionID)
	}

	two, err := d.SelectMemoryRevisions(company, "en", []string{MemorySectionCompliance}, 2)
	if err != nil {
		t.Fatal(err)
	}
	gotTwo := selectRevisionIDs(t, two)
	if len(gotTwo) != 2 || gotTwo[0] != seededIDs[0] || gotTwo[1] != seededIDs[1] {
		t.Fatalf("limit 2 = %v, want the first two %v", gotTwo, seededIDs[:2])
	}

	// A non-positive limit and an oversized limit both behave like the 200 cap;
	// with fewer than 200 seeded rows that is every row, in the same order.
	all, err := d.SelectMemoryRevisions(company, "en", []string{MemorySectionCompliance}, 0)
	if err != nil {
		t.Fatal(err)
	}
	capped, err := d.SelectMemoryRevisions(company, "en", []string{MemorySectionCompliance}, 200)
	if err != nil {
		t.Fatal(err)
	}
	huge, err := d.SelectMemoryRevisions(company, "en", []string{MemorySectionCompliance}, 999)
	if err != nil {
		t.Fatal(err)
	}
	gotAll, gotCapped, gotHuge := selectRevisionIDs(t, all), selectRevisionIDs(t, capped), selectRevisionIDs(t, huge)
	if len(gotAll) != len(seededIDs) {
		t.Fatalf("limit 0 = %v, want all %d", gotAll, len(seededIDs))
	}
	if len(gotCapped) != len(gotAll) || len(gotHuge) != len(gotAll) {
		t.Fatalf("limits 200/999 = %d/%d rows, want %d", len(gotCapped), len(gotHuge), len(gotAll))
	}
	for i := range gotAll {
		if gotCapped[i] != gotAll[i] || gotHuge[i] != gotAll[i] {
			t.Fatalf("cap ordering differs: 0=%v 200=%v 999=%v", gotAll, gotCapped, gotHuge)
		}
	}
}

func TestSelectMemoryRevisionsDegenerateInputs(t *testing.T) {
	d := openMemoryTestDB(t)

	for _, tc := range []struct {
		name     string
		company  int64
		locale   string
		sections []string
	}{
		{"zero company", 0, "en", []string{MemorySectionFindings}},
		{"negative company", -1, "en", []string{MemorySectionFindings}},
		{"empty locale", 1, "", []string{MemorySectionFindings}},
		{"nil sections", 1, "en", nil},
		{"empty sections", 1, "en", []string{}},
	} {
		got, err := d.SelectMemoryRevisions(tc.company, tc.locale, tc.sections, 0)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(got) != 0 {
			t.Fatalf("%s: returned %d rows, want 0", tc.name, len(got))
		}
	}
}

func TestMemoryRetrievalIndex(t *testing.T) {
	d := openMemoryTestDB(t)

	var indexdef string
	err := d.QueryRow(`SELECT indexdef FROM pg_indexes
		WHERE schemaname = current_schema()
		  AND tablename = 'report_memory_items'
		  AND indexname = 'idx_report_memory_items_audience'`).Scan(&indexdef)
	if err == sql.ErrNoRows {
		t.Fatal("idx_report_memory_items_audience missing after migration 0041")
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"(company_id, section, locale)", "WHERE (company_id IS NOT NULL)"} {
		if !strings.Contains(indexdef, want) {
			t.Fatalf("index definition %q does not contain %q", indexdef, want)
		}
	}
}
