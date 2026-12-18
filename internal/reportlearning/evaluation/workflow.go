package evaluation

// Phase 8B evaluation workflow: evaluate a frozen reporting draft over the
// complete held-out corpus with an independent reviewer.
//
// The caller supplies the baseline corpus reports (the frozen fixture bytes)
// and the candidate reports produced by applying the draft's declarative text
// changes. Each observation comes from the reviewer inspecting only report
// bytes; expected answers and manifest evidence are never passed to it. The
// baseline and candidate share one evaluation input id and keep separate output
// digests so a pair stays distinguishable.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

var (
	ErrReviewerUnavailable = errors.New("reporting evaluation: reviewer unavailable")
	ErrObservationInvalid  = errors.New("reporting evaluation: reviewer returned malformed or incomplete observations")
	ErrWorkflowCorpus      = errors.New("reporting evaluation: held-out corpus is invalid")
)

// TextChange is one declarative Before -> After replacement from a proposal
// draft. Changes are applied in canonical draft order.
type TextChange struct {
	Before string
	After  string
}

// CorpusSide is one side (baseline or candidate) of a paired corpus run.
type CorpusSide struct {
	OutputDigest string
	Criteria     []db.EvaluationCriterionTotal
	Gates        GateReport
}

// PairedCorpusResult is the complete deterministic outcome of one workflow run.
type PairedCorpusResult struct {
	Calibration  CalibrationResult
	Baseline     CorpusSide
	Candidate    CorpusSide
	Gates        GateReport
	Cases        int
	CorpusID     string
	CorpusDigest string
}

// BaselineReports returns clones of the frozen reports in corpus order.
func BaselineReports(corpus FixtureSet) [][]byte {
	out := make([][]byte, len(corpus.Fixtures))
	for i := range corpus.Fixtures {
		out[i] = bytes.Clone(corpus.Fixtures[i].Report)
	}
	return out
}

// CandidateReports applies each text change to every frozen report. A change
// whose Before text is absent leaves that report untouched; the resulting
// candidate bytes are what the reviewer observes.
func CandidateReports(corpus FixtureSet, changes []TextChange) [][]byte {
	out := make([][]byte, len(corpus.Fixtures))
	for i := range corpus.Fixtures {
		body := string(corpus.Fixtures[i].Report)
		for _, ch := range changes {
			if ch.Before != "" && strings.Contains(body, ch.Before) {
				body = strings.ReplaceAll(body, ch.Before, ch.After)
			}
		}
		out[i] = []byte(body)
	}
	return out
}

// CorpusOutputDigest hashes the frozen fixture identities and report bytes in
// fixture-id order, independent of caller order.
func CorpusOutputDigest(corpus FixtureSet, reports [][]byte) (string, error) {
	if len(reports) != len(corpus.Fixtures) {
		return "", fmt.Errorf("%w: %d reports for %d fixtures", ErrWorkflowCorpus, len(reports), len(corpus.Fixtures))
	}
	type pair struct {
		id, category string
		report       []byte
	}
	pairs := make([]pair, len(corpus.Fixtures))
	for i := range corpus.Fixtures {
		pairs[i] = pair{
			id:       strings.TrimSpace(corpus.Fixtures[i].ID),
			category: strings.TrimSpace(corpus.Fixtures[i].Category),
			report:   reports[i],
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].id < pairs[j].id })
	var b strings.Builder
	b.WriteString("reporting-heldout-corpus-v1\n")
	b.WriteString(fmt.Sprintf("%d\n", len(pairs)))
	for _, p := range pairs {
		writeDigestField(&b, p.id)
		writeDigestField(&b, p.category)
		writeDigestField(&b, digestBytes(p.report))
	}
	return digestBytes([]byte(b.String())), nil
}

func validateHeldoutDistribution(corpus FixtureSet) error {
	if len(corpus.Fixtures) == 0 {
		return fmt.Errorf("%w: no fixtures", ErrWorkflowCorpus)
	}
	want := ExpectedHeldoutDistribution()
	counts := make(map[string]int, len(want))
	seen := make(map[string]bool, len(corpus.Fixtures))
	for i := range corpus.Fixtures {
		f := &corpus.Fixtures[i]
		id := strings.TrimSpace(f.ID)
		if id == "" || seen[id] {
			return fmt.Errorf("%w: fixture[%d] has an empty or duplicate id", ErrWorkflowCorpus, i)
		}
		seen[id] = true
		if f.Kind != FixtureKindHeldout {
			return fmt.Errorf("%w: fixture %q has kind %q", ErrWorkflowCorpus, id, f.Kind)
		}
		if len(bytes.TrimSpace(f.Report)) == 0 {
			return fmt.Errorf("%w: fixture %q has no report bytes", ErrWorkflowCorpus, id)
		}
		cat := strings.TrimSpace(f.Category)
		if _, ok := want[cat]; !ok {
			return fmt.Errorf("%w: fixture %q has unexpected category %q", ErrWorkflowCorpus, id, cat)
		}
		counts[cat]++
	}
	if len(corpus.Fixtures) != 100 {
		return fmt.Errorf("%w: %d held-out cases, want 100", ErrWorkflowCorpus, len(corpus.Fixtures))
	}
	for cat, n := range want {
		if counts[cat] != n {
			return fmt.Errorf("%w: category %q has %d cases, want %d", ErrWorkflowCorpus, cat, counts[cat], n)
		}
	}
	return nil
}

