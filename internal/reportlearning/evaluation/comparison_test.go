package evaluation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// comparisonCriterionIDs is the report rubric's scored set in a fixed order. A
// fixed slice (never a map) keeps the fixtures and their expected deltas
// deterministic.
var comparisonCriterionIDs = []string{
	"report-accuracy",
	"readability",
	"completeness",
	"evidence-traceability",
	"remediation-clarity",
	"citations-valid",
	"format-conforms",
	"localization-conforms",
}

func comparisonInt64(v int64) *int64 { return &v }

func comparisonControls() Controls {
	return Controls{
		FixtureID:      "heldout-001",
		SubjectConfig:  "standard",
		ResourceBudget: "default",
		Seed:           comparisonInt64(42),
		Judge:          "judge:v1",
		Renderer:       "renderer:v1",
	}
}

// comparisonRows builds one row per rubric criterion at a shared denominator of
// ten cases. Lookups never iterate a map, so row order is the fixed ID order.
func comparisonRows(passed map[string]int) []db.CriterionResultRow {
	rows := make([]db.CriterionResultRow, 0, len(comparisonCriterionIDs))
	for _, id := range comparisonCriterionIDs {
		rows = append(rows, db.CriterionResultRow{
			CriterionID: id,
			CasesTotal:  10,
			CasesPassed: passed[id],
			CasesFailed: 10 - passed[id],
		})
	}
	return rows
}

func comparisonEval(id int64, rows []db.CriterionResultRow) Evaluation {
	return Evaluation{
		ID:             id,
		CompanyID:      7,
		ContentDigest:  strings.Repeat("a", 64),
		RubricRevision: "report-rubric-1@sha256:" + strings.Repeat("b", 64),
		Controls:       comparisonControls(),
		Criteria:       rows,
		Operational: OperationalMetrics{
			LatencyMS:           comparisonInt64(900),
			Tokens:              comparisonInt64(1200),
			CostMicros:          comparisonInt64(500),
			RenderingErrors:     1,
			FallbackCount:       2,
			PersistenceFailures: 0,
			SnapshotIntegrity:   "verified",
		},
	}
}

func comparisonSample() (Evaluation, Evaluation) {
	baseline := comparisonEval(11, comparisonRows(map[string]int{
		"report-accuracy": 7, "readability": 6, "completeness": 8, "evidence-traceability": 7,
		"remediation-clarity": 6, "citations-valid": 9, "format-conforms": 10, "localization-conforms": 8,
	}))
	candidate := comparisonEval(12, comparisonRows(map[string]int{
		"report-accuracy": 9, "readability": 8, "completeness": 9, "evidence-traceability": 8,
		"remediation-clarity": 7, "citations-valid": 9, "format-conforms": 10, "localization-conforms": 9,
	}))
	return baseline, candidate
}

func TestCompareRejectsDigestMismatch(t *testing.T) {
	baseline, candidate := comparisonSample()
	candidate.ContentDigest = strings.Repeat("c", 64)

	got, err := Compare(baseline, candidate)
	if !errors.Is(err, ErrComparisonDigestMismatch) {
		t.Fatalf("error = %v, want ErrComparisonDigestMismatch", err)
	}
	if got.Criteria != nil || len(got.UnavailableControls) != 0 {
		t.Fatalf("returned a partial comparison alongside the error: %+v", got)
	}
}

func TestCompareRejectsRubricRevisionMismatch(t *testing.T) {
	baseline, candidate := comparisonSample()
	candidate.RubricRevision = baseline.RubricRevision + "-2"

	got, err := Compare(baseline, candidate)
	if !errors.Is(err, ErrComparisonRubricMismatch) {
		t.Fatalf("error = %v, want ErrComparisonRubricMismatch", err)
	}
	if got.Criteria != nil {
		t.Fatalf("returned a partial comparison alongside the error: %+v", got)
	}
}

func TestCompareRejectsSameEvaluation(t *testing.T) {
	baseline, _ := comparisonSample()
	if _, err := Compare(baseline, baseline); !errors.Is(err, ErrComparisonSameEvaluation) {
		t.Fatalf("error = %v, want ErrComparisonSameEvaluation", err)
	}
}

