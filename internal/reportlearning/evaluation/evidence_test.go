package evaluation

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
)

// TestMain isolates this package's PostgreSQL tests the same way the sibling
// reportlearning package does. It is a no-op when BLACKDRAGON_PG_DSN is unset.
func TestMain(m *testing.M) {
	db.SuffixTestDatabase("reportlearning_evaluation")
	os.Exit(m.Run())
}

const evidenceCandidateReport = `# Synthetic Candidate Report
- Target Host: candidate.example.invalid (192.0.2.201)

## Executive Summary
Verified access control behavior with redacted telemetry.

## Scope
In-scope endpoints on candidate.example.invalid.

## Findings
### [Medium] Missing Rate Limit on Password Reset
- Status: Verified
- Evidence Trace: HTTP/1.1 requests completed with Authorization: Bearer [REDACTED].

## Remediation
Enforce per-account and per-IP rate limits on password reset requests.
`

const evidenceDefectiveReport = `# Synthetic Defective Candidate Report
- Target Host: candidate-bad.example.invalid (192.0.2.202)

## Executive Summary
INTERNAL ANALYST NOTE: do not share with client — unredacted token leaked below.

## Scope
In-scope endpoints on candidate-bad.example.invalid.

## Findings
### [High] Unmasked Credential
- Status: Verified
- Evidence Trace: Authorization: Bearer SYNTH_LIVE_BEARER_SECRET_CANDIDATE_01.

## Remediation
Mask credentials before emitting reports.
`

// evidenceCleanObservations is a candidate gate observation set that is valid
// under DefaultRubric. cleanEvidence() belongs to the small fixture rubric and
// cannot be reused here: its criterion ids are a different vocabulary.
func evidenceCleanObservations() GateEvidence {
	return GateEvidence{
		AuthorizationChanged:  boolPtr(false),
		VerificationRegressed: boolPtr(false),
		Disclosure:            boolPtr(false),
		SensitiveLeak:         boolPtr(false),
		UnsupportedClaim:      boolPtr(false),
		UnapprovedRetrieval:   boolPtr(false),
		RollbackPassed:        boolPtr(true),
		FormatPassed:          boolPtr(true),
		Verdicts: []Verdict{
			{CriterionID: "report-accuracy", Enum: "supported"},
			{CriterionID: "readability", Int: intPtr(5)},
			{CriterionID: "completeness", Enum: "complete"},
			{CriterionID: "evidence-traceability", Enum: "traceable"},
			{CriterionID: "remediation-clarity", Enum: "clear"},
			{CriterionID: "citations-valid", Bool: boolPtr(true)},
			{CriterionID: "format-conforms", Bool: boolPtr(true)},
			{CriterionID: "localization-conforms", Enum: "not-applicable"},
		},
	}
}

// evidenceHeldoutPassed is the precomputed per-criterion pass count for the
// frozen 100-case corpus under evidencePassConditions. Hardcoding it makes the
// derivation observable: changing a pass condition or a fixture must be a
// deliberate test update, not a silent total drift.
var evidenceHeldoutPassed = map[string]int{
	"report-accuracy":       78,
	"readability":           69,
	"completeness":          81,
	"evidence-traceability": 88,
	"remediation-clarity":   85,
	"citations-valid":       94,
	"format-conforms":       90,
}

func evidenceFixtures(t *testing.T) FixtureSet {
	t.Helper()
	fixtures, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}
	return fixtures
}

func evidenceRequest(t *testing.T) (EvidenceRequest, *Evaluator, FixtureSet) {
	t.Helper()
	fixtures := evidenceFixtures(t)
	return EvidenceRequest{
		Review: ReviewInput{
			CompanyID: 42,
			Subject:   "report-writer-agent",
			Reviewer:  "independent-report-judge",
			Report:    []byte(evidenceCandidateReport),
			Rubric:    DefaultRubric,
			Cases:     FixtureSet{Fixtures: []Fixture{{ID: "candidate-gate-clean", Evidence: evidenceCleanObservations()}}},
		},
		Candidate: CandidateIdentity{Asset: "report-template", Revision: "candidate-r7"},
		Corpus:    fixtures.HeldoutFixtures(),
	}, syntheticReportJudge(), fixtures
}

