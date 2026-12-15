package reportlearning

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// SelectMemoryRevisions is the retrieval half of the fake Store. It records the
// call so tests can assert the normalized filter without a database.
func (f *fakeStore) SelectMemoryRevisions(companyID int64, locale string, sections []string, limit int) ([]*db.MemoryCandidate, error) {
	f.selectCalls++
	f.selectCompany = companyID
	f.selectLocale = locale
	f.selectSections = sections
	f.selectLimit = limit
	return f.selectRevisions, f.selectErr
}

// retrievalCandidate builds one store row. Only the fields the selector reads
// are populated.
func retrievalCandidate(revisionID, itemID int64, section, content string, live int) *db.MemoryCandidate {
	return &db.MemoryCandidate{
		Item: db.MemoryItem{
			ID:       itemID,
			Category: db.FeedbackCategoryAccuracy,
			Section:  section,
			Locale:   "en",
		},
		Revision:    db.MemoryRevision{ID: revisionID, ItemID: itemID, Content: content},
		LiveSources: live,
	}
}

func TestDefaultRetrievalLimits(t *testing.T) {
	want := RetrievalLimits{PerSection: 3, TotalRunes: 1200, MaxItems: 12}
	if got := DefaultRetrievalLimits(); got != want {
		t.Fatalf("DefaultRetrievalLimits() = %+v, want %+v", got, want)
	}
}

// TestRetrieveRankingIsDeterministic feeds the same rows in three different
// orders and expects one identical selection. The expected order pins all three
// tiebreaks: live support descending (id 1 with 2 live sources beats id 3 with
// 1), content length ascending inside a support tier (id 2 and 4, two runes,
// beat id 1's four), and revision id ascending on a full tie (id 2 before id 4).
func TestRetrieveRankingIsDeterministic(t *testing.T) {
	company := int64(7)
	rows := []*db.MemoryCandidate{
		retrievalCandidate(3, 30, db.MemorySectionFindings, "ccc", 1),
		retrievalCandidate(1, 10, db.MemorySectionFindings, "aaaa", 2),
		retrievalCandidate(2, 20, db.MemorySectionFindings, "bb", 2),
		retrievalCandidate(4, 40, db.MemorySectionFindings, "zz", 2),
		retrievalCandidate(5, 50, db.MemorySectionExecutiveSummary, "exec", 1),
	}
	orders := [][]int{
		{0, 1, 2, 3, 4},
		{4, 3, 2, 1, 0},
		{2, 0, 4, 1, 3},
	}
	sections := []string{db.MemorySectionFindings, db.MemorySectionExecutiveSummary}

	var first RetrievalResult
	for i, order := range orders {
		shuffled := make([]*db.MemoryCandidate, len(order))
		for j, k := range order {
			shuffled[j] = rows[k]
		}
		store := &fakeStore{selectRevisions: shuffled}
		got, err := New(store).Retrieve(company, "en", sections, RetrievalLimits{})
		if err != nil {
			t.Fatalf("order %d: Retrieve: %v", i, err)
		}
		if i == 0 {
			first = got
			continue
		}
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("order %d result = %+v, want %+v", i, got, first)
		}
	}

	if want := []int64{2, 4, 1, 3, 5}; !reflect.DeepEqual(first.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", first.IDs(), want)
	}
	if first.Considered != 5 || first.Dropped != 0 || first.Reason != "" {
		t.Fatalf("counts = considered %d, dropped %d, reason %q; want 5, 0, \"\"",
			first.Considered, first.Dropped, first.Reason)
	}
}

func TestRetrievePerSectionLimit(t *testing.T) {
	rows := []*db.MemoryCandidate{
		retrievalCandidate(1, 10, db.MemorySectionFindings, "a", 3),
		retrievalCandidate(2, 20, db.MemorySectionFindings, "b", 2),
		retrievalCandidate(3, 30, db.MemorySectionFindings, "c", 1),
	}
	store := &fakeStore{selectRevisions: rows}
	limits := RetrievalLimits{PerSection: 2}

	got, err := New(store).Retrieve(1, "en", []string{db.MemorySectionFindings}, limits)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if want := []int64{1, 2}; !reflect.DeepEqual(got.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", got.IDs(), want)
	}
	if got.Considered != 3 || got.Dropped != 1 {
		t.Fatalf("considered = %d, dropped = %d; want 3, 1", got.Considered, got.Dropped)
	}
}