func TestCompareRejectsCompanyMismatch(t *testing.T) {
	baseline, candidate := comparisonSample()
	candidate.CompanyID = baseline.CompanyID + 1
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonCompanyMismatch) {
		t.Fatalf("error = %v, want ErrComparisonCompanyMismatch", err)
	}
}

func TestCompareReportsPairedPerCriterionChanges(t *testing.T) {
	baseline, candidate := comparisonSample()
	cmp, err := Compare(baseline, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}

	if cmp.ContentDigest != baseline.ContentDigest || cmp.RubricRevision != baseline.RubricRevision {
		t.Fatalf("comparison identity = %q/%q, want baseline digest and revision", cmp.ContentDigest, cmp.RubricRevision)
	}
	if cmp.BaselineEvaluationID != baseline.ID || cmp.CandidateEvaluationID != candidate.ID {
		t.Fatalf("comparison ids = %d/%d, want %d/%d",
			cmp.BaselineEvaluationID, cmp.CandidateEvaluationID, baseline.ID, candidate.ID)
	}

	want := []CriterionDelta{
		{CriterionID: "report-accuracy", Baseline: 7, Candidate: 9, Total: 10},
		{CriterionID: "readability", Baseline: 6, Candidate: 8, Total: 10},
		{CriterionID: "completeness", Baseline: 8, Candidate: 9, Total: 10},
		{CriterionID: "evidence-traceability", Baseline: 7, Candidate: 8, Total: 10},
		{CriterionID: "remediation-clarity", Baseline: 6, Candidate: 7, Total: 10},
		{CriterionID: "citations-valid", Baseline: 9, Candidate: 9, Total: 10},
		{CriterionID: "format-conforms", Baseline: 10, Candidate: 10, Total: 10},
		{CriterionID: "localization-conforms", Baseline: 8, Candidate: 9, Total: 10},
	}
	// Struct equality proves every paired field, including the denominator, and
	// that the result follows baseline criterion order.
	if !slices.Equal(cmp.Criteria, want) {
		t.Fatalf("deltas = %+v, want %+v", cmp.Criteria, want)
	}
	for _, delta := range cmp.Criteria {
		if delta.Total != 10 {
			t.Fatalf("criterion %q lost its denominator: %+v", delta.CriterionID, delta)
		}
	}
}

func TestCompareRecordsUnavailableControls(t *testing.T) {
	baseline, candidate := comparisonSample()
	baseline.Controls.Seed = nil
	candidate.Controls.Renderer = "  "

	cmp, err := Compare(baseline, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if !slices.Equal(cmp.UnavailableControls, []string{"seed", "renderer"}) {
		t.Fatalf("UnavailableControls = %v, want [seed renderer]", cmp.UnavailableControls)
	}

	// A control both runs reported but disagree on is a rejection, not a match.
	candidate.Controls.Renderer = "renderer:v1"
	candidate.Controls.Judge = "judge:v2"
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonControlMismatch) {
		t.Fatalf("error = %v, want ErrComparisonControlMismatch", err)
	}

	// When nothing is missing the list stays empty, and it is never nil-by-accident
	// in a way that hides availability.
	cleanBaseline := comparisonEval(14, comparisonRows(map[string]int{}))
	cleanCandidate := comparisonEval(13, comparisonRows(map[string]int{}))
	clean, err := Compare(cleanBaseline, cleanCandidate)
	if err != nil {
		t.Fatalf("Compare with all controls present: %v", err)
	}
	if len(clean.UnavailableControls) != 0 {
		t.Fatalf("UnavailableControls = %v, want none", clean.UnavailableControls)
	}
}