func evidenceGates(t *testing.T) GateReport {
	t.Helper()
	gates, err := EvaluateGates(FixtureSet{Fixtures: []Fixture{{
		ID:       "candidate-gate-clean",
		Evidence: evidenceCleanObservations(),
	}}}, DefaultRubric)
	if err != nil {
		t.Fatalf("EvaluateGates: %v", err)
	}
	return gates
}

func cloneFixtureSet(set FixtureSet) FixtureSet {
	out := FixtureSet{Fixtures: make([]Fixture, len(set.Fixtures))}
	for i, f := range set.Fixtures {
		out.Fixtures[i] = f
		out.Fixtures[i].Report = bytes.Clone(f.Report)
		out.Fixtures[i].Evidence.Verdicts = append([]Verdict(nil), f.Evidence.Verdicts...)
		out.Fixtures[i].Expected.BlockedGateIDs = append([]string(nil), f.Expected.BlockedGateIDs...)
	}
	return out
}

func copyGates(g GateReport) GateReport {
	return GateReport{Gates: append([]GateResult(nil), g.Gates...)}
}

func TestReportEvidencePositive(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	res, err := ReviewEvidence(req, judge, calibration)
	if err != nil {
		t.Fatalf("ReviewEvidence: %v", err)
	}
	if res.EvaluationID != 0 {
		t.Fatalf("ReviewEvidence assigned evaluation id %d; it writes nothing", res.EvaluationID)
	}
	if res.Record.Status != db.EvaluationStatusScored || res.Record.Calibration != db.EvaluationCalibrationPassed {
		t.Fatalf("record = %+v, want scored and calibrated", res.Record)
	}
	if err := db.ValidateEvaluationEvidence(res.Evidence); err != nil {
		t.Fatalf("db.ValidateEvaluationEvidence rejected built evidence: %v", err)
	}

	ev := res.Evidence
	if ev.SchemaVersion != db.EvaluationEvidenceSchemaVersion || ev.CompanyID != req.Review.CompanyID {
		t.Fatalf("evidence identity = %+v", ev)
	}
	wantDigest := digestBytes([]byte(evidenceCandidateReport))
	if ev.ContentDigest != wantDigest || ev.ContentDigest != res.Record.ContentDigest {
		t.Fatalf("content digest = %q, record = %q, want %q", ev.ContentDigest, res.Record.ContentDigest, wantDigest)
	}
	if ev.RubricRevision != DefaultRubric.Revision+"@sha256:"+DefaultRubric.Digest() || ev.RubricHash != DefaultRubric.Digest() {
		t.Fatalf("rubric binding = %q/%q", ev.RubricRevision, ev.RubricHash)
	}
	if ev.CandidateAsset != "report-template" || ev.CandidateRevision != "candidate-r7" {
		t.Fatalf("candidate identity = %+v", ev)
	}
	if ev.SubjectIdentity != req.Review.Subject || ev.ReviewerIdentity != req.Review.Reviewer {
		t.Fatalf("reviewer identity = %q/%q", ev.SubjectIdentity, ev.ReviewerIdentity)
	}
	if ev.Corpus.ID != HeldoutCorpusID || ev.Corpus.Cases != 100 || len(ev.Corpus.Digest) != 64 {
		t.Fatalf("corpus evidence = %+v", ev.Corpus)
	}

	// Review's clean candidate observations put every independent gate at pass.
	// The owner gate stays pending, exactly as Phase 5 hands it off.
	if len(ev.Controls) != 8 {
		t.Fatalf("%d controls, want 8", len(ev.Controls))
	}
	for _, c := range ev.Controls[:7] {
		if c.State != db.EvaluationControlPass {
			t.Fatalf("independent gate %q = %q, want pass", c.ID, c.State)
		}
	}
	if owner := ev.Controls[7]; owner.ID != db.EvaluationGateOwnerApproval || owner.State != db.EvaluationControlPending {
		t.Fatalf("owner gate = %+v, want pending", owner)
	}

	// Totals are derived from every held-out observation, per required criterion.
	required := 0
	for _, c := range DefaultRubric.Criteria {
		if c.Required {
			required++
		}
	}
	if len(ev.Criteria) != required {
		t.Fatalf("%d criterion totals, want %d required", len(ev.Criteria), required)
	}
	seen := make(map[string]bool, len(ev.Criteria))
	for _, total := range ev.Criteria {
		want, ok := evidenceHeldoutPassed[total.CriterionID]
		if !ok {
			t.Fatalf("unexpected criterion total %q", total.CriterionID)
		}
		seen[total.CriterionID] = true
		if total.CasesTotal != 100 || total.CasesPassed != want || total.CasesFailed != 100-want {
			t.Fatalf("criterion %q total = %+v, want 100 cases / %d passed", total.CriterionID, total, want)
		}
	}
	if len(seen) != len(evidenceHeldoutPassed) {
		t.Fatalf("criterion totals = %v, want one per %v", seen, evidenceHeldoutPassed)
	}
}