func TestRetrieveMaxItemsLimit(t *testing.T) {
	rows := []*db.MemoryCandidate{
		retrievalCandidate(1, 10, db.MemorySectionFindings, "a", 2),
		retrievalCandidate(2, 20, db.MemorySectionFindings, "b", 1),
		retrievalCandidate(3, 30, db.MemorySectionExecutiveSummary, "c", 2),
		retrievalCandidate(4, 40, db.MemorySectionExecutiveSummary, "d", 1),
	}
	store := &fakeStore{selectRevisions: rows}
	limits := RetrievalLimits{MaxItems: 1}
	sections := []string{db.MemorySectionFindings, db.MemorySectionExecutiveSummary}

	got, err := New(store).Retrieve(1, "en", sections, limits)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if want := []int64{1}; !reflect.DeepEqual(got.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", got.IDs(), want)
	}
	if got.Considered != 4 || got.Dropped != 3 {
		t.Fatalf("considered = %d, dropped = %d; want 4, 3", got.Considered, got.Dropped)
	}
}

func TestRetrieveTotalRunesLimit(t *testing.T) {
	rows := []*db.MemoryCandidate{
		retrievalCandidate(1, 10, db.MemorySectionFindings, "12345", 3),
		retrievalCandidate(2, 20, db.MemorySectionFindings, "12345", 2),
		retrievalCandidate(3, 30, db.MemorySectionFindings, "12345678", 1),
	}
	store := &fakeStore{selectRevisions: rows}
	limits := RetrievalLimits{TotalRunes: 10}

	got, err := New(store).Retrieve(1, "en", []string{db.MemorySectionFindings}, limits)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if want := []int64{1, 2}; !reflect.DeepEqual(got.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", got.IDs(), want)
	}
	if got.Considered != 3 || got.Dropped != 1 {
		t.Fatalf("considered = %d, dropped = %d; want 3, 1", got.Considered, got.Dropped)
	}
}

// TestRetrieveOversizedItemSkippedNotTruncated proves a candidate larger than
// the whole rune budget is skipped whole, and a later candidate that fits is
// still selected with its content intact.
func TestRetrieveOversizedItemSkippedNotTruncated(t *testing.T) {
	rows := []*db.MemoryCandidate{
		retrievalCandidate(1, 10, db.MemorySectionFindings, "abcdef", 3),
		retrievalCandidate(2, 20, db.MemorySectionFindings, "ab", 2),
	}
	store := &fakeStore{selectRevisions: rows}
	limits := RetrievalLimits{TotalRunes: 4}

	got, err := New(store).Retrieve(1, "en", []string{db.MemorySectionFindings}, limits)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if want := []int64{2}; !reflect.DeepEqual(got.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", got.IDs(), want)
	}
	if len(got.Selected) != 1 || got.Selected[0].Content != "ab" {
		t.Fatalf("selected = %+v, want only id 2 with content %q", got.Selected, "ab")
	}
	if got.Considered != 2 || got.Dropped != 1 {
		t.Fatalf("considered = %d, dropped = %d; want 2, 1", got.Considered, got.Dropped)
	}
}

func TestRetrieveNonPositiveLimitsAreUnlimited(t *testing.T) {
	rows := []*db.MemoryCandidate{
		retrievalCandidate(1, 10, db.MemorySectionFindings, "1234567890", 1),
		retrievalCandidate(2, 20, db.MemorySectionFindings, "1234567890", 1),
		retrievalCandidate(3, 30, db.MemorySectionExecutiveSummary, "1234567890", 1),
		retrievalCandidate(4, 40, db.MemorySectionExecutiveSummary, "1234567890", 1),
	}
	store := &fakeStore{selectRevisions: rows}
	sections := []string{db.MemorySectionFindings, db.MemorySectionExecutiveSummary}

	got, err := New(store).Retrieve(1, "en", sections, RetrievalLimits{})
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if want := []int64{1, 2, 3, 4}; !reflect.DeepEqual(got.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", got.IDs(), want)
	}
	if got.Dropped != 0 {
		t.Fatalf("dropped = %d, want 0 with unlimited limits", got.Dropped)
	}
}

