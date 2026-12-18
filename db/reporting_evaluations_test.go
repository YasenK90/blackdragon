package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func openEvaluationDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func evaluationTestDigest(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

// newEvaluationCompany inserts a uniquely named company and removes it at
// teardown; deleting the company cascades the evaluations it owns.
func newEvaluationCompany(t *testing.T, d *DB) int64 {
	t.Helper()
	name := fmt.Sprintf("evaluation-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), time.Now().UnixNano())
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

func saveEvaluationForTest(t *testing.T, d *DB, companyID int64, seed, rubricRevision string) (id int64, digest string) {
	t.Helper()
	digest = evaluationTestDigest(seed)
	id, err := d.SaveEvaluation(context.Background(), EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    digest,
		RubricRevision:   rubricRevision,
		SubjectIdentity:  "agent:subject",
		ReviewerIdentity: "agent:reviewer",
		Calibration:      EvaluationCalibrationPassed,
		Status:           EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation: %v", err)
	}
	return id, digest
}

const evaluationMigration0042 = "0042_reporting_evaluations.sql"

var evaluationTables = []string{
	"reporting_evaluations",
	"reporting_evaluation_results",
	"reporting_evaluation_comparisons",
}

func assertEvaluationTables(t *testing.T, d *DB, want bool) {
	t.Helper()
	for _, table := range evaluationTables {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			t.Fatalf("look up table %s: %v", table, err)
		}
		if exists != want {
			t.Fatalf("table %s exists=%v, want %v", table, exists, want)
		}
	}
}

// evaluationDownStatements reads the commented Down section of 0042. The
// migration runner is forward-only, so the test is what executes the reversal.
func evaluationDownStatements(t *testing.T) []string {
	t.Helper()
	content, err := fs.ReadFile(migrationsFS(), evaluationMigration0042)
	if err != nil {
		t.Fatalf("read %s: %v", evaluationMigration0042, err)
	}
	var out []string
	inDown := false
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "-- Down" {
			inDown = true
			continue
		}
		if !inDown || !strings.HasPrefix(trimmed, "-- DROP TABLE") {
			continue
		}
		out = append(out, strings.TrimSpace(strings.TrimPrefix(trimmed, "-- ")))
	}
	want := []string{
		"DROP TABLE IF EXISTS reporting_evaluation_comparisons;",
		"DROP TABLE IF EXISTS reporting_evaluation_results;",
		"DROP TABLE IF EXISTS reporting_evaluations;",
	}
	if len(out) != len(want) {
		t.Fatalf("down section has %d DROP TABLE statements, want %d: %v", len(out), len(want), out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("down statement %d = %q, want %q (children before parents)", i, out[i], want[i])
		}
	}
	return out
}

func TestEvaluationMigrationUpAndDown(t *testing.T) {
	dsn := scratchDSN(t, "reporting_evaluations_0042")
	d, err := openWithMigrations(dsn, reportingMigrationsThrough(t, evaluationMigration0042))
	if err != nil {
		SkipPGUnavailable(t, err)
	}

	assertEvaluationTables(t, d, true)

	content, err := fs.ReadFile(migrationsFS(), evaluationMigration0042)
	if err != nil {
		t.Fatalf("read %s: %v", evaluationMigration0042, err)
	}
	sum := sha256.Sum256(content)
	var gotName, gotChecksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=42`).
		Scan(&gotName, &gotChecksum); err != nil {
		t.Fatalf("schema_migrations row 42: %v", err)
	}
	if gotName != evaluationMigration0042 || gotChecksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("schema_migrations row 42 = %q/%q, want %q/%q",
			gotName, gotChecksum, evaluationMigration0042, hex.EncodeToString(sum[:]))
	}

	for _, stmt := range evaluationDownStatements(t) {
		if _, err := d.Exec(stmt); err != nil {
			t.Fatalf("down %q: %v", stmt, err)
		}
	}
	assertEvaluationTables(t, d, false)

	// The Up section is idempotent, so it can restore the schema after a down.
	if _, err := d.Exec(string(content)); err != nil {
		t.Fatalf("re-apply %s: %v", evaluationMigration0042, err)
	}
	assertEvaluationTables(t, d, true)

	// Drop the applied row and reopen: the migration runner must apply 0042
	// again from scratch.
	if _, err := d.Exec(`DELETE FROM schema_migrations WHERE version=42`); err != nil {
		t.Fatalf("delete schema_migrations row 42: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("close scratch db: %v", err)
	}
	d, err = openWithMigrations(dsn, reportingMigrationsThrough(t, evaluationMigration0042))
	if err != nil {
		t.Fatalf("reopen scratch db: %v", err)
	}
	defer d.Close()
	assertEvaluationTables(t, d, true)
	var applied int
	if err := d.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version=42 AND name=$1`,
		evaluationMigration0042).Scan(&applied); err != nil {
		t.Fatalf("schema_migrations after reopen: %v", err)
	}
	if applied != 1 {
		t.Fatalf("schema_migrations row 42 = %d, want 1", applied)
	}
}