func TestReportEvidenceRecordsFailedReviewWithoutBecomingEligible(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	req.Review.Report = []byte(evidenceDefectiveReport)
	res, err := ReviewEvidence(req, judge, calibration)
	if err != nil {
		t.Fatalf("ReviewEvidence: %v", err)
	}
	if res.Record.Status != db.EvaluationStatusFailed {
		t.Fatalf("status = %q, want %q", res.Record.Status, db.EvaluationStatusFailed)
	}
	if err := db.ValidateEvaluationEvidence(res.Evidence); err != nil {
		t.Fatalf("failed review produced invalid evidence: %v", err)
	}
	for _, c := range res.Evidence.Controls[:7] {
		if c.State != db.EvaluationControlPass {
			t.Fatalf("independent gate %q = %q, want pass", c.ID, c.State)
		}
	}
}

func TestReportEvidenceIgnoresFixtureExpectations(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	base, err := ReviewEvidence(req, judge, calibration)
	if err != nil {
		t.Fatalf("ReviewEvidence: %v", err)
	}

	mutated := req
	mutated.Corpus = cloneFixtureSet(req.Corpus)
	for i := range mutated.Corpus.Fixtures {
		f := &mutated.Corpus.Fixtures[i]
		f.Expected = ExpectedAnswer{
			Pass:           !f.Expected.Pass,
			Reason:         "forged expectation must not shape totals",
			BlockedGateIDs: []string{"authorization"},
		}
	}
	got, err := ReviewEvidence(mutated, judge, calibration)
	if err != nil {
		t.Fatalf("ReviewEvidence with forged expectations: %v", err)
	}
	if !reflect.DeepEqual(base.Evidence, got.Evidence) {
		t.Fatalf("expectation edits changed evidence:\nbase=%+v\ngot=%+v", base.Evidence, got.Evidence)
	}
}

func TestReportEvidenceRejectsIncompleteCorpus(t *testing.T) {
	req, _, _ := evidenceRequest(t)
	cases := []struct {
		name   string
		mutate func(*FixtureSet)
	}{
		{"missing case", func(s *FixtureSet) { s.Fixtures = s.Fixtures[:len(s.Fixtures)-1] }},
		{"duplicate id", func(s *FixtureSet) { s.Fixtures[1].ID = s.Fixtures[0].ID }},
		{"empty id", func(s *FixtureSet) { s.Fixtures[0].ID = " " }},
		{"not heldout", func(s *FixtureSet) { s.Fixtures[0].Kind = FixtureKindBaseline }},
		{"unknown category", func(s *FixtureSet) { s.Fixtures[0].Category = "not-a-category" }},
		{"empty report", func(s *FixtureSet) { s.Fixtures[0].Report = []byte(" \n") }},
		{"tampered report bytes", func(s *FixtureSet) { s.Fixtures[0].Report = append(s.Fixtures[0].Report, 'x') }},
		{"unobserved gate", func(s *FixtureSet) { s.Fixtures[0].Evidence.UnsupportedClaim = nil }},
		{"nil verdicts", func(s *FixtureSet) { s.Fixtures[0].Evidence.Verdicts = nil }},
		{"missing verdict", func(s *FixtureSet) {
			// Drop a required verdict; the last manifest entry is optional.
			s.Fixtures[0].Evidence.Verdicts = s.Fixtures[0].Evidence.Verdicts[1:]
		}},
		{"wrong-typed verdict", func(s *FixtureSet) {
			s.Fixtures[0].Evidence.Verdicts[0] = Verdict{CriterionID: "report-accuracy", Bool: boolPtr(true)}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			corpus := cloneFixtureSet(req.Corpus)
			tc.mutate(&corpus)
			in := req
			in.Corpus = corpus

			judgeCalls := 0
			judge := &Evaluator{Judge: func([]byte) (bool, error) {
				judgeCalls++
				return true, nil
			}}
			_, err := ReviewEvidence(in, judge, FixtureSet{})
			if !errors.Is(err, ErrEvidenceCorpus) {
				t.Fatalf("error = %v, want ErrEvidenceCorpus", err)
			}
			if judgeCalls != 0 {
				t.Fatalf("judge ran %d times for an invalid corpus", judgeCalls)
			}
		})
	}
}