func TestRetrieveNormalizesSections(t *testing.T) {
	company := int64(9)
	rows := []*db.MemoryCandidate{
		retrievalCandidate(1, 10, db.MemorySectionFindings, "a", 1),
		retrievalCandidate(2, 20, db.MemorySectionExecutiveSummary, "b", 1),
	}
	store := &fakeStore{selectRevisions: rows}
	// Trimmed names are kept, empty and unknown (including a case variant) are
	// dropped, and duplicates collapse to the first occurrence.
	input := []string{" findings ", "", "bogus", "findings", " executive_summary", "Findings"}

	got, err := New(store).Retrieve(company, "en", input, DefaultRetrievalLimits())
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	wantSections := []string{db.MemorySectionFindings, db.MemorySectionExecutiveSummary}
	if !reflect.DeepEqual(store.selectSections, wantSections) {
		t.Fatalf("store sections = %v, want %v", store.selectSections, wantSections)
	}
	if want := []int64{1, 2}; !reflect.DeepEqual(got.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v (normalized section order)", got.IDs(), want)
	}
	if store.selectCalls != 1 || store.selectCompany != company || store.selectLocale != "en" || store.selectLimit != 0 {
		t.Fatalf("store call = {calls %d, company %d, locale %q, limit %d}, want {1, %d, \"en\", 0}",
			store.selectCalls, store.selectCompany, store.selectLocale, store.selectLimit, company)
	}
}

func TestRetrieveAllUnknownSections(t *testing.T) {
	store := &fakeStore{}
	got, err := New(store).Retrieve(1, "en", []string{"nope", " ", "Findings"}, DefaultRetrievalLimits())
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if got.Reason != "no_sections" || len(got.Selected) != 0 {
		t.Fatalf("result = %+v, want empty selection with reason no_sections", got)
	}
	if store.selectCalls != 0 {
		t.Fatalf("store calls = %d, want 0 when no section is valid", store.selectCalls)
	}
}

func TestRetrieveDegenerateInputs(t *testing.T) {
	sections := []string{db.MemorySectionFindings}

	t.Run("no audience", func(t *testing.T) {
		for _, company := range []int64{0, -5} {
			store := &fakeStore{}
			got, err := New(store).Retrieve(company, "en", sections, DefaultRetrievalLimits())
			if err != nil {
				t.Fatalf("company %d: Retrieve: %v", company, err)
			}
			if got.Reason != "no_audience" || len(got.Selected) != 0 {
				t.Fatalf("company %d: result = %+v, want no_audience", company, got)
			}
			if store.selectCalls != 0 {
				t.Fatalf("company %d: store calls = %d, want 0", company, store.selectCalls)
			}
		}
	})

	t.Run("no locale", func(t *testing.T) {
		store := &fakeStore{}
		got, err := New(store).Retrieve(1, "", sections, DefaultRetrievalLimits())
		if err != nil {
			t.Fatalf("Retrieve: %v", err)
		}
		if got.Reason != "no_locale" || len(got.Selected) != 0 {
			t.Fatalf("result = %+v, want no_locale", got)
		}
		if store.selectCalls != 0 {
			t.Fatalf("store calls = %d, want 0", store.selectCalls)
		}
	})

	t.Run("no rows", func(t *testing.T) {
		store := &fakeStore{selectRevisions: []*db.MemoryCandidate{}}
		got, err := New(store).Retrieve(1, "en", sections, DefaultRetrievalLimits())
		if err != nil {
			t.Fatalf("Retrieve: %v", err)
		}
		if len(got.Selected) != 0 || got.Considered != 0 || got.Dropped != 0 || got.Reason != "" {
			t.Fatalf("result = %+v, want empty successful selection", got)
		}
		if store.selectCalls != 1 {
			t.Fatalf("store calls = %d, want 1", store.selectCalls)
		}
	})
}

