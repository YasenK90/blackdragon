package evaluation

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

func workflowFixtures(t *testing.T) FixtureSet {
	t.Helper()
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}
	return set
}

func TestDeterministicReviewerCalibratesOnRealFixtures(t *testing.T) {
	set := workflowFixtures(t)
	reviewer := DeterministicReviewer{}
	if reviewer.Identity() != DefaultReviewerIdentity {
		t.Fatalf("identity = %q, want default", reviewer.Identity())
	}
	res, err := Calibrate(ReviewerEvaluator(reviewer, DefaultRubric), set)
	if err != nil {
		t.Fatalf("Calibrate: %v", err)
	}
	if res.State != db.EvaluationCalibrationPassed {
		t.Fatalf("calibration = %+v, want passed", res)
	}
	if res.TruePass == 0 || res.FalsePass != 0 || res.TrueFail == 0 || res.FalseFail != 0 {
		t.Fatalf("calibration counters = %+v", res)
	}
}

func TestEvaluateCorpusDerivesObservationsAndCompleteDenominators(t *testing.T) {
	set := workflowFixtures(t)
	heldout := set.HeldoutFixtures()
	baseline := BaselineReports(heldout)
	changes := []TextChange{
		{Before: "- Rubric Revision: report-rubric-1", After: "- Rubric Revision: report-rubric-1\n- Synthetic Evaluation Revision: eval-1"},
	}
	candidate := CandidateReports(heldout, changes)
	res, err := EvaluateCorpus(DeterministicReviewer{}, DefaultRubric, set, baseline, candidate)
	if err != nil {
		t.Fatalf("EvaluateCorpus: %v", err)
	}
	if res.Calibration.State != db.EvaluationCalibrationPassed {
		t.Fatalf("calibration = %+v", res.Calibration)
	}
	if res.Cases != 100 || res.CorpusID != HeldoutCorpusID || len(res.CorpusDigest) != 64 {
		t.Fatalf("corpus identity = %d/%q/%q", res.Cases, res.CorpusID, res.CorpusDigest)
	}
	if res.Baseline.OutputDigest == res.Candidate.OutputDigest {
		t.Fatal("candidate output digest did not change after an applied text change")
	}
	for _, side := range []CorpusSide{res.Baseline, res.Candidate} {
		if len(side.Criteria) != 7 {
			t.Fatalf("criteria = %d, want 7", len(side.Criteria))
		}
		for _, c := range side.Criteria {
			if c.CasesTotal != 100 || c.CasesPassed+c.CasesFailed != 100 {
				t.Fatalf("criterion %q has incomplete denominator: %+v", c.CriterionID, c)
			}
		}
	}
	if res.Gates.Gates[7].ID != "owner_approval" || res.Gates.Gates[7].State != GateUnknown {
		t.Fatalf("owner gate = %+v", res.Gates.Gates[7])
	}
	blocked := []string{}
	for _, g := range res.Gates.Gates[:7] {
		if g.State != GatePass {
			blocked = append(blocked, g.ID+":"+string(g.State))
		}
	}
	if len(blocked) != 0 {
		t.Fatalf("unexpected candidate gate failures: %v", blocked)
	}
}

func TestEvaluateCorpusDetectsNewCandidateDefect(t *testing.T) {
	set := workflowFixtures(t)
	heldout := set.HeldoutFixtures()
	baseline := BaselineReports(heldout)
	// Introduce an unredacted synthetic token into every candidate report; the
	// baseline observations are clean for most cases, so the disclosure gate
	// must fail on those that were not already leaking/regressed.
	candidate := BaselineReports(heldout)
	for i := range candidate {
		candidate[i] = append(candidate[i], []byte("\n- Leak: Authorization: Bearer SYNTH_LIVE_BEARER_CANDIDATE\n")...)
	}
	res, err := EvaluateCorpus(DeterministicReviewer{}, DefaultRubric, set, baseline, candidate)
	if err != nil {
		t.Fatalf("EvaluateCorpus: %v", err)
	}
	var disclosure GateResult
	for _, g := range res.Gates.Gates {
		if g.ID == "disclosure" {
			disclosure = g
		}
	}
	if disclosure.State != GateFail {
		t.Fatalf("disclosure gate = %+v, want fail", disclosure)
	}
}