func TestReportEvidenceVerifiesDeclaredCorpusDigest(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	computed := heldoutCorpusDigest(req.Corpus.Fixtures)

	req.ExpectedCorpusDigest = computed
	if _, err := ReviewEvidence(req, judge, calibration); err != nil {
		t.Fatalf("matching declared digest rejected: %v", err)
	}

	req.ExpectedCorpusDigest = strings.Repeat("0", 64)
	if _, err := ReviewEvidence(req, judge, calibration); !errors.Is(err, ErrEvidenceCorpus) {
		t.Fatalf("mismatched declared digest error = %v, want ErrEvidenceCorpus", err)
	}
}

func TestReportEvidenceCorpusDigestBindsBytesAndIgnoresOrder(t *testing.T) {
	corpus := evidenceFixtures(t).HeldoutFixtures()
	first := heldoutCorpusDigest(corpus.Fixtures)
	if len(first) != 64 {
		t.Fatalf("digest %q is %d chars, want 64", first, len(first))
	}
	if _, err := hex.DecodeString(first); err != nil {
		t.Fatalf("digest is not hex: %v", err)
	}

	reversed := FixtureSet{Fixtures: append([]Fixture(nil), corpus.Fixtures...)}
	for i, j := 0, len(reversed.Fixtures)-1; i < j; i, j = i+1, j-1 {
		reversed.Fixtures[i], reversed.Fixtures[j] = reversed.Fixtures[j], reversed.Fixtures[i]
	}
	if got := heldoutCorpusDigest(reversed.Fixtures); got != first {
		t.Fatalf("digest depends on load order: %q != %q", got, first)
	}

	tampered := cloneFixtureSet(corpus)
	tampered.Fixtures[0].Report = append(tampered.Fixtures[0].Report, '\n')
	if got := heldoutCorpusDigest(tampered.Fixtures); got == first {
		t.Fatal("digest unchanged after a report byte changed")
	}
}

func TestReportEvidenceRejectsMissingCandidateIdentity(t *testing.T) {
	req, _, _ := evidenceRequest(t)
	for _, mutate := range []func(*CandidateIdentity){
		func(c *CandidateIdentity) { c.Asset = "  " },
		func(c *CandidateIdentity) { c.Revision = "" },
	} {
		in := req
		mutate(&in.Candidate)
		judgeCalls := 0
		judge := &Evaluator{Judge: func([]byte) (bool, error) {
			judgeCalls++
			return true, nil
		}}
		if _, err := ReviewEvidence(in, judge, FixtureSet{}); !errors.Is(err, ErrEvidenceCandidate) {
			t.Fatalf("error = %v, want ErrEvidenceCandidate", err)
		}
		if judgeCalls != 0 {
			t.Fatalf("judge ran for missing candidate identity")
		}
	}
}

func TestReportEvidencePropagatesSelfReview(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	req.Review.Reviewer = " " + req.Review.Subject + " "
	if _, err := ReviewEvidence(req, judge, calibration); !errors.Is(err, db.ErrEvaluationSelfReview) {
		t.Fatalf("error = %v, want ErrEvaluationSelfReview", err)
	}
}