func TestRetrieveStoreError(t *testing.T) {
	store := &fakeStore{selectErr: errors.New("boom")}
	if _, err := New(store).Retrieve(1, "en", []string{db.MemorySectionFindings}, DefaultRetrievalLimits()); err == nil {
		t.Fatal("Retrieve err = nil, want the store error")
	}
}

// shadowLogger returns a Service whose logs go to buf as one JSON object per
// line, plus buf itself.
func shadowLogger(store Store) (*Service, *bytes.Buffer) {
	var buf bytes.Buffer
	return NewWithLogger(store, slog.New(slog.NewJSONHandler(&buf, nil))), &buf
}

// logLines decodes every non-empty JSON line buf holds. Handlers may emit a
// trailing newline, never content without one.
func logLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range bytes.Split(buf.Bytes(), []byte("\n")) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var line map[string]any
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatalf("log line %q is not JSON: %v", raw, err)
		}
		out = append(out, line)
	}
	return out
}

// logIDs reads the "selected" attribute of a decoded log line as int64s.
func logIDs(t *testing.T, line map[string]any) []int64 {
	t.Helper()
	raw, ok := line["selected"].([]any)
	if !ok {
		t.Fatalf("selected = %#v, want an array", line["selected"])
	}
	out := make([]int64, len(raw))
	for i, v := range raw {
		f, ok := v.(float64)
		if !ok {
			t.Fatalf("selected[%d] = %#v, want a number", i, v)
		}
		out[i] = int64(f)
	}
	return out
}

// A task with no single audience must select nothing and must not query memory;
// ambiguity is a refusal, not a wider search.
func TestShadowSelectAmbiguousAudience(t *testing.T) {
	store := &fakeStore{audience: nil}
	svc, buf := shadowLogger(store)

	got, err := svc.ShadowSelect("42", "en", []string{db.MemorySectionFindings}, DefaultRetrievalLimits())
	if err != nil {
		t.Fatalf("ShadowSelect: %v", err)
	}
	if len(got.Selected) != 0 || got.Considered != 0 || got.Dropped != 0 {
		t.Fatalf("result = %+v, want an empty selection", got)
	}
	if got.Reason != "ambiguous_audience" {
		t.Fatalf("reason = %q, want ambiguous_audience", got.Reason)
	}
	if store.selectCalls != 0 {
		t.Fatalf("memory queried %d times with no audience, want 0", store.selectCalls)
	}
	if len(store.saves) != 0 || store.withdrawCalls != 0 || store.archiveCalls != 0 {
		t.Fatalf("shadow run wrote: saves %d, withdraws %d, archives %d",
			len(store.saves), store.withdrawCalls, store.archiveCalls)
	}

	lines := logLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("logged %d lines, want exactly 1: %v", len(lines), lines)
	}
	if lines[0]["reason"] != "ambiguous_audience" {
		t.Fatalf("logged reason = %#v, want ambiguous_audience", lines[0]["reason"])
	}
	if lines[0]["task_id"] != "42" {
		t.Fatalf("logged task_id = %#v, want 42", lines[0]["task_id"])
	}
	if _, ok := lines[0]["company_id"]; !ok {
		t.Fatalf("ambiguous line has no company_id attribute: %v", lines[0])
	}
}