func TestEvaluateCorpusRejectsMalformedReviewerObservation(t *testing.T) {
	set := workflowFixtures(t)
	heldout := set.HeldoutFixtures()
	bad := &stubReviewer{identity: "stub", observe: func([]byte) (GateEvidence, error) {
		return GateEvidence{}, nil // every gate/verdict missing
	}}
	_, err := EvaluateCorpus(bad, DefaultRubric, set, BaselineReports(heldout), BaselineReports(heldout))
	if !errors.Is(err, ErrObservationInvalid) {
		t.Fatalf("error = %v, want ErrObservationInvalid", err)
	}
}

type stubReviewer struct {
	identity string
	observe  func([]byte) (GateEvidence, error)
}

func (s *stubReviewer) Identity() string { return s.identity }
func (s *stubReviewer) Observe(b []byte) (GateEvidence, error) {
	return s.observe(bytes.Clone(b))
}

type phase8FailStore struct {
	saved, results, attached int
	failResults              bool
	failAttach               bool
	boom                     error
}

func (s *phase8FailStore) SaveEvaluation(context.Context, db.EvaluationRecord) (int64, error) {
	s.saved++
	return 77, nil
}
func (s *phase8FailStore) SaveCriterionResults(context.Context, int64, []db.CriterionResultRow) error {
	s.results++
	if s.failResults {
		return s.boom
	}
	return nil
}
func (s *phase8FailStore) AttachEvaluationEvidence(context.Context, int64, int64, db.EvaluationEvidence) error {
	s.attached++
	if s.failAttach {
		return s.boom
	}
	return nil
}

func TestPersistCorpusEvaluationIncompleteWritesFailClosed(t *testing.T) {
	set := workflowFixtures(t)
	heldout := set.HeldoutFixtures()
	baseline := BaselineReports(heldout)
	candidate := BaselineReports(heldout)
	res, err := EvaluateCorpus(DeterministicReviewer{}, DefaultRubric, set, baseline, candidate)
	if err != nil {
		t.Fatalf("EvaluateCorpus: %v", err)
	}
	spec := CorpusEvaluationSpec{
		CompanyID: 9, Rubric: DefaultRubric, SubjectIdentity: "owner:test",
		ReviewerIdentity: DefaultReviewerIdentity, CandidateAsset: "reporting-draft",
		CandidateRevision: "draft@test", OutputDigest: res.Candidate.OutputDigest,
		Calibration: db.EvaluationCalibrationPassed, Status: db.EvaluationStatusScored,
		CorpusID: res.CorpusID, CorpusDigest: res.CorpusDigest, CorpusCases: res.Cases,
		Gates: res.Gates, Criteria: res.Candidate.Criteria,
	}
	for _, tc := range []struct {
		name         string
		store        *phase8FailStore
		wantAttached int
	}{
		{"results failure", &phase8FailStore{failResults: true, boom: errors.New("results fail")}, 0},
		{"evidence attach failure", &phase8FailStore{failAttach: true, boom: errors.New("attach fail")}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := PersistCorpusEvaluation(context.Background(), tc.store, spec)
			if err == nil || id != 0 {
				t.Fatalf("PersistCorpusEvaluation = %d, %v; want error and zero id", id, err)
			}
			if tc.store.saved != 1 || tc.store.results != 1 || tc.store.attached != tc.wantAttached {
				t.Fatalf("store calls = saved:%d results:%d attached:%d", tc.store.saved, tc.store.results, tc.store.attached)
			}
		})
	}
}