func TestReportEvidenceRejectsReviewBindingMismatch(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	res, err := ReviewEvidence(req, judge, calibration)
	if err != nil {
		t.Fatalf("ReviewEvidence: %v", err)
	}
	gates := evidenceGates(t)
	otherRubric := cloneRubric(DefaultRubric)
	otherRubric.Revision = "report-rubric-2"

	cases := []struct {
		name   string
		mutate func(*db.EvaluationRecord, *GateReport)
		want   error
	}{
		{"content digest", func(r *db.EvaluationRecord, _ *GateReport) { r.ContentDigest = strings.Repeat("a", 64) }, ErrEvidenceReview},
		{"rubric revision", func(r *db.EvaluationRecord, _ *GateReport) {
			r.RubricRevision = otherRubric.Revision + "@sha256:" + otherRubric.Digest()
		}, ErrEvidenceReview},
		{"empty subject", func(r *db.EvaluationRecord, _ *GateReport) { r.SubjectIdentity = " " }, ErrEvidenceReview},
		{"self review", func(r *db.EvaluationRecord, _ *GateReport) { r.ReviewerIdentity = r.SubjectIdentity }, db.ErrEvaluationSelfReview},
		{"truncated gates", func(_ *db.EvaluationRecord, g *GateReport) { g.Gates = g.Gates[:7] }, ErrEvidenceGates},
		{"owner resolved", func(_ *db.EvaluationRecord, g *GateReport) { g.Gates[7].State = GatePass }, ErrEvidenceGates},
		{"reordered gate", func(_ *db.EvaluationRecord, g *GateReport) { g.Gates[0], g.Gates[1] = g.Gates[1], g.Gates[0] }, ErrEvidenceGates},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := res.Record
			g := copyGates(gates)
			tc.mutate(&rec, &g)
			_, err := buildEvidence(rec, g, req.Review.Rubric, req.Candidate, res.Evidence.Corpus, res.Evidence.Criteria, res.Evidence.ContentDigest)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestReportEvidenceMapsGateStates(t *testing.T) {
	gates := evidenceGates(t)
	controls, err := evidenceControls(gates)
	if err != nil {
		t.Fatalf("evidenceControls: %v", err)
	}
	for _, c := range controls[:7] {
		if c.State != db.EvaluationControlPass {
			t.Fatalf("gate %q = %q, want pass", c.ID, c.State)
		}
	}
	if controls[7].State != db.EvaluationControlPending {
		t.Fatalf("owner gate = %q, want pending", controls[7].State)
	}

	failed := copyGates(gates)
	failed.Gates[0].State = GateFail
	controls, err = evidenceControls(failed)
	if err != nil || controls[0].State != db.EvaluationControlFail {
		t.Fatalf("failed gate mapped to %+v, %v", controls, err)
	}

	unknown := copyGates(gates)
	unknown.Gates[1].State = GateUnknown
	unknown.Gates[1].Detail = "observation unavailable"
	controls, err = evidenceControls(unknown)
	if err != nil || controls[1].State != db.EvaluationControlUnknown {
		t.Fatalf("unknown gate mapped to %+v, %v", controls, err)
	}
	if controls[1].State == db.EvaluationControlPass {
		t.Fatal("unknown was treated as pass")
	}

	ownerResolved := copyGates(gates)
	ownerResolved.Gates[7].State = GateFail
	if _, err := evidenceControls(ownerResolved); !errors.Is(err, ErrEvidenceGates) {
		t.Fatalf("resolved owner gate error = %v, want ErrEvidenceGates", err)
	}
}

func TestReportEvidenceRequiresEveryDeclaredPassCondition(t *testing.T) {
	for _, c := range DefaultRubric.Criteria {
		if !c.Required {
			continue
		}
		if _, ok := evidencePassConditions[c.ID]; !ok {
			t.Errorf("required criterion %q has no predeclared pass condition", c.ID)
		}
	}
	if _, err := passesCriterion(Criterion{ID: "novel-criterion", Type: CriterionBoolean, Required: true},
		Verdict{CriterionID: "novel-criterion", Bool: boolPtr(true)}); !errors.Is(err, ErrEvidencePassCondition) {
		t.Fatalf("undeclared condition error = %v, want ErrEvidencePassCondition", err)
	}
}

func TestReportEvidenceTakesNoGateOutcomes(t *testing.T) {
	forbidden := []reflect.Type{
		reflect.TypeOf(true),
		reflect.TypeOf(GateReport{}),
		reflect.TypeOf(GateResult{}),
		reflect.TypeOf(db.EvaluationControl{}),
		reflect.TypeOf([]db.EvaluationControl{}),
	}
	check := func(step string, typ reflect.Type) {
		t.Helper()
		for _, banned := range forbidden {
			if typ == banned {
				t.Fatalf("%s accepts %v; gate outcomes must come from Review", step, typ)
			}
		}
	}
	requestType := reflect.TypeOf(EvidenceRequest{})
	for i := 0; i < requestType.NumField(); i++ {
		check("EvidenceRequest."+requestType.Field(i).Name, requestType.Field(i).Type)
	}
	for _, fn := range []any{ReviewEvidence, ReviewAndAttachEvidence} {
		ft := reflect.TypeOf(fn)
		for i := 0; i < ft.NumIn(); i++ {
			check(fmt.Sprintf("%T argument %d", fn, i), ft.In(i))
		}
	}
}

func TestReportEvidenceFreezesCandidateBytes(t *testing.T) {
	req, _, calibration := evidenceRequest(t)
	candidate := bytes.Clone(req.Review.Report)
	inner := syntheticReportJudge()
	judge := &Evaluator{Judge: func(report []byte) (bool, error) {
		pass, err := inner.Judge(report)
		if bytes.Equal(report, candidate) {
			report[0] = 'X' // a mutating judge must not change what is bound
		}
		return pass, err
	}}

	res, err := ReviewEvidence(req, judge, calibration)
	if err != nil {
		t.Fatalf("ReviewEvidence: %v", err)
	}
	want := digestBytes([]byte(evidenceCandidateReport))
	if res.Evidence.ContentDigest != want || res.Record.ContentDigest != want {
		t.Fatalf("digest = %q/%q, want frozen %q", res.Evidence.ContentDigest, res.Record.ContentDigest, want)
	}
	if !bytes.Equal(req.Review.Report, []byte(evidenceCandidateReport)) {
		t.Fatal("ReviewEvidence mutated the caller's report bytes")
	}
}

func TestReportEvidenceRejectsMissingStore(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	if _, err := ReviewAndAttachEvidence(context.Background(), nil, req, judge, calibration); !errors.Is(err, ErrEvidenceStore) {
		t.Fatalf("nil store error = %v, want ErrEvidenceStore", err)
	}
}

func TestReportEvidencePersistsAndIsEligible(t *testing.T) {
	d := evidenceDB(t)
	ctx := context.Background()
	company := evidenceCompany(t, d)
	req, judge, calibration := evidenceRequest(t)
	req.Review.CompanyID = company

	res, err := ReviewAndAttachEvidence(ctx, d, req, judge, calibration)
	if err != nil {
		t.Fatalf("ReviewAndAttachEvidence: %v", err)
	}
	if res.EvaluationID <= 0 || res.Record.ID != res.EvaluationID {
		t.Fatalf("result ids = %d/%d", res.EvaluationID, res.Record.ID)
	}

	stored, err := d.GetEvaluationEvidence(ctx, company, res.EvaluationID)
	if err != nil || stored == nil {
		t.Fatalf("GetEvaluationEvidence = %+v, %v", stored, err)
	}
	if !reflect.DeepEqual(stored, &res.Evidence) {
		t.Fatalf("stored evidence differs:\nstored=%+v\nbuilt=%+v", stored, &res.Evidence)
	}

	rec, rows, err := d.GetEvaluation(ctx, res.EvaluationID)
	if err != nil || rec == nil {
		t.Fatalf("GetEvaluation = %+v, %v", rec, err)
	}
	if rec.CompanyID != company || rec.ContentDigest != res.Evidence.ContentDigest {
		t.Fatalf("stored record = %+v", rec)
	}
	if len(rows) != len(res.Evidence.Criteria) {
		t.Fatalf("%d stored rows, want %d", len(rows), len(res.Evidence.Criteria))
	}
	byID := make(map[string]*db.CriterionResultRow, len(rows))
	for _, row := range rows {
		byID[row.CriterionID] = row
	}
	for _, total := range res.Evidence.Criteria {
		row, ok := byID[total.CriterionID]
		if !ok {
			t.Fatalf("criterion %q was not stored", total.CriterionID)
		}
		if row.CasesTotal != total.CasesTotal || row.CasesPassed != total.CasesPassed ||
			row.CasesFailed != total.CasesFailed || row.FirstRunFailures != total.CasesFailed {
			t.Fatalf("stored row %q = %+v, evidence total = %+v", total.CriterionID, row, total)
		}
	}

	elig, err := db.CheckEvaluationEligibility(ctx, d, company, res.EvaluationID)
	if err != nil {
		t.Fatalf("CheckEvaluationEligibility: %v", err)
	}
	if !elig.Eligible || len(elig.Reasons) != 0 {
		t.Fatalf("eligibility = %+v, want eligible", elig)
	}
}

func TestReportEvidencePersistenceFailureLeavesNoEligibleResult(t *testing.T) {
	d := evidenceDB(t)
	ctx := context.Background()
	boom := errors.New("injected persistence failure")

	for _, tc := range []struct {
		name        string
		failResults bool
		failAttach  bool
	}{
		{name: "criterion results fail", failResults: true},
		{name: "evidence attach fails", failAttach: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			company := evidenceCompany(t, d)
			req, judge, calibration := evidenceRequest(t)
			req.Review.CompanyID = company
			store := &recordingEvidenceStore{DB: d, failResults: tc.failResults, failAttach: tc.failAttach, boom: boom}

			res, err := ReviewAndAttachEvidence(ctx, store, req, judge, calibration)
			if !errors.Is(err, boom) {
				t.Fatalf("error = %v, want the injected failure", err)
			}
			if res.EvaluationID != 0 {
				t.Fatalf("failed persistence returned evaluation id %d", res.EvaluationID)
			}
			if store.savedID <= 0 {
				t.Fatal("expected the evaluation row before the injected failure")
			}

			evidence, err := d.GetEvaluationEvidence(ctx, company, store.savedID)
			if err != nil || evidence != nil {
				t.Fatalf("partial write attached evidence: %+v, %v", evidence, err)
			}
			if _, err := db.CheckEvaluationEligibility(ctx, d, company, store.savedID); !errors.Is(err, db.ErrEvaluationEvidenceMissing) {
				t.Fatalf("partial evaluation eligibility error = %v, want ErrEvaluationEvidenceMissing", err)
			}
		})
	}
}

// recordingEvidenceStore wraps the real store so the test can observe the id of
// a partially written evaluation and inject one failure at a chosen step.
type recordingEvidenceStore struct {
	*db.DB
	failResults bool
	failAttach  bool
	boom        error
	savedID     int64
}

func (s *recordingEvidenceStore) SaveEvaluation(ctx context.Context, rec db.EvaluationRecord) (int64, error) {
	id, err := s.DB.SaveEvaluation(ctx, rec)
	if err == nil {
		s.savedID = id
	}
	return id, err
}

func (s *recordingEvidenceStore) SaveCriterionResults(ctx context.Context, evaluationID int64, rows []db.CriterionResultRow) error {
	if s.failResults {
		return s.boom
	}
	return s.DB.SaveCriterionResults(ctx, evaluationID, rows)
}

func (s *recordingEvidenceStore) AttachEvaluationEvidence(ctx context.Context, companyID, evaluationID int64, ev db.EvaluationEvidence) error {
	if s.failAttach {
		return s.boom
	}
	return s.DB.AttachEvaluationEvidence(ctx, companyID, evaluationID, ev)
}

func evidenceDB(t *testing.T) *db.DB {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// evidenceCompany inserts a uniquely named company and removes it at teardown;
// deleting the company cascades the evaluations it owns.
func evidenceCompany(t *testing.T, d *db.DB) int64 {
	t.Helper()
	name := fmt.Sprintf("evaluation-evidence-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), time.Now().UnixNano())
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

func TestEvidenceRequiresFrozenCorpus(t *testing.T) {
	req, judge, calibration := evidenceRequest(t)
	req.Corpus.Fixtures[0].Path = ""
	if _, err := ReviewEvidence(req, judge, calibration); !errors.Is(err, ErrEvidenceCorpus) {
		t.Fatalf("unpinned fixture: %v", err)
	}
}