// A successful shadow run logs exactly one line naming what it chose and the
// counts behind the choice.
func TestShadowSelectLogsSelection(t *testing.T) {
	company := int64(7)
	store := &fakeStore{
		audience: &company,
		selectRevisions: []*db.MemoryCandidate{
			retrievalCandidate(3, 30, db.MemorySectionFindings, "ccc", 1),
			retrievalCandidate(1, 10, db.MemorySectionFindings, "aaaa", 2),
			retrievalCandidate(2, 20, db.MemorySectionFindings, "bb", 2),
			retrievalCandidate(4, 40, db.MemorySectionFindings, "zz", 2),
		},
	}
	svc, buf := shadowLogger(store)

	got, err := svc.ShadowSelect("42", "en", []string{db.MemorySectionFindings}, RetrievalLimits{PerSection: 2})
	if err != nil {
		t.Fatalf("ShadowSelect: %v", err)
	}
	// Ranking: live 2 before live 1; inside live 2, shorter content first, then
	// the lower id. PerSection 2 keeps ids 2 and 4 and drops the rest.
	if want := []int64{2, 4}; !reflect.DeepEqual(got.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", got.IDs(), want)
	}
	if store.selectCalls != 1 || store.selectCompany != company || store.selectLocale != "en" || store.selectLimit != 0 {
		t.Fatalf("store call = {calls %d, company %d, locale %q, limit %d}, want {1, %d, \"en\", 0}",
			store.selectCalls, store.selectCompany, store.selectLocale, store.selectLimit, company)
	}

	lines := logLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("logged %d lines, want exactly 1: %v", len(lines), lines)
	}
	line := lines[0]
	if line["msg"] != shadowSelectMsg {
		t.Fatalf("msg = %#v, want %q", line["msg"], shadowSelectMsg)
	}
	if line["task_id"] != "42" {
		t.Fatalf("task_id = %#v, want 42", line["task_id"])
	}
	if line["company_id"] != float64(company) {
		t.Fatalf("company_id = %#v, want %d", line["company_id"], company)
	}
	if ids := logIDs(t, line); !reflect.DeepEqual(ids, []int64{2, 4}) {
		t.Fatalf("logged selected = %v, want [2 4] in result order", ids)
	}
	if line["considered"] != float64(4) || line["dropped"] != float64(2) {
		t.Fatalf("logged considered/dropped = %#v/%#v, want 4/2", line["considered"], line["dropped"])
	}
	if line["reason"] != "" {
		t.Fatalf("logged reason = %#v, want empty on success", line["reason"])
	}
}

// A store failure propagates unchanged and logs nothing: there is no selection
// to report.
func TestShadowSelectReturnsStoreError(t *testing.T) {
	t.Run("audience", func(t *testing.T) {
		want := errors.New("audience failed")
		store := &fakeStore{audienceErr: want}
		svc, buf := shadowLogger(store)

		if _, err := svc.ShadowSelect("42", "en", []string{db.MemorySectionFindings}, DefaultRetrievalLimits()); !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
		if store.selectCalls != 0 {
			t.Fatalf("memory queried %d times after an audience error", store.selectCalls)
		}
		if lines := logLines(t, buf); len(lines) != 0 {
			t.Fatalf("logged %d lines after an audience error, want 0: %v", len(lines), lines)
		}
	})

	t.Run("selection", func(t *testing.T) {
		want := errors.New("select failed")
		company := int64(7)
		store := &fakeStore{audience: &company, selectErr: want}
		svc, buf := shadowLogger(store)

		if _, err := svc.ShadowSelect("42", "en", []string{db.MemorySectionFindings}, DefaultRetrievalLimits()); !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
		if lines := logLines(t, buf); len(lines) != 0 {
			t.Fatalf("logged %d lines after a select error, want 0: %v", len(lines), lines)
		}
	})
}

// Shadow mode is read-only: a full run queries memory and writes nothing.
func TestShadowSelectIsReadOnly(t *testing.T) {
	company := int64(7)
	store := &fakeStore{
		audience:        &company,
		selectRevisions: []*db.MemoryCandidate{retrievalCandidate(1, 10, db.MemorySectionFindings, "a", 1)},
	}
	svc, _ := shadowLogger(store)

	if _, err := svc.ShadowSelect("42", "en", []string{db.MemorySectionFindings}, DefaultRetrievalLimits()); err != nil {
		t.Fatalf("ShadowSelect: %v", err)
	}
	if store.selectCalls != 1 {
		t.Fatalf("select calls = %d, want 1", store.selectCalls)
	}
	if len(store.saves) != 0 {
		t.Fatalf("shadow run saved %d memory candidates, want 0", len(store.saves))
	}
	if store.withdrawCalls != 0 || store.archiveCalls != 0 {
		t.Fatalf("shadow run called lifecycle: withdraws %d, archives %d, want 0/0",
			store.withdrawCalls, store.archiveCalls)
	}
}