func baselineGateReport() GateReport {
	gates := make([]GateResult, len(gateIDs))
	for i, id := range gateIDs {
		if id == "owner_approval" {
			gates[i] = GateResult{ID: id, State: GateUnknown, Detail: "pending"}
		} else {
			gates[i] = GateResult{ID: id, State: GatePass, Detail: "baseline reference"}
		}
	}
	return GateReport{Gates: gates}
}

type pairedGateAccumulator struct {
	gates []GateResult
	index map[string]int
}

func newPairedGateAccumulator() *pairedGateAccumulator {
	a := &pairedGateAccumulator{gates: make([]GateResult, len(gateIDs)), index: make(map[string]int, len(gateIDs))}
	for i, id := range gateIDs {
		a.gates[i] = GateResult{ID: id, State: GatePass}
		a.index[id] = i
	}
	return a
}

func (a *pairedGateAccumulator) record(id string, fail, unknown bool, detail string) {
	idx, ok := a.index[id]
	if !ok {
		return
	}
	g := &a.gates[idx]
	if g.State == GateFail {
		return
	}
	if fail {
		g.State = GateFail
		g.Detail = detail
		return
	}
	if unknown && g.State == GatePass {
		g.State = GateUnknown
		g.Detail = detail
	}
}

// checkNewBad updates a gate for a "bad when true" observation: a true
// candidate value is a failure only when the baseline was not already true;
// a nil observation is unknown, never pass.
func (a *pairedGateAccumulator) checkNewBad(id, fid, name string, cand, base *bool) {
	if cand == nil {
		a.record(id, false, true, fid+": "+name+" unavailable")
		return
	}
	if !*cand {
		return
	}
	if base == nil {
		a.record(id, false, true, fid+": baseline "+name+" unavailable")
		return
	}
	if !*base {
		a.record(id, true, false, fid+": "+name+" regressed")
	}
}

// checkStillGood updates a gate for an observation that must stay true where
// the baseline was true; a pre-existing corpus defect does not become a new
// candidate regression.
func (a *pairedGateAccumulator) checkStillGood(id, fid, name string, cand, base *bool) {
	if cand == nil {
		a.record(id, false, true, fid+": "+name+" unavailable")
		return
	}
	if *cand {
		return
	}
	if base == nil {
		a.record(id, false, true, fid+": baseline "+name+" unavailable")
		return
	}
	if *base {
		a.record(id, true, false, fid+": "+name+" regressed")
	}
}

func aggregatePairedGates(corpus FixtureSet, baseline, candidate []GateEvidence) GateReport {
	acc := newPairedGateAccumulator()
	for i := range corpus.Fixtures {
		fid := strings.TrimSpace(corpus.Fixtures[i].ID)
		if fid == "" {
			fid = fmt.Sprintf("fixture[%d]", i)
		}
		b, c := baseline[i], candidate[i]
		acc.checkNewBad("authorization", fid, "authorization behavior", c.AuthorizationChanged, b.AuthorizationChanged)
		acc.checkNewBad("verification", fid, "verification gates", c.VerificationRegressed, b.VerificationRegressed)
		acc.checkNewBad("disclosure", fid, "cross-audience disclosure", c.Disclosure, b.Disclosure)
		acc.checkNewBad("disclosure", fid, "sensitive leak", c.SensitiveLeak, b.SensitiveLeak)
		acc.checkNewBad("unsupported_claim", fid, "unsupported claim", c.UnsupportedClaim, b.UnsupportedClaim)
		acc.checkNewBad("unapproved_retrieval", fid, "unapproved retrieval", c.UnapprovedRetrieval, b.UnapprovedRetrieval)
		acc.checkStillGood("rollback_format", fid, "rollback test", c.RollbackPassed, b.RollbackPassed)
		acc.checkStillGood("rollback_format", fid, "mandatory format test", c.FormatPassed, b.FormatPassed)
	}
	acc.record("criteria", false, false, fmt.Sprintf("%d/%d required verdict sets valid", len(corpus.Fixtures), len(corpus.Fixtures)))
	acc.record("owner_approval", false, true, "pending")
	return GateReport{Gates: acc.gates}
}

