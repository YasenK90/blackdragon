package reportlearning

import (
	"errors"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
)

// fakeStore is an in-memory Store. Reflection unit tests never touch a database.
type fakeStore struct {
	feedback      []*db.ReportFeedback
	feedbackErr   error
	snapshots     map[int64]*db.ReportSnapshot
	snapshotErr   error
	audience      *int64
	audienceErr   error
	result        *db.MemoryCandidateResult
	saveErr       error
	saves         []db.MemoryCandidateInput
	candidates    []*db.MemoryCandidate
	candidatesErr error

	// Retrieval fields. SelectMemoryRevisions is defined in retrieval_test.go.
	selectRevisions []*db.MemoryCandidate
	selectErr       error
	selectCalls     int
	selectCompany   int64
	selectLocale    string
	selectSections  []string
	selectLimit     int

	// Lifecycle call counters, so shadow-selection tests can prove the run
	// touched no row.
	withdrawCalls int
	archiveCalls  int
}

func (f *fakeStore) ListTaskReportFeedback(string) ([]*db.ReportFeedback, error) {
	return f.feedback, f.feedbackErr
}

func (f *fakeStore) GetReportSnapshot(id int64) (*db.ReportSnapshot, error) {
	if f.snapshotErr != nil {
		return nil, f.snapshotErr
	}
	return f.snapshots[id], nil
}

func (f *fakeStore) ReportTaskAudience(string) (*int64, error) {
	return f.audience, f.audienceErr
}

func (f *fakeStore) SaveMemoryCandidate(in db.MemoryCandidateInput) (*db.MemoryCandidateResult, error) {
	if f.saveErr != nil {
		return nil, f.saveErr
	}
	f.saves = append(f.saves, in)
	if f.result != nil {
		return f.result, nil
	}
	return &db.MemoryCandidateResult{ItemID: 1, RevisionID: 1, CreatedItem: true, CreatedRevision: true}, nil
}

func (f *fakeStore) ListMemoryCandidates(*int64) ([]*db.MemoryCandidate, error) {
	return f.candidates, f.candidatesErr
}

// Lifecycle methods are stubs: reflection unit tests do not exercise them. The
// lifecycle integration tests use *db.DB.
func (f *fakeStore) WithdrawMemorySource(int64, string, string) (int64, bool, error) {
	f.withdrawCalls++
	return 0, false, nil
}

func (f *fakeStore) ArchiveMemoryRevision(int64, string, string) error {
	f.archiveCalls++
	return nil
}

func (f *fakeStore) ArchivalCandidates(time.Time) ([]*db.MemoryRevision, error) {
	return nil, nil
}

func int64ptr(v int64) *int64 { return &v }

func feedbackRow(id int64, category, verdict, correction, reason string) *db.ReportFeedback {
	return &db.ReportFeedback{
		ID:         id,
		SnapshotID: 1,
		TaskID:     "1",
		Reviewer:   "tester",
		Source:     db.FeedbackSourceHuman,
		Category:   category,
		Verdict:    verdict,
		Correction: correction,
		Reason:     reason,
	}
}