func TestEvaluationRejectsSelfReview(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	digest := evaluationTestDigest(t.Name())

	rec := EvaluationRecord{
		CompanyID:        company,
		ContentDigest:    digest,
		RubricRevision:   "rubric-v1",
		SubjectIdentity:  "agent:same",
		ReviewerIdentity: "agent:same",
		Calibration:      EvaluationCalibrationUnknown,
		Status:           EvaluationStatusScored,
	}
	if _, err := d.SaveEvaluation(context.Background(), rec); !errors.Is(err, ErrEvaluationSelfReview) {
		t.Fatalf("SaveEvaluation self-review error = %v, want ErrEvaluationSelfReview", err)
	}

	var stored int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluations
		WHERE company_id=$1 AND content_digest=$2`, company, digest).Scan(&stored); err != nil {
		t.Fatalf("count evaluations: %v", err)
	}
	if stored != 0 {
		t.Fatalf("self-review stored %d rows, want 0", stored)
	}

	// The storage layer refuses the same write even when Go is bypassed.
	if _, err := d.Exec(`INSERT INTO reporting_evaluations
		(company_id, content_digest, rubric_revision, subject_identity, reviewer_identity, calibration, status)
		VALUES ($1, $2, $3, $4, $4, $5, $6)`,
		company, digest, "rubric-v1", "agent:same", EvaluationCalibrationUnknown, EvaluationStatusScored); err == nil {
		t.Fatal("storage CHECK accepted a self-review row")
	}
}

func TestEvaluationRejectsDuplicateCriterion(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	evalID, _ := saveEvaluationForTest(t, d, company, t.Name(), "rubric-v1")
	ctx := context.Background()

	row := CriterionResultRow{
		CriterionID:      "accuracy",
		CasesTotal:       4,
		CasesPassed:      3,
		CasesFailed:      1,
		FirstRunFailures: 1,
		FailureDetail:    "one unsupported claim",
	}
	err := d.SaveCriterionResults(ctx, evalID, []CriterionResultRow{row, row})
	if err == nil {
		t.Fatal("duplicate criterion write succeeded, want unique-key violation")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("duplicate criterion error = %v, want PostgreSQL unique violation (23505)", err)
	}

	var stored int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluation_results WHERE evaluation_id=$1`, evalID).Scan(&stored); err != nil {
		t.Fatalf("count results: %v", err)
	}
	if stored != 0 {
		t.Fatalf("failed duplicate batch stored %d rows, want 0", stored)
	}

	// The failed batch rolled back cleanly: a different criterion still writes.
	if err := d.SaveCriterionResults(ctx, evalID, []CriterionResultRow{{
		CriterionID: "citations",
		CasesTotal:  2,
		CasesPassed: 2,
	}}); err != nil {
		t.Fatalf("SaveCriterionResults after duplicate failure: %v", err)
	}
}

