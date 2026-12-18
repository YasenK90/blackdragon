package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

const evaluationEvidenceMigration = "0043_reporting_evaluation_evidence.sql"

func evaluationEvidenceRubric(seed string) string {
	return "rubric-v1@sha256:" + evaluationTestDigest(seed)
}

// evaluationControlsForTest returns the full control set: seven independent
// gates passing and the owner gate in the requested state.
func evaluationControlsForTest(ownerState string) []EvaluationControl {
	out := make([]EvaluationControl, 0, len(evaluationIndependentGateIDs)+1)
	for _, id := range evaluationIndependentGateIDs {
		out = append(out, EvaluationControl{ID: id, State: EvaluationControlPass, Detail: "pass"})
	}
	return append(out, EvaluationControl{ID: EvaluationGateOwnerApproval, State: ownerState, Detail: "owner decision pending"})
}

func evaluationCriteriaForTest() []EvaluationCriterionTotal {
	return []EvaluationCriterionTotal{
		{CriterionID: "accuracy", CasesTotal: 4, CasesPassed: 3, CasesFailed: 1},
		{CriterionID: "citations", CasesTotal: 2, CasesPassed: 2, CasesFailed: 0},
	}
}

func evaluationEvidenceForTest(companyID int64, digest, rubricRevision string) EvaluationEvidence {
	_, hash, _ := rubricRevisionParts(rubricRevision)
	return EvaluationEvidence{
		SchemaVersion:     EvaluationEvidenceSchemaVersion,
		CompanyID:         companyID,
		ContentDigest:     digest,
		RubricRevision:    rubricRevision,
		RubricHash:        hash,
		CandidateRevision: "candidate-r7",
		CandidateAsset:    "asset:report-template",
		SubjectIdentity:   "agent:subject",
		ReviewerIdentity:  "agent:reviewer",
		Corpus: EvaluationCorpusEvidence{
			ID:     "corpus-2026-12",
			Digest: evaluationTestDigest("frozen-corpus"),
			Cases:  12,
		},
		Controls: evaluationControlsForTest(EvaluationControlPending),
		Criteria: evaluationCriteriaForTest(),
	}
}

// newScoredEvaluation persists an evaluation with two criterion results and
// removes it through the company cleanup. revision and digest are returned so
// evidence can bind them exactly.
func newScoredEvaluation(t *testing.T, d *DB, companyID int64, seed, status, calibration string) (id int64, digest, revision string) {
	t.Helper()
	digest = evaluationTestDigest(seed)
	revision = evaluationEvidenceRubric(seed + "-rubric")
	id, err := d.SaveEvaluation(context.Background(), EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    digest,
		RubricRevision:   revision,
		SubjectIdentity:  "agent:subject",
		ReviewerIdentity: "agent:reviewer",
		Calibration:      calibration,
		Status:           status,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation: %v", err)
	}
	err = d.SaveCriterionResults(context.Background(), id, []CriterionResultRow{
		{CriterionID: "accuracy", CasesTotal: 4, CasesPassed: 3, CasesFailed: 1},
		{CriterionID: "citations", CasesTotal: 2, CasesPassed: 2, CasesFailed: 0},
	})
	if err != nil {
		t.Fatalf("SaveCriterionResults: %v", err)
	}
	return id, digest, revision
}

func eligibilityHasReason(elig EvaluationEligibility, needle string) bool {
	for _, reason := range elig.Reasons {
		if strings.Contains(reason, needle) {
			return true
		}
	}
	return false
}