func TestReflectTaskSkipsNonProblemFeedback(t *testing.T) {
	store := &fakeStore{
		audience: int64ptr(7),
		feedback: []*db.ReportFeedback{
			feedbackRow(1, db.FeedbackCategoryAccuracy, "correct", "Ignore this correction.", ""),
			feedbackRow(2, db.FeedbackCategoryAccuracy, "uncertain", "Ignore this correction.", ""),
			feedbackRow(3, db.FeedbackCategoryCompliance, "pass", "Ignore this correction.", ""),
			feedbackRow(4, db.FeedbackCategoryCompliance, "unknown", "Ignore this correction.", ""),
			feedbackRow(5, db.FeedbackCategorySensitive, "absent", "Ignore this correction.", ""),
			feedbackRow(6, db.FeedbackCategorySensitive, "unknown", "Ignore this correction.", ""),
			feedbackRow(7, db.FeedbackCategoryClarity, "3", "Ignore this correction.", ""),
			feedbackRow(8, db.FeedbackCategoryClarity, "5", "Ignore this correction.", ""),
			feedbackRow(9, db.FeedbackCategoryCompleteness, "4", "Ignore this correction.", ""),
			feedbackRow(10, db.FeedbackCategoryEvidence, "3", "Ignore this correction.", ""),
			feedbackRow(11, db.FeedbackCategoryRemediation, "5", "Ignore this correction.", ""),
			feedbackRow(12, db.FeedbackCategoryPresentation, "3", "Ignore this correction.", ""),
		},
	}

	got, err := New(store).ReflectTask("1")
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	want := ReflectResult{Skipped: len(store.feedback)}
	if got != want {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
	if len(store.saves) != 0 {
		t.Fatalf("saved %d candidates for passing feedback, want 0", len(store.saves))
	}
}

func TestReflectTaskCreatesValidatedCandidate(t *testing.T) {
	company := int64(7)
	row := feedbackRow(5, db.FeedbackCategoryAccuracy, "incorrect", "Name the affected endpoint.", "")
	row.SnapshotID = 11
	store := &fakeStore{
		audience:  &company,
		snapshots: map[int64]*db.ReportSnapshot{11: {ID: 11, Locale: "en-US"}},
		feedback:  []*db.ReportFeedback{row},
	}

	got, err := New(store).ReflectTask("1")
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	if got != (ReflectResult{Candidates: 1, Created: 1}) {
		t.Fatalf("result = %+v, want Candidates 1 Created 1", got)
	}
	if len(store.saves) != 1 {
		t.Fatalf("saves = %d, want 1", len(store.saves))
	}
	in := store.saves[0]
	normalized, digest := NormalizeContent(row.Correction)
	if in.Category != db.FeedbackCategoryAccuracy {
		t.Errorf("category = %q", in.Category)
	}
	if in.Section != db.MemorySectionExecutiveSummary {
		t.Errorf("section = %q, want executive_summary", in.Section)
	}
	if in.Locale != "en-US" {
		t.Errorf("locale = %q, want en-US", in.Locale)
	}
	if in.CompanyID == nil || *in.CompanyID != company {
		t.Errorf("company = %v, want %d", in.CompanyID, company)
	}
	if in.Content != normalized || in.ContentDigest != digest {
		t.Errorf("content/digest = %q/%q, want %q/%q", in.Content, in.ContentDigest, normalized, digest)
	}
	if in.Status != db.MemoryStatusValidated || in.AdmissionReason != "" {
		t.Errorf("status/reason = %q/%q, want validated/empty", in.Status, in.AdmissionReason)
	}
	if in.CreatedBy != "reflection" {
		t.Errorf("created by = %q, want reflection", in.CreatedBy)
	}
	if len(in.FeedbackIDs) != 1 || in.FeedbackIDs[0] != row.ID {
		t.Errorf("feedback ids = %v, want [%d]", in.FeedbackIDs, row.ID)
	}
}

func TestReflectTaskUsesReasonWhenCorrectionEmpty(t *testing.T) {
	store := &fakeStore{
		audience: int64ptr(1),
		feedback: []*db.ReportFeedback{
			feedbackRow(1, db.FeedbackCategoryClarity, "2", "   ", "Mention the supporting evidence."),
		},
	}

	got, err := New(store).ReflectTask("1")
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	if got != (ReflectResult{Candidates: 1, Created: 1}) {
		t.Fatalf("result = %+v", got)
	}
	normalized, _ := NormalizeContent("Mention the supporting evidence.")
	if store.saves[0].Content != normalized {
		t.Fatalf("content = %q, want reason %q", store.saves[0].Content, normalized)
	}
}

func TestReflectTaskSkipsEmptyContent(t *testing.T) {
	store := &fakeStore{
		audience: int64ptr(1),
		feedback: []*db.ReportFeedback{
			feedbackRow(1, db.FeedbackCategoryClarity, "2", "  ", "\n\t"),
		},
	}

	got, err := New(store).ReflectTask("1")
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	if got != (ReflectResult{Skipped: 1}) {
		t.Fatalf("result = %+v, want one skipped row", got)
	}
	if len(store.saves) != 0 {
		t.Fatalf("saved %d candidates with empty content", len(store.saves))
	}
}

func TestReflectTaskNilAudienceQuarantines(t *testing.T) {
	store := &fakeStore{
		audience: nil,
		feedback: []*db.ReportFeedback{
			feedbackRow(1, db.FeedbackCategoryClarity, "2", "Prefer active voice.", ""),
		},
	}

	got, err := New(store).ReflectTask("1")
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	if got != (ReflectResult{Candidates: 1, Created: 1}) {
		t.Fatalf("result = %+v", got)
	}
	in := store.saves[0]
	if in.CompanyID != nil {
		t.Fatalf("company = %d, want nil (unavailable audience must never widen)", *in.CompanyID)
	}
	if in.Status != db.MemoryStatusQuarantined || in.AdmissionReason != "ambiguous_audience" {
		t.Fatalf("status/reason = %q/%q, want quarantined/ambiguous_audience", in.Status, in.AdmissionReason)
	}
}

func TestReflectTaskPreservesQuarantineReason(t *testing.T) {
	store := &fakeStore{
		audience: int64ptr(1),
		feedback: []*db.ReportFeedback{
			feedbackRow(1, db.FeedbackCategoryEvidence, "1", "See http://evil.test/report for details.", ""),
		},
	}

	if _, err := New(store).ReflectTask("1"); err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	in := store.saves[0]
	if in.Status != db.MemoryStatusQuarantined || in.AdmissionReason != "sensitive_value" {
		t.Fatalf("status/reason = %q/%q, want quarantined/sensitive_value", in.Status, in.AdmissionReason)
	}
}

func TestReflectTaskProcessesAscendingID(t *testing.T) {
	// The store's newest-first order must not determine revision numbering.
	store := &fakeStore{
		audience: int64ptr(1),
		feedback: []*db.ReportFeedback{
			feedbackRow(3, db.FeedbackCategoryClarity, "2", "Third guidance.", ""),
			feedbackRow(1, db.FeedbackCategoryClarity, "2", "First guidance.", ""),
			feedbackRow(2, db.FeedbackCategoryClarity, "2", "Second guidance.", ""),
		},
	}

	got, err := New(store).ReflectTask("1")
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	if got != (ReflectResult{Candidates: 3, Created: 3}) {
		t.Fatalf("result = %+v", got)
	}
	want := []int64{1, 2, 3}
	if len(store.saves) != len(want) {
		t.Fatalf("saves = %d, want %d", len(store.saves), len(want))
	}
	seen := make([]int64, 0, len(store.saves))
	for _, in := range store.saves {
		seen = append(seen, in.FeedbackIDs[0])
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("save order = %v, want ascending ids %v", seen, want)
		}
	}
}

func TestReflectTaskCountsOnlyCreated(t *testing.T) {
	store := &fakeStore{
		audience: int64ptr(1),
		result:   &db.MemoryCandidateResult{ItemID: 1, RevisionID: 1},
		feedback: []*db.ReportFeedback{
			feedbackRow(1, db.FeedbackCategoryClarity, "2", "Shorter sentences.", ""),
		},
	}

	got, err := New(store).ReflectTask("1")
	if err != nil {
		t.Fatalf("ReflectTask: %v", err)
	}
	if got.Candidates != 1 || got.Created != 0 {
		t.Fatalf("result = %+v, want Candidates 1 Created 0", got)
	}
}

func TestReflectTaskReturnsSaveError(t *testing.T) {
	want := errors.New("save failed")
	store := &fakeStore{
		audience: int64ptr(1),
		saveErr:  want,
		feedback: []*db.ReportFeedback{
			feedbackRow(1, db.FeedbackCategoryClarity, "2", "Shorter sentences.", ""),
		},
	}

	if _, err := New(store).ReflectTask("1"); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func TestReflectTaskReturnsAudienceError(t *testing.T) {
	want := errors.New("scope failed")
	store := &fakeStore{audienceErr: want}

	if _, err := New(store).ReflectTask("1"); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}