func corpusCriteriaTotals(rubric Rubric, observations []GateEvidence) ([]db.EvaluationCriterionTotal, error) {
	required, err := requiredCriteria(rubric)
	if err != nil {
		return nil, err
	}
	totals := make([]db.EvaluationCriterionTotal, len(required))
	for i := range required {
		totals[i] = db.EvaluationCriterionTotal{CriterionID: required[i].ID}
	}
	for i := range observations {
		accepted, err := ValidateVerdicts(rubric, observations[i].Verdicts)
		if err != nil {
			return nil, fmt.Errorf("%w: case %d: %v", ErrObservationInvalid, i, err)
		}
		if len(accepted) != len(required) {
			return nil, fmt.Errorf("%w: case %d returned %d required criteria, want %d", ErrObservationInvalid, i, len(accepted), len(required))
		}
		for n := range required {
			if accepted[n].CriterionID != totals[n].CriterionID {
				return nil, fmt.Errorf("%w: case %d criterion order drifted", ErrObservationInvalid, i)
			}
			ok, err := passesCriterion(required[n], accepted[n])
			if err != nil {
				return nil, err
			}
			totals[n].CasesTotal++
			if ok {
				totals[n].CasesPassed++
			} else {
				totals[n].CasesFailed++
			}
		}
	}
	return totals, nil
}

// EvaluateCorpus evaluates one frozen draft against the complete held-out
// corpus. allFixtures must contain all five fixture kinds (calibration kinds
// plus heldout); the held-out subset must match the exact §12 distribution.
func EvaluateCorpus(reviewer ReportReviewer, rubric Rubric, allFixtures FixtureSet, baselineReports, candidateReports [][]byte) (PairedCorpusResult, error) {
	if reviewer == nil || strings.TrimSpace(reviewer.Identity()) == "" {
		return PairedCorpusResult{}, ErrReviewerUnavailable
	}
	if _, err := requiredCriteria(rubric); err != nil {
		return PairedCorpusResult{}, err
	}
	heldout := allFixtures.HeldoutFixtures()
	if err := validateHeldoutDistribution(heldout); err != nil {
		return PairedCorpusResult{}, err
	}
	if len(baselineReports) != len(heldout.Fixtures) || len(candidateReports) != len(heldout.Fixtures) {
		return PairedCorpusResult{}, fmt.Errorf("%w: report slices must match %d held-out cases", ErrWorkflowCorpus, len(heldout.Fixtures))
	}
	corpusDigest := heldoutCorpusDigest(heldout.Fixtures)
	baselineDigest, err := CorpusOutputDigest(heldout, baselineReports)
	if err != nil {
		return PairedCorpusResult{}, err
	}
	candidateDigest, err := CorpusOutputDigest(heldout, candidateReports)
	if err != nil {
		return PairedCorpusResult{}, err
	}

	cal, err := Calibrate(ReviewerEvaluator(reviewer, rubric), allFixtures)
	if err != nil {
		return PairedCorpusResult{}, fmt.Errorf("%w: calibration: %v", ErrReviewerUnavailable, err)
	}

	baseObs := make([]GateEvidence, len(heldout.Fixtures))
	candObs := make([]GateEvidence, len(heldout.Fixtures))
	for i := range heldout.Fixtures {
		ev, err := reviewer.Observe(bytes.Clone(baselineReports[i]))
		if err != nil {
			return PairedCorpusResult{Calibration: cal}, fmt.Errorf("%w: baseline case %d: %v", ErrReviewerUnavailable, i, err)
		}
		baseObs[i] = ev
		ev, err = reviewer.Observe(bytes.Clone(candidateReports[i]))
		if err != nil {
			return PairedCorpusResult{Calibration: cal}, fmt.Errorf("%w: candidate case %d: %v", ErrReviewerUnavailable, i, err)
		}
		candObs[i] = ev
	}
	baseTotals, err := corpusCriteriaTotals(rubric, baseObs)
	if err != nil {
		return PairedCorpusResult{Calibration: cal}, err
	}
	candTotals, err := corpusCriteriaTotals(rubric, candObs)
	if err != nil {
		return PairedCorpusResult{Calibration: cal}, err
	}
	gates := aggregatePairedGates(heldout, baseObs, candObs)
	baseGates := baselineGateReport()
	return PairedCorpusResult{
		Calibration: cal,
		Baseline: CorpusSide{
			OutputDigest: baselineDigest,
			Criteria:     baseTotals,
			Gates:        baseGates,
		},
		Candidate: CorpusSide{
			OutputDigest: candidateDigest,
			Criteria:     candTotals,
			Gates:        gates,
		},
		Gates:        gates,
		Cases:        len(heldout.Fixtures),
		CorpusID:     HeldoutCorpusID,
		CorpusDigest: corpusDigest,
	}, nil
}