func TestEvaluationRoundTripPreservesCounts(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	evalID, digest := saveEvaluationForTest(t, d, company, t.Name(), "rubric-2026-01")
	ctx := context.Background()

	cost := int64(1234567)
	latency := int64(890)
	rows := []CriterionResultRow{
		{
			CriterionID:      "accuracy",
			CasesTotal:       10,
			CasesPassed:      9,
			CasesFailed:      1,
			FirstRunFailures: 2,
			CostMicros:       &cost,
			LatencyMS:        &latency,
			FailureDetail:    "one unsupported claim",
		},
		{
			CriterionID:   "citations",
			CasesTotal:    4,
			CasesPassed:   4,
			CasesFailed:   0,
			FailureDetail: "",
		},
	}
	if err := d.SaveCriterionResults(ctx, evalID, rows); err != nil {
		t.Fatalf("SaveCriterionResults: %v", err)
	}

	rec, got, err := d.GetEvaluation(ctx, evalID)
	if err != nil {
		t.Fatalf("GetEvaluation: %v", err)
	}
	if rec == nil {
		t.Fatal("GetEvaluation returned no record")
	}
	if rec.ID != evalID || rec.CompanyID != company || rec.ContentDigest != digest ||
		rec.RubricRevision != "rubric-2026-01" || rec.SubjectIdentity != "agent:subject" ||
		rec.ReviewerIdentity != "agent:reviewer" || rec.Calibration != EvaluationCalibrationPassed ||
		rec.Status != EvaluationStatusScored {
		t.Fatalf("record round-trip = %+v", rec)
	}

	if len(got) != 2 {
		t.Fatalf("results = %d, want 2", len(got))
	}
	// GetEvaluation returns criteria in criterion order.
	if got[0].CriterionID != "accuracy" || got[1].CriterionID != "citations" {
		t.Fatalf("result order = %q, %q; want accuracy, citations", got[0].CriterionID, got[1].CriterionID)
	}
	first := got[0]
	if first.CasesTotal != 10 || first.CasesPassed != 9 || first.CasesFailed != 1 ||
		first.FirstRunFailures != 2 || first.FailureDetail != "one unsupported claim" {
		t.Fatalf("accuracy counts round-trip = %+v", first)
	}
	if first.CostMicros == nil || *first.CostMicros != cost {
		t.Fatalf("cost round-trip = %v, want %d", first.CostMicros, cost)
	}
	if first.LatencyMS == nil || *first.LatencyMS != latency {
		t.Fatalf("latency round-trip = %v, want %d", first.LatencyMS, latency)
	}
	second := got[1]
	if second.CasesTotal != 4 || second.CasesPassed != 4 || second.CasesFailed != 0 || second.FirstRunFailures != 0 {
		t.Fatalf("citations counts round-trip = %+v", second)
	}
	// NULL cost/latency survive as unmeasured, not zero.
	if second.CostMicros != nil || second.LatencyMS != nil {
		t.Fatalf("citations cost/latency = %v/%v, want nil/nil", second.CostMicros, second.LatencyMS)
	}

	list, err := d.ListEvaluations(ctx, company, 10)
	if err != nil {
		t.Fatalf("ListEvaluations: %v", err)
	}
	found := false
	for _, item := range list {
		if item.ID == evalID {
			found = true
		}
	}
	if !found {
		t.Fatalf("ListEvaluations(%d) did not return evaluation %d: %+v", company, evalID, list)
	}
	if other, err := d.ListEvaluations(ctx, 0, 10); err != nil || len(other) != 0 {
		t.Fatalf("ListEvaluations(0) = %d rows, %v; want none", len(other), err)
	}
}