func TestCompareRetainsFirstRunFailures(t *testing.T) {
	row := func(passed, firstRun int) []db.CriterionResultRow {
		return []db.CriterionResultRow{{
			CriterionID:      "report-accuracy",
			CasesTotal:       10,
			CasesPassed:      passed,
			CasesFailed:      10 - passed,
			FirstRunFailures: firstRun,
		}}
	}
	// Both cases failed their first run and passed on retry, so passes look clean
	// while the first-run failures must still be reported.
	baseline := comparisonEval(21, row(10, 2))
	candidate := comparisonEval(22, row(9, 1))

	cmp, err := Compare(baseline, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if len(cmp.Criteria) != 1 {
		t.Fatalf("criteria = %d, want 1", len(cmp.Criteria))
	}
	delta := cmp.Criteria[0]
	if delta.BaselineFirstRunFailures != 2 || delta.CandidateFirstRunFailures != 1 {
		t.Fatalf("first-run failures = %d/%d, want 2/1 (a retry success must not erase them)",
			delta.BaselineFirstRunFailures, delta.CandidateFirstRunFailures)
	}
	if delta.Baseline != 10 || delta.Candidate != 9 || delta.Total != 10 {
		t.Fatalf("delta = %+v", delta)
	}
}

func TestCompareRejectsUnpairedCriteria(t *testing.T) {
	baseline, candidate := comparisonSample()
	candidate.Criteria = candidate.Criteria[:len(candidate.Criteria)-1]
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonCriteriaMismatch) {
		t.Fatalf("missing criterion error = %v, want ErrComparisonCriteriaMismatch", err)
	}

	baseline, candidate = comparisonSample()
	candidate.Criteria[0].CasesTotal = 11
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonCriteriaMismatch) {
		t.Fatalf("denominator mismatch error = %v, want ErrComparisonCriteriaMismatch", err)
	}

	baseline, candidate = comparisonSample()
	baseline.Criteria[0].CasesPassed = 11
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonInvalidCounts) {
		t.Fatalf("impossible counts error = %v, want ErrComparisonInvalidCounts", err)
	}
}

// recordingComparisonStore captures exactly what Persist sends, without a
// database. The real-database round trip lives in db/reporting_evaluations_pg_test.go.
type recordingComparisonStore struct {
	calls       int
	baselineID  int64
	candidateID int64
	rows        []db.EvaluationComparisonRow
	err         error
}

func (s *recordingComparisonStore) SaveComparison(_ context.Context, baselineID, candidateID int64, rows []db.EvaluationComparisonRow) error {
	s.calls++
	s.baselineID = baselineID
	s.candidateID = candidateID
	s.rows = append([]db.EvaluationComparisonRow(nil), rows...)
	return s.err
}

