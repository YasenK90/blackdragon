package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"testing"
)

func evaluationRunTestInput(companyID int64, seed string) EvaluationRunInput {
	hex := func(s string) string { return evaluationTestDigest(seed + ":" + s) }
	return EvaluationRunInput{
		CompanyID:             companyID,
		IdempotencyKey:        "key-" + seed,
		DraftJSON:             []byte(`{"id":"draft","kind":"summary"}`),
		DraftDigest:           hex("draft"),
		ContentDigest:         hex("content"),
		EvaluationInputID:     hex("input"),
		BaselineOutputDigest:  hex("baseline"),
		CandidateOutputDigest: hex("candidate"),
		RubricRevision:        "report-rubric-1@sha256:" + hex("rubric"),
		RubricHash:            hex("rubric"),
		CorpusID:              "reporting-heldout-v1",
		CorpusDigest:          hex("corpus"),
		CorpusCases:           100,
		ReviewerIdentity:      "reviewer:test",
		SubjectIdentity:       "owner:test",
		Controls:              []byte(`{"fixture_id":"heldout","judge":"reviewer:test"}`),
		ImprovementTarget:     "improve clarity",
		AcceptableVariation:   "no regression",
		CreatedBy:             "owner",
	}
}

func TestEvaluationRunCreateIdempotentConflictAndUpdate(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	otherCompany := newEvaluationCompany(t, d)
	ctx := context.Background()
	in := evaluationRunTestInput(company, "run-1")

	run, created, err := d.CreateOrGetEvaluationRun(ctx, in)
	if err != nil || !created || run == nil {
		t.Fatalf("CreateOrGetEvaluationRun = %+v created=%v err=%v", run, created, err)
	}
	if run.Status != EvaluationRunStatusRunning || run.Calibration != EvaluationCalibrationUnknown {
		t.Fatalf("new run status/calibration = %q/%q", run.Status, run.Calibration)
	}
	same, created, err := d.CreateOrGetEvaluationRun(ctx, in)
	if err != nil || created || same.ID != run.ID {
		t.Fatalf("idempotent retry = %+v created=%v err=%v", same, created, err)
	}

	edited := in
	edited.DraftJSON = []byte(`{"id":"draft","kind":"summary","edited":true}`)
	edited.DraftDigest = evaluationTestDigest("different-draft")
	if _, _, err := d.CreateOrGetEvaluationRun(ctx, edited); !errors.Is(err, ErrEvaluationRunConflict) {
		t.Fatalf("conflict error = %v, want ErrEvaluationRunConflict", err)
	}
	var count int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_evaluation_runs WHERE company_id=$1`, company).Scan(&count); err != nil || count != 1 {
		t.Fatalf("run count after conflict = %d, %v", count, err)
	}

	baseID, err := d.SaveEvaluation(ctx, EvaluationRecord{
		CompanyID: company, ContentDigest: in.BaselineOutputDigest, RubricRevision: in.RubricRevision,
		SubjectIdentity: in.SubjectIdentity, ReviewerIdentity: in.ReviewerIdentity,
		Calibration: EvaluationCalibrationPassed, Status: EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation baseline: %v", err)
	}
	candID, err := d.SaveEvaluation(ctx, EvaluationRecord{
		CompanyID: company, ContentDigest: in.CandidateOutputDigest, RubricRevision: in.RubricRevision,
		SubjectIdentity: in.SubjectIdentity, ReviewerIdentity: in.ReviewerIdentity,
		Calibration: EvaluationCalibrationPassed, Status: EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation candidate: %v", err)
	}
	if err := d.UpdateEvaluationRun(ctx, company, run.ID, EvaluationRunResult{
		Calibration: EvaluationCalibrationPassed, Status: EvaluationRunStatusScored,
		BaselineEvaluationID: &baseID, CandidateEvaluationID: &candID,
	}); err != nil {
		t.Fatalf("UpdateEvaluationRun: %v", err)
	}
	stored, err := d.GetEvaluationRun(ctx, company, run.ID)
	if err != nil || stored == nil {
		t.Fatalf("GetEvaluationRun = %+v, %v", stored, err)
	}
	if stored.Status != EvaluationRunStatusScored || stored.Calibration != EvaluationCalibrationPassed ||
		stored.BaselineEvaluationID == nil || *stored.BaselineEvaluationID != baseID ||
		stored.CandidateEvaluationID == nil || *stored.CandidateEvaluationID != candID || stored.CompletedAt == nil {
		t.Fatalf("updated run = %+v", stored)
	}
	if stored.DraftDigest != in.DraftDigest || stored.ContentDigest != in.ContentDigest || stored.ImprovementTarget != in.ImprovementTarget {
		t.Fatal("UpdateEvaluationRun changed frozen fields")
	}
	if cross, err := d.GetEvaluationRun(ctx, otherCompany, run.ID); err != nil || cross != nil {
		t.Fatalf("cross-company run = %+v, %v", cross, err)
	}
	byKey, err := d.GetEvaluationRunByIdempotencyKey(ctx, company, in.IdempotencyKey)
	if err != nil || byKey == nil || byKey.ID != run.ID {
		t.Fatalf("by key = %+v, %v", byKey, err)
	}
	found, err := LookupEvaluationRunByCandidateEvaluation(ctx, d, company, candID)
	if err != nil || found == nil || found.ID != run.ID {
		t.Fatalf("lookup by candidate = %+v, %v", found, err)
	}

	// Explicit pairing: comparison rows persist only against the linked run
	// with matching input/output digests, while legacy same-digest rules remain.
	paired := []EvaluationComparisonRow{{
		CriterionID: "report-accuracy", BaselinePassed: 1, CandidatePassed: 1, CasesTotal: 1,
		EvaluationInputID: in.EvaluationInputID, BaselineOutputDigest: in.BaselineOutputDigest,
		CandidateOutputDigest: in.CandidateOutputDigest,
	}}
	if err := d.SaveComparison(ctx, baseID, candID, paired); err != nil {
		t.Fatalf("SaveComparison paired: %v", err)
	}
	rows, err := d.ListEvaluationComparisonRows(ctx, baseID, candID)
	if err != nil || len(rows) != 1 || rows[0].EvaluationInputID != in.EvaluationInputID ||
		rows[0].BaselineOutputDigest != in.BaselineOutputDigest || rows[0].CandidateOutputDigest != in.CandidateOutputDigest {
		t.Fatalf("paired comparison rows = %+v, %v", rows, err)
	}
	bad := paired
	bad[0].CriterionID = "readability"
	bad[0].EvaluationInputID = evaluationTestDigest("wrong-input")
	if err := d.SaveComparison(ctx, baseID, candID, bad); err == nil {
		t.Fatal("SaveComparison accepted mismatched explicit pairing")
	}

	// Missing evidence still fails closed.
	if _, err := CheckEvaluationEligibility(ctx, d, company, candID); !errors.Is(err, ErrEvaluationEvidenceMissing) {
		t.Fatalf("eligibility of unevidenced evaluation = %v, want ErrEvaluationEvidenceMissing", err)
	}
}

func TestEvaluationRunMigration0047Recorded(t *testing.T) {
	d := openEvaluationDB(t)
	content, err := fs.ReadFile(migrationsFS(), "0047_reporting_evaluation_runs.sql")
	if err != nil {
		t.Fatalf("read 0047: %v", err)
	}
	sum := sha256.Sum256(content)
	var name, checksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=47`).Scan(&name, &checksum); err != nil {
		t.Fatalf("schema_migrations row 47: %v", err)
	}
	if name != "0047_reporting_evaluation_runs.sql" || checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("migration 47 = %q/%q, want checksum %s", name, checksum, hex.EncodeToString(sum[:]))
	}
	for _, col := range []string{"evaluation_input_id", "baseline_output_digest", "candidate_output_digest"} {
		var ok bool
		if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name='reporting_evaluation_comparisons' AND column_name=$1)`, col).Scan(&ok); err != nil || !ok {
			t.Fatalf("comparison pairing column %q exists=%v err=%v", col, ok, err)
		}
	}
}