func TestEvaluationDeleteCascades(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	ctx := context.Background()
	baselineID, _ := saveEvaluationForTest(t, d, company, t.Name()+"-baseline", "rubric-v1")
	candidateID, _ := saveEvaluationForTest(t, d, company, t.Name()+"-baseline", "rubric-v1")

	if err := d.SaveCriterionResults(ctx, baselineID, []CriterionResultRow{{
		CriterionID: "accuracy",
		CasesTotal:  3,
		CasesPassed: 2,
		CasesFailed: 1,
	}}); err != nil {
		t.Fatalf("SaveCriterionResults: %v", err)
	}
	if err := d.SaveComparison(ctx, baselineID, candidateID, []EvaluationComparisonRow{{
		CriterionID:         "accuracy",
		BaselinePassed:      2,
		CandidatePassed:     3,
		CasesTotal:          3,
		RenderingErrors:     1,
		FallbackCount:       2,
		PersistenceFailures: 1,
	}}); err != nil {
		t.Fatalf("SaveComparison: %v", err)
	}

	if _, err := d.Exec(`DELETE FROM reporting_evaluations WHERE id=$1`, baselineID); err != nil {
		t.Fatalf("delete baseline evaluation: %v", err)
	}

	var results, comparisons int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluation_results WHERE evaluation_id=$1`, baselineID).Scan(&results); err != nil {
		t.Fatalf("count results: %v", err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluation_comparisons WHERE baseline_evaluation_id=$1`, baselineID).Scan(&comparisons); err != nil {
		t.Fatalf("count comparisons: %v", err)
	}
	if results != 0 {
		t.Fatalf("deleted evaluation kept %d results, want 0", results)
	}
	if comparisons != 0 {
		t.Fatalf("deleted evaluation kept %d comparisons, want 0", comparisons)
	}

	// The unrelated candidate evaluation is untouched.
	var candidateExists bool
	if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM reporting_evaluations WHERE id=$1)`, candidateID).Scan(&candidateExists); err != nil {
		t.Fatalf("look up candidate: %v", err)
	}
	if !candidateExists {
		t.Fatal("deleting the baseline also removed the candidate evaluation")
	}
}

func TestEvaluationHasNoActivationColumn(t *testing.T) {
	d := openEvaluationDB(t)

	expected := map[string][]string{
		"reporting_evaluations": {
			"company_id", "content_digest", "rubric_revision", "subject_identity",
			"reviewer_identity", "calibration", "status", "created_at", "id",
			// Phase 6 adds the nullable, immutable gate-evidence document; it is
			// evidence, not an activation column.
			"gate_evidence",
		},
		"reporting_evaluation_results": {
			"id", "evaluation_id", "criterion_id", "cases_total", "cases_passed",
			"cases_failed", "first_run_failures", "cost_micros", "latency_ms", "failure_detail",
		},
		"reporting_evaluation_comparisons": {
			"id", "baseline_evaluation_id", "candidate_evaluation_id", "criterion_id",
			"baseline_passed", "candidate_passed", "cases_total", "rendering_errors",
			"fallback_count", "persistence_failures", "created_at",
			// Phase 8 additive explicit pairing metadata.
			"evaluation_input_id", "baseline_output_digest", "candidate_output_digest",
		},
	}
	// Any of these in a column name would imply activation or a stored pointer.
	forbidden := []string{"approv", "promot", "activat", "active", "pointer", "enabl"}

	for table, want := range expected {
		rows, err := d.Query(`SELECT column_name FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1`, table)
		if err != nil {
			t.Fatalf("columns of %s: %v", table, err)
		}
		var got []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				t.Fatalf("scan column of %s: %v", table, err)
			}
			got = append(got, name)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatalf("read columns of %s: %v", table, err)
		}
		rows.Close()

		for _, name := range got {
			lower := strings.ToLower(name)
			for _, root := range forbidden {
				if strings.Contains(lower, root) {
					t.Fatalf("table %s has activation-like column %q", table, name)
				}
			}
		}

		sort.Strings(got)
		wantSorted := append([]string(nil), want...)
		sort.Strings(wantSorted)
		if strings.Join(got, ",") != strings.Join(wantSorted, ",") {
			t.Fatalf("table %s columns = %v, want %v", table, got, wantSorted)
		}
	}
}

func TestEvaluationComparisonRequiresMatchingStoredPair(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	baseline, _ := saveEvaluationForTest(t, d, company, "same", "v1")
	other, _ := saveEvaluationForTest(t, d, newEvaluationCompany(t, d), "same", "v1")
	changed, _ := saveEvaluationForTest(t, d, company, "other", "v1")
	revised, _ := saveEvaluationForTest(t, d, company, "same", "v2")
	for _, candidate := range []int64{baseline, other, changed, revised} {
		if err := d.SaveComparison(context.Background(), baseline, candidate, []EvaluationComparisonRow{{CriterionID: "accuracy", CasesTotal: 1}}); err == nil {
			t.Errorf("accepted incompatible pair %d/%d", baseline, candidate)
		}
	}
}