func TestEvaluationEvidenceMigration0043(t *testing.T) {
	dsn := scratchDSN(t, "reporting_evaluation_evidence_0043")
	// Isolate through 0043: later migrations (e.g. 0047 runs) add foreign keys
	// to reporting_evaluations and are rolled back before 0042 in a full
	// reverse-order rollback, so they must not be present in this 0042/0043
	// up/down check.
	d, err := openWithMigrations(dsn, reportingMigrationsThrough(t, evaluationEvidenceMigration))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	// The column is additive and nullable, so 0042's DROP TABLE reversal keeps
	// working and an evaluation without evidence is simply not eligible.
	var dataType, nullable string
	if err := d.QueryRow(`SELECT data_type, is_nullable FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'reporting_evaluations'
		AND column_name = 'gate_evidence'`).Scan(&dataType, &nullable); err != nil {
		t.Fatalf("gate_evidence column: %v", err)
	}
	if dataType != "jsonb" || nullable != "YES" {
		t.Fatalf("gate_evidence = %s nullable=%s, want jsonb nullable=YES", dataType, nullable)
	}
	assertEvidenceTrigger(t, d, true)

	content, err := fs.ReadFile(migrationsFS(), evaluationEvidenceMigration)
	if err != nil {
		t.Fatalf("read %s: %v", evaluationEvidenceMigration, err)
	}
	sum := sha256.Sum256(content)
	var name, checksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=43`).
		Scan(&name, &checksum); err != nil {
		t.Fatalf("schema_migrations row 43: %v", err)
	}
	if name != evaluationEvidenceMigration || checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("schema_migrations row 43 = %q/%q, want %q/%q",
			name, checksum, evaluationEvidenceMigration, hex.EncodeToString(sum[:]))
	}

	// The commented Down section reverses in dependency order: trigger,
	// function, column.
	for _, stmt := range evaluationEvidenceDownStatements(t) {
		if _, err := d.Exec(stmt); err != nil {
			t.Fatalf("down %q: %v", stmt, err)
		}
	}
	var columnExists, functionExists bool
	if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='reporting_evaluations'
		AND column_name='gate_evidence')`).Scan(&columnExists); err != nil {
		t.Fatalf("look up gate_evidence: %v", err)
	}
	if columnExists {
		t.Fatal("gate_evidence column survived the 0043 down section")
	}
	if err := d.QueryRow(`SELECT to_regprocedure('reporting_evaluations_gate_evidence_immutable()') IS NOT NULL`).Scan(&functionExists); err != nil {
		t.Fatalf("look up trigger function: %v", err)
	}
	if functionExists {
		t.Fatal("trigger function survived the 0043 down section")
	}
	assertEvidenceTrigger(t, d, false)

	// Up is idempotent: it restores the column and trigger after a down.
	if _, err := d.Exec(string(content)); err != nil {
		t.Fatalf("re-apply %s: %v", evaluationEvidenceMigration, err)
	}
	if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='reporting_evaluations'
		AND column_name='gate_evidence')`).Scan(&columnExists); err != nil {
		t.Fatalf("look up gate_evidence after re-apply: %v", err)
	}
	if !columnExists {
		t.Fatal("gate_evidence column missing after re-applying 0043")
	}
	assertEvidenceTrigger(t, d, true)

	// 0042's recorded reversal still drops the whole table, including the
	// evidence column and its trigger.
	for _, stmt := range evaluationDownStatements(t) {
		if _, err := d.Exec(stmt); err != nil {
			t.Fatalf("0042 down %q: %v", stmt, err)
		}
	}
	assertEvaluationTables(t, d, false)
}

func assertEvidenceTrigger(t *testing.T, d *DB, want bool) {
	t.Helper()
	var got bool
	if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_trigger
		WHERE tgname = 'trg_reporting_evaluations_gate_evidence_immutable'
		AND NOT tgisinternal)`).Scan(&got); err != nil {
		t.Fatalf("look up evidence trigger: %v", err)
	}
	if got != want {
		t.Fatalf("evidence trigger exists=%v, want %v", got, want)
	}
}

// evaluationEvidenceDownStatements reads the commented Down section of 0043 in
// order. The migration runner is forward-only, so the test executes it.
func evaluationEvidenceDownStatements(t *testing.T) []string {
	t.Helper()
	content, err := fs.ReadFile(migrationsFS(), evaluationEvidenceMigration)
	if err != nil {
		t.Fatalf("read %s: %v", evaluationEvidenceMigration, err)
	}
	var out []string
	inDown := false
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "-- Down" {
			inDown = true
			continue
		}
		if !inDown || (!strings.HasPrefix(trimmed, "-- DROP") && !strings.HasPrefix(trimmed, "-- ALTER")) {
			continue
		}
		out = append(out, strings.TrimSpace(strings.TrimPrefix(trimmed, "-- ")))
	}
	want := []string{
		"DROP TRIGGER IF EXISTS trg_reporting_evaluations_gate_evidence_immutable ON reporting_evaluations;",
		"DROP FUNCTION IF EXISTS reporting_evaluations_gate_evidence_immutable();",
		"ALTER TABLE reporting_evaluations DROP COLUMN IF EXISTS gate_evidence;",
	}
	if len(out) != len(want) {
		t.Fatalf("down section has %d statements, want %d: %v", len(out), len(want), out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("down statement %d = %q, want %q", i, out[i], want[i])
		}
	}
	return out
}