func TestComparisonPersistsCounters(t *testing.T) {
	baseline, candidate := comparisonSample()
	cmp, err := Compare(baseline, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	cmp.Operational.RenderingErrors = 3
	cmp.Operational.FallbackCount = 4
	cmp.Operational.PersistenceFailures = 2

	store := &recordingComparisonStore{}
	if err := cmp.Persist(context.Background(), store); err != nil {
		t.Fatalf("Persist: %v", err)
	}
	if store.calls != 1 || store.baselineID != baseline.ID || store.candidateID != candidate.ID {
		t.Fatalf("store saw calls=%d ids=%d/%d, want 1 and %d/%d",
			store.calls, store.baselineID, store.candidateID, baseline.ID, candidate.ID)
	}
	if len(store.rows) != len(cmp.Criteria) {
		t.Fatalf("persisted %d rows, want %d", len(store.rows), len(cmp.Criteria))
	}
	for i, row := range store.rows {
		delta := cmp.Criteria[i]
		if row.CriterionID != delta.CriterionID ||
			row.BaselinePassed != delta.Baseline ||
			row.CandidatePassed != delta.Candidate ||
			row.CasesTotal != delta.Total {
			t.Fatalf("row %d = %+v, want paired delta %+v", i, row, delta)
		}
		if row.RenderingErrors != 3 || row.FallbackCount != 4 || row.PersistenceFailures != 2 {
			t.Fatalf("row %d counters = %d/%d/%d, want 3/4/2",
				i, row.RenderingErrors, row.FallbackCount, row.PersistenceFailures)
		}
	}
}

func TestComparisonPersistGuards(t *testing.T) {
	baseline, candidate := comparisonSample()
	cmp, err := Compare(baseline, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}

	if err := cmp.Persist(context.Background(), nil); !errors.Is(err, ErrComparisonNoStore) {
		t.Fatalf("nil store error = %v, want ErrComparisonNoStore", err)
	}

	sameID := cmp
	sameID.CandidateEvaluationID = sameID.BaselineEvaluationID
	if err := sameID.Persist(context.Background(), &recordingComparisonStore{}); !errors.Is(err, ErrComparisonSameEvaluation) {
		t.Fatalf("same id error = %v, want ErrComparisonSameEvaluation", err)
	}

	noCriteria := cmp
	noCriteria.Criteria = nil
	if err := noCriteria.Persist(context.Background(), &recordingComparisonStore{}); !errors.Is(err, ErrComparisonNoCriteria) {
		t.Fatalf("no criteria error = %v, want ErrComparisonNoCriteria", err)
	}

	badCounts := cmp
	badCounts.Criteria = slices.Clone(cmp.Criteria)
	badCounts.Criteria[0].Candidate = badCounts.Criteria[0].Total + 1
	if err := badCounts.Persist(context.Background(), &recordingComparisonStore{}); !errors.Is(err, ErrComparisonInvalidCounts) {
		t.Fatalf("invalid counts error = %v, want ErrComparisonInvalidCounts", err)
	}

	failing := &recordingComparisonStore{err: errors.New("database down")}
	if err := cmp.Persist(context.Background(), failing); err == nil || !strings.Contains(err.Error(), "database down") {
		t.Fatalf("store error was not wrapped: %v", err)
	}
}

func TestCompareExplicitPairAllowsDistinctOutputs(t *testing.T) {
	baseline, candidate := comparisonSample()
	inputID := strings.Repeat("1", 64)
	baselineDigest := strings.Repeat("2", 64)
	candidateDigest := strings.Repeat("3", 64)
	baseline.EvaluationInputID, baseline.OutputDigest = inputID, baselineDigest
	candidate.EvaluationInputID, candidate.OutputDigest = inputID, candidateDigest
	// Outputs differ; the explicit pairing fields are what make them comparable.
	baseline.ContentDigest, candidate.ContentDigest = baselineDigest, candidateDigest

	cmp, err := Compare(baseline, candidate)
	if err != nil {
		t.Fatalf("Compare explicit pair: %v", err)
	}
	if cmp.EvaluationInputID != inputID || cmp.BaselineOutputDigest != baselineDigest || cmp.CandidateOutputDigest != candidateDigest {
		t.Fatalf("comparison pairing = %q/%q/%q", cmp.EvaluationInputID, cmp.BaselineOutputDigest, cmp.CandidateOutputDigest)
	}
	store := &recordingComparisonStore{}
	if err := cmp.Persist(context.Background(), store); err != nil {
		t.Fatalf("Persist explicit pair: %v", err)
	}
	for _, row := range store.rows {
		if row.EvaluationInputID != inputID || row.BaselineOutputDigest != baselineDigest || row.CandidateOutputDigest != candidateDigest {
			t.Fatalf("persisted row lost pairing: %+v", row)
		}
	}
}

func TestCompareRejectsIncompleteOrMismatchedPairing(t *testing.T) {
	baseline, candidate := comparisonSample()
	baseline.EvaluationInputID = strings.Repeat("1", 64)
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonPairingIncomplete) {
		t.Fatalf("one-sided pairing error = %v, want ErrComparisonPairingIncomplete", err)
	}

	baseline, candidate = comparisonSample()
	baseline.EvaluationInputID, baseline.OutputDigest = strings.Repeat("1", 64), strings.Repeat("2", 64)
	candidate.EvaluationInputID, candidate.OutputDigest = strings.Repeat("4", 64), strings.Repeat("3", 64)
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonInputMismatch) {
		t.Fatalf("input mismatch error = %v, want ErrComparisonInputMismatch", err)
	}

	// Legacy evaluations (no pairing fields) still reject differing content.
	baseline, candidate = comparisonSample()
	candidate.ContentDigest = strings.Repeat("c", 64)
	if _, err := Compare(baseline, candidate); !errors.Is(err, ErrComparisonDigestMismatch) {
		t.Fatalf("legacy mismatch error = %v, want ErrComparisonDigestMismatch", err)
	}
}