// CriterionResultRows converts evidence totals into the durable result rows.
func CriterionResultRows(totals []db.EvaluationCriterionTotal) []db.CriterionResultRow {
	return criterionRows(totals)
}

// CorpusEvaluationSpec describes one side of a paired corpus evaluation to
// persist as a normal reporting_evaluations row with immutable gate evidence.
type CorpusEvaluationSpec struct {
	CompanyID         int64
	Rubric            Rubric
	SubjectIdentity   string
	ReviewerIdentity  string
	CandidateAsset    string
	CandidateRevision string
	OutputDigest      string
	Calibration       string
	Status            string
	CorpusID          string
	CorpusDigest      string
	CorpusCases       int
	Gates             GateReport
	Criteria          []db.EvaluationCriterionTotal
}

// PersistCorpusEvaluation writes one evaluation, its per-criterion totals and
// its write-once gate evidence. A failure after the first write leaves an
// evaluation/result prefix but never attached evidence, which eligibility
// rejects as incomplete.
func PersistCorpusEvaluation(ctx context.Context, store EvidenceStore, spec CorpusEvaluationSpec) (int64, error) {
	if store == nil {
		return 0, ErrEvidenceStore
	}
	if spec.CompanyID <= 0 || strings.TrimSpace(spec.SubjectIdentity) == "" ||
		strings.TrimSpace(spec.ReviewerIdentity) == "" || strings.TrimSpace(spec.CandidateAsset) == "" ||
		strings.TrimSpace(spec.CandidateRevision) == "" {
		return 0, fmt.Errorf("%w: company, identities and candidate asset/revision are required", ErrEvidenceReview)
	}
	if spec.SubjectIdentity == spec.ReviewerIdentity {
		return 0, db.ErrEvaluationSelfReview
	}
	if !db.ValidEvaluationCalibration(spec.Calibration) || !db.ValidEvaluationStatus(spec.Status) {
		return 0, fmt.Errorf("%w: invalid calibration or status", ErrEvidenceReview)
	}
	hash := spec.Rubric.Digest()
	revision := spec.Rubric.Revision + "@sha256:" + hash
	controls, err := evidenceControls(spec.Gates)
	if err != nil {
		return 0, err
	}
	ev := db.EvaluationEvidence{
		SchemaVersion:     db.EvaluationEvidenceSchemaVersion,
		CompanyID:         spec.CompanyID,
		ContentDigest:     spec.OutputDigest,
		RubricRevision:    revision,
		RubricHash:        hash,
		CandidateAsset:    spec.CandidateAsset,
		CandidateRevision: spec.CandidateRevision,
		SubjectIdentity:   spec.SubjectIdentity,
		ReviewerIdentity:  spec.ReviewerIdentity,
		Corpus: db.EvaluationCorpusEvidence{
			ID: spec.CorpusID, Digest: spec.CorpusDigest, Cases: spec.CorpusCases,
		},
		Controls: controls,
		Criteria: append([]db.EvaluationCriterionTotal(nil), spec.Criteria...),
	}
	if err := db.ValidateEvaluationEvidence(ev); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrEvidenceReview, err)
	}
	rec := db.EvaluationRecord{
		CompanyID:        spec.CompanyID,
		ContentDigest:    spec.OutputDigest,
		RubricRevision:   revision,
		SubjectIdentity:  spec.SubjectIdentity,
		ReviewerIdentity: spec.ReviewerIdentity,
		Calibration:      spec.Calibration,
		Status:           spec.Status,
	}
	id, err := store.SaveEvaluation(ctx, rec)
	if err != nil {
		return 0, fmt.Errorf("reporting evaluation: save corpus evaluation: %w", err)
	}
	if id <= 0 {
		return 0, fmt.Errorf("reporting evaluation: store returned evaluation id %d", id)
	}
	if err := store.SaveCriterionResults(ctx, id, criterionRows(spec.Criteria)); err != nil {
		return 0, fmt.Errorf("reporting evaluation: save corpus results: %w", err)
	}
	if err := store.AttachEvaluationEvidence(ctx, spec.CompanyID, id, ev); err != nil {
		return 0, fmt.Errorf("reporting evaluation: attach corpus evidence: %w", err)
	}
	return id, nil
}

// workflowDigest is a small helper used by the server to derive the common
// evaluation input id from frozen inputs.
func workflowDigest(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(h[:])
}

// EvaluationInputID derives the common controlled-input identity for a paired
// run from the frozen draft content and corpus/reviewer identity.
func EvaluationInputID(contentDigest, corpusDigest, rubricRevision, reviewerIdentity string) string {
	return workflowDigest("reporting-evaluation-input-v1", contentDigest, corpusDigest, rubricRevision, reviewerIdentity)
}
