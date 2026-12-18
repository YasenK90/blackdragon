package db_test

// Real-database proof for the paired comparison path: Compare builds deltas from
// two persisted evaluations, Persist writes them through db.SaveComparison, and
// every operational counter round-trips. The store's own pair check is exercised
// too: a pair with a different content digest, a different company or the same id
// must be refused, never half-written.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning/evaluation"
)

func comparisonDigest(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

func comparisonInt64(v int64) *int64 { return &v }

// insertComparisonCompany inserts a uniquely named company and removes it at
// teardown; deleting the company cascades its evaluations, results and
// comparisons.
func insertComparisonCompany(t *testing.T, d *db.DB) int64 {
	t.Helper()
	name := fmt.Sprintf("comparison-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), time.Now().UnixNano())
	var id int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`,
		name, strings.ToLower(name)).Scan(&id); err != nil {
		t.Fatalf("insert company: %v", err)
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, id); err != nil {
			t.Errorf("cleanup company %d: %v", id, err)
		}
	})
	return id
}

func saveComparisonEvaluation(t *testing.T, d *db.DB, companyID int64, digest, revision string) int64 {
	t.Helper()
	id, err := d.SaveEvaluation(context.Background(), db.EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    digest,
		RubricRevision:   revision,
		SubjectIdentity:  "agent:writer",
		ReviewerIdentity: "agent:judge",
		Calibration:      db.EvaluationCalibrationPassed,
		Status:           db.EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation: %v", err)
	}
	return id
}

func comparisonRun(id, companyID int64, digest, revision string, passed map[string]int) evaluation.Evaluation {
	totals := map[string]int{"format-conforms": 5}
	ids := []string{"format-conforms", "readability", "report-accuracy"}
	rows := make([]db.CriterionResultRow, 0, len(ids))
	for _, criterion := range ids {
		total := 10
		if v, ok := totals[criterion]; ok {
			total = v
		}
		rows = append(rows, db.CriterionResultRow{
			CriterionID: criterion,
			CasesTotal:  total,
			CasesPassed: passed[criterion],
			CasesFailed: total - passed[criterion],
		})
	}
	return evaluation.Evaluation{
		ID:             id,
		CompanyID:      companyID,
		ContentDigest:  digest,
		RubricRevision: revision,
		Controls: evaluation.Controls{
			FixtureID:      "heldout-001",
			SubjectConfig:  "standard",
			ResourceBudget: "default",
			Seed:           comparisonInt64(42),
			Judge:          "judge:v1",
			Renderer:       "renderer:v1",
		},
		Criteria: rows,
		Operational: evaluation.OperationalMetrics{
			LatencyMS:           comparisonInt64(1200),
			Tokens:              comparisonInt64(4000),
			CostMicros:          comparisonInt64(900),
			RenderingErrors:     3,
			FallbackCount:       2,
			PersistenceFailures: 1,
			SnapshotIntegrity:   "verified",
		},
	}
}

func TestComparisonPersistsCountersPG(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	ctx := context.Background()
	company := insertComparisonCompany(t, d)
	digest := comparisonDigest(t.Name())
	revision := "report-rubric-1@sha256:" + strings.Repeat("f", 64)

	baselineID := saveComparisonEvaluation(t, d, company, digest, revision)
	candidateID := saveComparisonEvaluation(t, d, company, digest, revision)

	baseline := comparisonRun(baselineID, company, digest, revision, map[string]int{
		"format-conforms": 5, "readability": 6, "report-accuracy": 7,
	})
	candidate := comparisonRun(candidateID, company, digest, revision, map[string]int{
		"format-conforms": 5, "readability": 8, "report-accuracy": 9,
	})

	cmp, err := evaluation.Compare(baseline, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if err := cmp.Persist(ctx, d); err != nil {
		t.Fatalf("Persist: %v", err)
	}

	rows, err := d.Query(`SELECT criterion_id, baseline_passed, candidate_passed, cases_total,
		rendering_errors, fallback_count, persistence_failures
		FROM reporting_evaluation_comparisons
		WHERE baseline_evaluation_id=$1 AND candidate_evaluation_id=$2
		ORDER BY criterion_id`, baselineID, candidateID)
	if err != nil {
		t.Fatalf("query comparisons: %v", err)
	}
	defer rows.Close()

	type stored struct {
		baselinePassed, candidatePassed, total              int
		renderingErrors, fallbackCount, persistenceFailures int
	}
	got := map[string]stored{}
	for rows.Next() {
		var criterion string
		var s stored
		if err := rows.Scan(&criterion, &s.baselinePassed, &s.candidatePassed, &s.total,
			&s.renderingErrors, &s.fallbackCount, &s.persistenceFailures); err != nil {
			t.Fatalf("scan comparison: %v", err)
		}
		got[criterion] = s
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read comparisons: %v", err)
	}

	want := map[string]stored{
		"format-conforms": {baselinePassed: 5, candidatePassed: 5, total: 5, renderingErrors: 3, fallbackCount: 2, persistenceFailures: 1},
		"readability":     {baselinePassed: 6, candidatePassed: 8, total: 10, renderingErrors: 3, fallbackCount: 2, persistenceFailures: 1},
		"report-accuracy": {baselinePassed: 7, candidatePassed: 9, total: 10, renderingErrors: 3, fallbackCount: 2, persistenceFailures: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("stored %d comparison rows, want %d: %+v", len(got), len(want), got)
	}
	for criterion, wantRow := range want {
		if got[criterion] != wantRow {
			t.Fatalf("criterion %q stored %+v, want %+v", criterion, got[criterion], wantRow)
		}
	}

	// The persisted counters are exactly the comparison's operational metrics.
	if cmp.Operational.RenderingErrors != 3 || cmp.Operational.FallbackCount != 2 ||
		cmp.Operational.PersistenceFailures != 1 {
		t.Fatalf("comparison operational metrics = %+v", cmp.Operational)
	}

	// A candidate evaluation with a different content digest is not comparable
	// even when the hand-built Comparison claims the baseline's digest: the store
	// re-checks the persisted pair inside the write transaction.
	otherDigestID := saveComparisonEvaluation(t, d, company, comparisonDigest("other-content"), revision)
	crossDigest := cmp
	crossDigest.CandidateEvaluationID = otherDigestID
	if err := crossDigest.Persist(ctx, d); err == nil {
		t.Fatal("store accepted a comparison whose stored candidate digest differs")
	}

	// Likewise across companies.
	foreignCompany := insertComparisonCompany(t, d)
	foreignID := saveComparisonEvaluation(t, d, foreignCompany, digest, revision)
	crossCompany := cmp
	crossCompany.CandidateEvaluationID = foreignID
	if err := crossCompany.Persist(ctx, d); err == nil {
		t.Fatal("store accepted a comparison across companies")
	}

	// And a pair of identical ids is refused in Go before the store is touched.
	sameID := cmp
	sameID.CandidateEvaluationID = sameID.BaselineEvaluationID
	if err := sameID.Persist(ctx, d); !errors.Is(err, evaluation.ErrComparisonSameEvaluation) {
		t.Fatalf("same id error = %v, want ErrComparisonSameEvaluation", err)
	}
}