func TestEvaluationEvidenceAttachReadAndEligibility(t *testing.T) {
	d := openEvaluationDB(t)
	ctx := context.Background()
	company := newEvaluationCompany(t, d)
	evaluationID, digest, revision := newScoredEvaluation(t, d, company, t.Name(), EvaluationStatusScored, EvaluationCalibrationPassed)
	ev := evaluationEvidenceForTest(company, digest, revision)

	if err := d.AttachEvaluationEvidence(ctx, company, evaluationID, ev); err != nil {
		t.Fatalf("AttachEvaluationEvidence: %v", err)
	}
	got, err := d.GetEvaluationEvidence(ctx, company, evaluationID)
	if err != nil {
		t.Fatalf("GetEvaluationEvidence: %v", err)
	}
	if got == nil {
		t.Fatal("GetEvaluationEvidence returned nil after attach")
	}
	if got.CompanyID != company || got.ContentDigest != digest || got.RubricRevision != revision ||
		got.CandidateRevision != ev.CandidateRevision || got.CandidateAsset != ev.CandidateAsset ||
		got.Corpus != ev.Corpus || len(got.Controls) != len(ev.Controls) || len(got.Criteria) != len(ev.Criteria) {
		t.Fatalf("evidence round-trip = %+v", got)
	}

	// Company scoping: another company cannot read the evidence.
	otherCompany := newEvaluationCompany(t, d)
	if other, err := d.GetEvaluationEvidence(ctx, otherCompany, evaluationID); err != nil || other != nil {
		t.Fatalf("cross-company read = %+v, %v; want nil, nil", other, err)
	}

	elig, err := CheckEvaluationEligibility(ctx, d, company, evaluationID)
	if err != nil {
		t.Fatalf("CheckEvaluationEligibility: %v", err)
	}
	if !elig.Eligible || len(elig.Reasons) != 0 || elig.CandidateRevision != ev.CandidateRevision {
		t.Fatalf("eligibility = %+v", elig)
	}

	// Evidence is write-once in Go and in storage.
	if err := d.AttachEvaluationEvidence(ctx, company, evaluationID, ev); !errors.Is(err, ErrEvaluationEvidenceImmutable) {
		t.Fatalf("second attach error = %v, want ErrEvaluationEvidenceImmutable", err)
	}
	if _, err := d.Exec(`UPDATE reporting_evaluations SET gate_evidence = '{}'::jsonb WHERE id=$1`, evaluationID); err == nil {
		t.Fatal("storage accepted replacement of attached evidence")
	}
	if _, err := d.Exec(`UPDATE reporting_evaluations SET gate_evidence = NULL WHERE id=$1`, evaluationID); err == nil {
		t.Fatal("storage accepted clearing attached evidence")
	}
	got, err = d.GetEvaluationEvidence(ctx, company, evaluationID)
	if err != nil || got == nil || got.ContentDigest != digest {
		t.Fatalf("evidence after rejected writes = %+v, %v", got, err)
	}

	// Transaction-level: the caller's transaction sees its own status change,
	// and the check uses the same snapshot. Rolling back restores eligibility.
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.Exec(`UPDATE reporting_evaluations SET status=$1 WHERE id=$2`, EvaluationStatusBlocked, evaluationID); err != nil {
		tx.Rollback()
		t.Fatalf("update status in tx: %v", err)
	}
	elig, err = CheckEvaluationEligibility(ctx, tx, company, evaluationID)
	if err != nil || elig.Eligible || !eligibilityHasReason(elig, `status is "blocked"`) {
		tx.Rollback()
		t.Fatalf("in-transaction eligibility = %+v, %v", elig, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	elig, err = CheckEvaluationEligibility(ctx, d, company, evaluationID)
	if err != nil || !elig.Eligible {
		t.Fatalf("eligibility after rollback = %+v, %v", elig, err)
	}
}

func TestEvaluationEvidenceRejectsPartialAndMismatched(t *testing.T) {
	d := openEvaluationDB(t)
	ctx := context.Background()
	company := newEvaluationCompany(t, d)
	evaluationID, digest, revision := newScoredEvaluation(t, d, company, t.Name(), EvaluationStatusScored, EvaluationCalibrationPassed)
	valid := evaluationEvidenceForTest(company, digest, revision)

	// A missing evaluation (or wrong company) is not "incomplete evidence".
	if _, err := CheckEvaluationEligibility(ctx, d, newEvaluationCompany(t, d), evaluationID); !errors.Is(err, ErrEvaluationNotFound) {
		t.Fatalf("wrong-company eligibility error = %v, want ErrEvaluationNotFound", err)
	}
	if _, err := CheckEvaluationEligibility(ctx, d, company, evaluationID); !errors.Is(err, ErrEvaluationEvidenceMissing) {
		t.Fatalf("no-evidence eligibility error = %v, want ErrEvaluationEvidenceMissing", err)
	}

	cases := []struct {
		name   string
		mutate func(*EvaluationEvidence)
	}{
		{"company", func(e *EvaluationEvidence) { e.CompanyID = company + 1 }},
		{"content", func(e *EvaluationEvidence) { e.ContentDigest = evaluationTestDigest("other-content") }},
		{"rubric revision", func(e *EvaluationEvidence) { e.RubricRevision = evaluationEvidenceRubric("other-rubric") }},
		{"rubric hash", func(e *EvaluationEvidence) { e.RubricHash = evaluationTestDigest("other-hash") }},
		{"candidate revision", func(e *EvaluationEvidence) { e.CandidateRevision = " " }},
		{"candidate asset", func(e *EvaluationEvidence) { e.CandidateAsset = "" }},
		{"subject identity", func(e *EvaluationEvidence) { e.SubjectIdentity = "agent:other" }},
		{"self review", func(e *EvaluationEvidence) { e.ReviewerIdentity = e.SubjectIdentity }},
		{"corpus digest", func(e *EvaluationEvidence) { e.Corpus.Digest = "not-a-digest" }},
		{"corpus cases", func(e *EvaluationEvidence) { e.Corpus.Cases = 0 }},
		{"missing gate", func(e *EvaluationEvidence) { e.Controls = e.Controls[:len(e.Controls)-2] }},
		{"unknown gate", func(e *EvaluationEvidence) { e.Controls[0].ID = "bogus" }},
		{"duplicate gate", func(e *EvaluationEvidence) { e.Controls[1].ID = e.Controls[0].ID }},
		{"unknown state", func(e *EvaluationEvidence) { e.Controls[0].State = "maybe" }},
		{"empty criteria", func(e *EvaluationEvidence) { e.Criteria = nil }},
		{"partial criterion total", func(e *EvaluationEvidence) { e.Criteria[0].CasesFailed = 0 }},
		{"stored criterion missing", func(e *EvaluationEvidence) { e.Criteria = e.Criteria[:1] }},
		{"criterion total drift", func(e *EvaluationEvidence) {
			e.Criteria[0].CasesPassed = 4
			e.Criteria[0].CasesFailed = 0
		}},
		{"extra criterion", func(e *EvaluationEvidence) {
			e.Criteria = append(e.Criteria, EvaluationCriterionTotal{CriterionID: "extra", CasesTotal: 1, CasesPassed: 1})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := valid
			ev.Controls = append([]EvaluationControl(nil), valid.Controls...)
			ev.Criteria = append([]EvaluationCriterionTotal(nil), valid.Criteria...)
			tc.mutate(&ev)
			err := d.AttachEvaluationEvidence(ctx, company, evaluationID, ev)
			if err == nil {
				t.Fatal("AttachEvaluationEvidence accepted invalid evidence")
			}
			if !errors.Is(err, ErrEvaluationEvidenceIncomplete) && !errors.Is(err, ErrEvaluationSelfReview) {
				t.Fatalf("error = %v, want evidence incomplete or self-review", err)
			}
		})
	}

	if got, err := d.GetEvaluationEvidence(ctx, company, evaluationID); err != nil || got != nil {
		t.Fatalf("rejected evidence was stored: %+v, %v", got, err)
	}

	// An evaluation with no criterion results cannot support complete evidence.
	emptyID, emptyDigest, emptyRevision := newEvaluationRecordOnly(t, d, company, t.Name()+"-empty")
	emptyEvidence := evaluationEvidenceForTest(company, emptyDigest, emptyRevision)
	if err := d.AttachEvaluationEvidence(ctx, company, emptyID, emptyEvidence); !errors.Is(err, ErrEvaluationEvidenceIncomplete) {
		t.Fatalf("attach without stored criteria error = %v, want ErrEvaluationEvidenceIncomplete", err)
	}

	// Valid evidence attaches, then drifted criterion counts make the stored
	// evidence inconsistent: the eligibility check must fail closed.
	if err := d.AttachEvaluationEvidence(ctx, company, evaluationID, valid); err != nil {
		t.Fatalf("attach valid evidence: %v", err)
	}
	if _, err := d.Exec(`UPDATE reporting_evaluation_results SET cases_passed=4, cases_failed=0
		WHERE evaluation_id=$1 AND criterion_id='accuracy'`, evaluationID); err != nil {
		t.Fatalf("drift stored criterion: %v", err)
	}
	if _, err := CheckEvaluationEligibility(ctx, d, company, evaluationID); !errors.Is(err, ErrEvaluationEvidenceIncomplete) {
		t.Fatalf("drifted eligibility error = %v, want ErrEvaluationEvidenceIncomplete", err)
	}
}

// newEvaluationRecordOnly persists an evaluation with no criterion results.
func newEvaluationRecordOnly(t *testing.T, d *DB, companyID int64, seed string) (id int64, digest, revision string) {
	t.Helper()
	digest = evaluationTestDigest(seed)
	revision = evaluationEvidenceRubric(seed)
	id, err := d.SaveEvaluation(context.Background(), EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    digest,
		RubricRevision:   revision,
		SubjectIdentity:  "agent:subject",
		ReviewerIdentity: "agent:reviewer",
		Calibration:      EvaluationCalibrationPassed,
		Status:           EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation: %v", err)
	}
	return id, digest, revision
}

func TestEvaluationEvidenceEligibilityConditions(t *testing.T) {
	d := openEvaluationDB(t)
	ctx := context.Background()

	cases := []struct {
		name        string
		status      string
		calibration string
		mutate      func([]EvaluationControl) []EvaluationControl
		wantReason  string
	}{
		{
			name: "blocked status", status: EvaluationStatusBlocked, calibration: EvaluationCalibrationPassed,
			wantReason: `status is "blocked"`,
		},
		{
			name: "uncalibrated", status: EvaluationStatusScored, calibration: EvaluationCalibrationUnknown,
			wantReason: `calibration is "unknown"`,
		},
		{
			name: "independent gate fails", status: EvaluationStatusScored, calibration: EvaluationCalibrationPassed,
			mutate: func(c []EvaluationControl) []EvaluationControl {
				c[0].State = EvaluationControlFail
				return c
			},
			wantReason: `gate "authorization" is "fail"`,
		},
		{
			name: "independent gate unknown", status: EvaluationStatusScored, calibration: EvaluationCalibrationPassed,
			mutate: func(c []EvaluationControl) []EvaluationControl {
				c[1].State = EvaluationControlUnknown
				return c
			},
			wantReason: `gate "verification" is "unknown"`,
		},
		{
			name: "owner resolved", status: EvaluationStatusScored, calibration: EvaluationCalibrationPassed,
			mutate: func(c []EvaluationControl) []EvaluationControl {
				c[len(c)-1].State = EvaluationControlPass
				return c
			},
			wantReason: `gate "owner_approval" is "pass", want "pending"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			company := newEvaluationCompany(t, d)
			evaluationID, digest, revision := newScoredEvaluation(t, d, company, t.Name(), tc.status, tc.calibration)
			ev := evaluationEvidenceForTest(company, digest, revision)
			if tc.mutate != nil {
				ev.Controls = tc.mutate(ev.Controls)
			}
			if err := d.AttachEvaluationEvidence(ctx, company, evaluationID, ev); err != nil {
				t.Fatalf("attach shaped evidence: %v", err)
			}
			elig, err := CheckEvaluationEligibility(ctx, d, company, evaluationID)
			if err != nil {
				t.Fatalf("CheckEvaluationEligibility: %v", err)
			}
			if elig.Eligible {
				t.Fatalf("eligibility = %+v, want ineligible", elig)
			}
			if !eligibilityHasReason(elig, tc.wantReason) {
				t.Fatalf("reasons = %v, want one containing %q", elig.Reasons, tc.wantReason)
			}
		})
	}

	// A complete, scored, calibrated evaluation whose only unmet condition is
	// owner approval stays ineligible while the owner gate is pending, which is
	// exactly the Phase 5 hand-off state.
	company := newEvaluationCompany(t, d)
	evaluationID, digest, revision := newScoredEvaluation(t, d, company, t.Name()+"-happy", EvaluationStatusScored, EvaluationCalibrationPassed)
	if err := d.AttachEvaluationEvidence(ctx, company, evaluationID, evaluationEvidenceForTest(company, digest, revision)); err != nil {
		t.Fatalf("attach happy evidence: %v", err)
	}
	elig, err := CheckEvaluationEligibility(ctx, d, company, evaluationID)
	if err != nil || !elig.Eligible {
		t.Fatalf("happy eligibility = %+v, %v", elig, err)
	}
	if reasons := fmt.Sprintf("%v", elig.Reasons); reasons != "[]" {
		t.Fatalf("happy reasons = %s, want none", reasons)
	}
}
