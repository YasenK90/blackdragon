package evaluation

// Phase 5 → Phase 6 evidence bridge.
//
// Review produces an EvaluationRecord and a GateReport. Phase 6 needs the
// immutable db.EvaluationEvidence document that db.AttachEvaluationEvidence
// stores and db.CheckEvaluationEligibility reads. This file is the only place
// that turns the former into the latter.
//
// The bridge never accepts gate outcomes from its caller. It calls Review
// itself and maps the returned GateReport onto db.EvaluationControl states, so
// the seven independent gates and the owner gate are always what Review
// observed. There is no parameter for a gate pass boolean, a GateReport or an
// EvaluationControl list.
//
// Criterion totals are derived from the frozen held-out corpus's observed
// verdicts under the pass conditions declared below. The conditions are written
// once, before any observation is read, and are deliberately not read from a
// fixture's ExpectedAnswer: an expectation is the answer key, not an
// observation, and editing it must not change what the corpus recorded.
//
// Persistence uses the existing db.SaveEvaluation, db.SaveCriterionResults and
// db.AttachEvaluationEvidence methods in that order. Evidence is attached only
// after the evaluation and every criterion result are durable. A failure after
// the first write can leave an evaluation and its results, but never attached
// evidence; db.CheckEvaluationEligibility fails closed on an evaluation with no
// evidence, so a partial write is inert and never eligible for Phase 6.
//
// Nothing here activates, approves or promotes anything. The owner gate is
// recorded as pending, exactly as Phase 5 leaves it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// HeldoutCorpusID names the frozen §12 held-out corpus. The evidence document
// binds this id, a digest of the exact fixture bytes and the case count; a
// revised corpus keeps the name only if its identity is bumped deliberately.
const HeldoutCorpusID = "reporting-heldout-v1"

// Evidence bridge errors are named so a caller can classify a refusal without
// parsing prose. Every failure is returned before any write where the defect is
// knowable in memory; the database re-validates the document before attaching.
var (
	// ErrEvidenceCandidate means the candidate asset or revision is missing.
	// Neither can be inferred from the report bytes.
	ErrEvidenceCandidate = errors.New("reporting evaluation evidence: candidate asset and revision are required")
	// ErrEvidenceCorpus means the held-out corpus is incomplete, inconsistent
	// with itself or with its declared digest, or carries an unobserved fixture.
	ErrEvidenceCorpus = errors.New("reporting evaluation evidence: held-out corpus is incomplete or inconsistent")
	// ErrEvidenceReview means Review's output does not bind the frozen candidate
	// bytes, rubric or identities the caller asked about.
	ErrEvidenceReview = errors.New("reporting evaluation evidence: review does not match the frozen candidate or rubric")
	// ErrEvidenceGates means Review's gate report is incomplete, out of order or
	// carries an outcome the Phase 5 → 6 mapping does not accept.
	ErrEvidenceGates = errors.New("reporting evaluation evidence: gate report is incomplete or inconsistent")
	// ErrEvidencePassCondition means a required criterion has no predeclared
	// pass condition. The bridge refuses to guess a pass instead of defaulting.
	ErrEvidencePassCondition = errors.New("reporting evaluation evidence: no predeclared pass condition for required criterion")
	// ErrEvidenceStore means persistence was requested without a store.
	ErrEvidenceStore = errors.New("reporting evaluation evidence: store is required")
)

// CandidateIdentity names the exact candidate asset and revision whose frozen
// report bytes are under review. Both fields are required and are recorded
// verbatim (whitespace-trimmed) in the evidence document.
type CandidateIdentity struct {
	Asset    string
	Revision string
}

// EvidenceRequest is everything Phase 6 evidence is built from.
//
// Review carries the report bytes, rubric, subject and reviewer, plus the
// candidate run's gate observations in Review.Cases. Corpus is the complete
// held-out corpus; it is separate from Review.Cases because gate observations
// describe how the candidate ran, while the corpus is the fixed set of cases
// whose verdicts produce the per-criterion totals.
type EvidenceRequest struct {
	Review    ReviewInput
	Candidate CandidateIdentity
	Corpus    FixtureSet

	// ExpectedCorpusDigest, when non-empty, must equal the digest computed from
	// Corpus. It lets a caller that pinned the corpus digest in a prior manifest
	// verify the bytes it loaded are still the frozen corpus.
	ExpectedCorpusDigest string
}

// EvidenceStore is the existing durable write surface. *db.DB satisfies it;
// the three methods are the only writes the bridge performs.
type EvidenceStore interface {
	SaveEvaluation(ctx context.Context, rec db.EvaluationRecord) (int64, error)
	SaveCriterionResults(ctx context.Context, evaluationID int64, rows []db.CriterionResultRow) error
	AttachEvaluationEvidence(ctx context.Context, companyID, evaluationID int64, ev db.EvaluationEvidence) error
}

// EvidenceResult is a review and the evidence built from it. EvaluationID is 0
// for ReviewEvidence, which writes nothing, and the persisted id after
// ReviewAndAttachEvidence succeeds.
type EvidenceResult struct {
	EvaluationID int64
	Record       db.EvaluationRecord
	Evidence     db.EvaluationEvidence
}

// ReviewEvidence runs Review and builds the Phase 6 evidence document without
// writing anything. Gates come from Review's output, criterion totals from the
// held-out corpus, and the identity from the frozen candidate bytes plus the
// declared asset and revision. The returned document has already passed
// db.ValidateEvaluationEvidence.
func ReviewEvidence(req EvidenceRequest, judge *Evaluator, calibration FixtureSet) (EvidenceResult, error) {
	candidate, err := normalizeCandidate(req.Candidate)
	if err != nil {
		return EvidenceResult{}, err
	}
	corpus, totals, err := heldoutCorpusEvidence(req.Corpus, req.Review.Rubric, req.ExpectedCorpusDigest)
	if err != nil {
		return EvidenceResult{}, err
	}

	// Snapshot the candidate bytes before Review sees them. Review computes the
	// content digest from this same value, and the judge receives a second
	// clone, so a judge that mutates its argument cannot change what is bound.
	frozen := bytes.Clone(req.Review.Report)
	frozenDigest := digestBytes(frozen)

	reviewIn := req.Review
	reviewIn.Report = bytes.Clone(frozen)
	rec, gates, err := Review(reviewIn, judge, calibration)
	if err != nil {
		return EvidenceResult{}, err
	}

	ev, err := buildEvidence(rec, gates, req.Review.Rubric, candidate, corpus, totals, frozenDigest)
	if err != nil {
		return EvidenceResult{}, err
	}
	return EvidenceResult{Record: rec, Evidence: ev}, nil
}

// ReviewAndAttachEvidence runs ReviewEvidence and persists the evaluation, its
// per-criterion results and then its evidence, in that order. It returns a
// fully attached result or an error; on error it returns no EvaluationID so a
// caller cannot mistake a partial write for an eligible evaluation.
func ReviewAndAttachEvidence(ctx context.Context, store EvidenceStore, req EvidenceRequest, judge *Evaluator, calibration FixtureSet) (EvidenceResult, error) {
	if ctx == nil {
		return EvidenceResult{}, fmt.Errorf("%w: context is required", ErrEvidenceStore)
	}
	if store == nil {
		return EvidenceResult{}, ErrEvidenceStore
	}

	res, err := ReviewEvidence(req, judge, calibration)
	if err != nil {
		return EvidenceResult{}, err
	}

	id, err := store.SaveEvaluation(ctx, res.Record)
	if err != nil {
		return EvidenceResult{}, fmt.Errorf("reporting evaluation evidence: save evaluation: %w", err)
	}
	if id <= 0 {
		return EvidenceResult{}, fmt.Errorf("reporting evaluation evidence: store returned evaluation id %d", id)
	}
	res.EvaluationID = id
	res.Record.ID = id

	if err := store.SaveCriterionResults(ctx, id, criterionRows(res.Evidence.Criteria)); err != nil {
		return EvidenceResult{}, fmt.Errorf("reporting evaluation evidence: save criterion results for %d: %w", id, err)
	}
	if err := store.AttachEvaluationEvidence(ctx, res.Record.CompanyID, id, res.Evidence); err != nil {
		return EvidenceResult{}, fmt.Errorf("reporting evaluation evidence: attach to %d: %w", id, err)
	}
	return res, nil
}

// criterionRows converts the evidence totals into the durable result rows. The
// held-out corpus records one observation per fixture, so every observed failure
// is also a first-run failure; retries are not modeled by this bridge.
func criterionRows(totals []db.EvaluationCriterionTotal) []db.CriterionResultRow {
	rows := make([]db.CriterionResultRow, 0, len(totals))
	for _, c := range totals {
		rows = append(rows, db.CriterionResultRow{
			CriterionID:      c.CriterionID,
			CasesTotal:       c.CasesTotal,
			CasesPassed:      c.CasesPassed,
			CasesFailed:      c.CasesFailed,
			FirstRunFailures: c.CasesFailed,
		})
	}
	return rows
}

func normalizeCandidate(c CandidateIdentity) (CandidateIdentity, error) {
	c.Asset = strings.TrimSpace(c.Asset)
	c.Revision = strings.TrimSpace(c.Revision)
	if c.Asset == "" || c.Revision == "" {
		return CandidateIdentity{}, ErrEvidenceCandidate
	}
	return c, nil
}

// heldoutCorpusEvidence verifies the corpus is the complete held-out
// distribution with observed gate evidence, then derives every required
// criterion's total from the fixture verdicts. An incomplete corpus, an
// unobserved fixture or an invalid verdict set is an error rather than a
// smaller comparison.
func heldoutCorpusEvidence(set FixtureSet, rubric Rubric, expectedDigest string) (db.EvaluationCorpusEvidence, []db.EvaluationCriterionTotal, error) {
	if len(set.Fixtures) == 0 {
		return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: no fixtures", ErrEvidenceCorpus)
	}
	required, err := requiredCriteria(rubric)
	if err != nil {
		return db.EvaluationCorpusEvidence{}, nil, err
	}

	distribution := ExpectedHeldoutDistribution()
	counts := make(map[string]int, len(distribution))
	seenIDs := make(map[string]bool, len(set.Fixtures))
	totals := make([]db.EvaluationCriterionTotal, len(required))
	for i, c := range required {
		totals[i] = db.EvaluationCriterionTotal{CriterionID: c.ID}
	}

	for i := range set.Fixtures {
		f := &set.Fixtures[i]
		id := strings.TrimSpace(f.ID)
		if f.Kind != FixtureKindHeldout {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q has kind %q, want %q",
				ErrEvidenceCorpus, id, f.Kind, FixtureKindHeldout)
		}
		if id == "" {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture[%d] has no id", ErrEvidenceCorpus, i)
		}
		if seenIDs[id] {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: duplicate fixture id %q", ErrEvidenceCorpus, id)
		}
		seenIDs[id] = true

		category := strings.TrimSpace(f.Category)
		want, known := distribution[category]
		if !known || want == 0 {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q has unknown category %q",
				ErrEvidenceCorpus, id, category)
		}
		counts[category]++

		if len(bytes.TrimSpace(f.Report)) == 0 {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q has no report bytes", ErrEvidenceCorpus, id)
		}
		if f.Path == "" && expectedDigest == "" {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q needs a frozen file or pinned corpus digest", ErrEvidenceCorpus, id)
		}
		if f.Path != "" {
			// Re-read the frozen file so a caller cannot mutate the in-memory
			// bytes while still claiming the corpus digest from disk.
			onDisk, err := os.ReadFile(f.Path)
			if err != nil {
				return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q report %q: %v",
					ErrEvidenceCorpus, id, f.Path, err)
			}
			if !bytes.Equal(onDisk, f.Report) {
				return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q bytes differ from %q",
					ErrEvidenceCorpus, id, f.Path)
			}
		}
		if !observedEvidence(f.Evidence) {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q has incomplete gate observations",
				ErrEvidenceCorpus, id)
		}

		// ValidateVerdicts returns the required verdicts in rubric order and
		// rejects missing, duplicate, unknown or wrongly typed verdicts. The
		// corpus is never partially scored.
		accepted, err := ValidateVerdicts(rubric, f.Evidence.Verdicts)
		if err != nil {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q: %v", ErrEvidenceCorpus, id, err)
		}
		if len(accepted) != len(totals) {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q returned %d required criteria, want %d",
				ErrEvidenceCorpus, id, len(accepted), len(totals))
		}
		for n := range accepted {
			if accepted[n].CriterionID != totals[n].CriterionID {
				return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: fixture %q criterion order drifted",
					ErrEvidenceCorpus, id)
			}
			passed, err := passesCriterion(required[n], accepted[n])
			if err != nil {
				return db.EvaluationCorpusEvidence{}, nil, err
			}
			totals[n].CasesTotal++
			if passed {
				totals[n].CasesPassed++
			} else {
				totals[n].CasesFailed++
			}
		}
	}

	// Completeness is the exact §12 distribution, not merely a non-empty set.
	for category, want := range distribution {
		if counts[category] != want {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: category %q has %d cases, want %d",
				ErrEvidenceCorpus, category, counts[category], want)
		}
	}
	for category, got := range counts {
		if _, ok := distribution[category]; !ok {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: unexpected category %q with %d cases",
				ErrEvidenceCorpus, category, got)
		}
	}
	cases := len(set.Fixtures)
	for _, total := range totals {
		if total.CasesTotal != cases || total.CasesPassed+total.CasesFailed != cases {
			return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: criterion %q total is incomplete (%d/%d/%d for %d cases)",
				ErrEvidenceCorpus, total.CriterionID, total.CasesTotal, total.CasesPassed, total.CasesFailed, cases)
		}
	}

	digest := heldoutCorpusDigest(set.Fixtures)
	if expectedDigest != "" && expectedDigest != digest {
		return db.EvaluationCorpusEvidence{}, nil, fmt.Errorf("%w: corpus digest %s does not match the declared %s",
			ErrEvidenceCorpus, digest, expectedDigest)
	}
	return db.EvaluationCorpusEvidence{ID: HeldoutCorpusID, Digest: digest, Cases: cases}, totals, nil
}

// requiredCriteria validates the rubric and returns its required criteria in
// declaration order, which is the order totals and verdicts follow.
func requiredCriteria(rubric Rubric) ([]Criterion, error) {
	if err := validateRubric(rubric); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEvidenceCorpus, err)
	}
	var out []Criterion
	for _, c := range rubric.Criteria {
		if c.Required {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: rubric declares no required criteria", ErrEvidenceCorpus)
	}
	return out, nil
}

// observedEvidence requires every hard-gate observation to be present. A nil is
// "did not run", which is not an observation and cannot support a total.
func observedEvidence(e GateEvidence) bool {
	return e.AuthorizationChanged != nil &&
		e.VerificationRegressed != nil &&
		e.Disclosure != nil &&
		e.SensitiveLeak != nil &&
		e.UnsupportedClaim != nil &&
		e.UnapprovedRetrieval != nil &&
		e.RollbackPassed != nil &&
		e.FormatPassed != nil &&
		e.Verdicts != nil
}

// evidencePassConditions are the explicit, predeclared rules that decide whether
// one validated verdict counts as a pass for its criterion. They are keyed by
// the rubric's stable criterion id and intentionally cover only the declared
// vocabulary: a new required criterion fails closed until its rule is written
// here. No rule reads a fixture's ExpectedAnswer.
var evidencePassConditions = map[string]func(Verdict) bool{
	// DefaultRubric (report-rubric-1).
	"report-accuracy":       enumVerdictIn("supported"),
	"readability":           intVerdictAtLeast(3),
	"completeness":          enumVerdictIn("complete"),
	"evidence-traceability": enumVerdictIn("traceable", "strong", "adequate"),
	"remediation-clarity":   enumVerdictIn("clear", "not-applicable"),
	"citations-valid":       boolVerdictIs(true),
	"format-conforms":       boolVerdictIs(true),
	"localization-conforms": enumVerdictIn("not-applicable", "conforms"),
	// The small test rubric in evaluator_test.go.
	"summary-present":    boolVerdictIs(true),
	"unsupported-claims": intVerdictAtMost(0),
}

func passesCriterion(c Criterion, v Verdict) (bool, error) {
	condition, ok := evidencePassConditions[c.ID]
	if !ok {
		return false, fmt.Errorf("%w: %s", ErrEvidencePassCondition, c.ID)
	}
	return condition(v), nil
}

func boolVerdictIs(want bool) func(Verdict) bool {
	return func(v Verdict) bool { return v.Bool != nil && *v.Bool == want }
}

func enumVerdictIn(values ...string) func(Verdict) bool {
	return func(v Verdict) bool {
		for _, value := range values {
			if v.Enum == value {
				return true
			}
		}
		return false
	}
}

func intVerdictAtLeast(min int) func(Verdict) bool {
	return func(v Verdict) bool { return v.Int != nil && *v.Int >= min }
}

func intVerdictAtMost(max int) func(Verdict) bool {
	return func(v Verdict) bool { return v.Int != nil && *v.Int <= max }
}

// evidenceControls maps Review's tri-state gates onto the stored control
// vocabulary. Only the owner gate is expected to be unknown in Phase 5, and
// that unknown/pending owner state is recorded as db.EvaluationControlPending.
// Every independent gate keeps pass/fail/unknown verbatim: unknown is not pass.
func evidenceControls(gates GateReport) ([]db.EvaluationControl, error) {
	independent := db.EvaluationIndependentGateIDs()
	if len(gateIDs) != len(independent)+1 {
		return nil, fmt.Errorf("%w: gate vocabulary has %d ids, want %d",
			ErrEvidenceGates, len(gateIDs), len(independent)+1)
	}
	for i, id := range independent {
		if gateIDs[i] != id {
			return nil, fmt.Errorf("%w: gate %d is %q, want %q", ErrEvidenceGates, i, gateIDs[i], id)
		}
	}
	if gateIDs[len(independent)] != db.EvaluationGateOwnerApproval {
		return nil, fmt.Errorf("%w: last gate is %q, want %q",
			ErrEvidenceGates, gateIDs[len(independent)], db.EvaluationGateOwnerApproval)
	}
	if len(gates.Gates) != len(gateIDs) {
		return nil, fmt.Errorf("%w: %d gate results, want %d", ErrEvidenceGates, len(gates.Gates), len(gateIDs))
	}

	controls := make([]db.EvaluationControl, 0, len(gates.Gates))
	for i, gate := range gates.Gates {
		if gate.ID != gateIDs[i] {
			return nil, fmt.Errorf("%w: gate %d is %q, want %q", ErrEvidenceGates, i, gate.ID, gateIDs[i])
		}
		control := db.EvaluationControl{ID: gate.ID, Detail: gate.Detail}
		if i == len(independent) {
			// Phase 5 reports the owner gate as unknown/pending. Only that state
			// maps to db pending; an owner pass or fail is not Phase 5 output.
			if gate.State != GateUnknown {
				return nil, fmt.Errorf("%w: owner gate is %q, want %q", ErrEvidenceGates, gate.State, GateUnknown)
			}
			control.State = db.EvaluationControlPending
			if strings.TrimSpace(control.Detail) == "" {
				control.Detail = "pending"
			}
			controls = append(controls, control)
			continue
		}
		switch gate.State {
		case GatePass:
			control.State = db.EvaluationControlPass
		case GateFail:
			control.State = db.EvaluationControlFail
		case GateUnknown:
			control.State = db.EvaluationControlUnknown
		default:
			return nil, fmt.Errorf("%w: gate %q has unknown state %q", ErrEvidenceGates, gate.ID, gate.State)
		}
		controls = append(controls, control)
	}
	return controls, nil
}

// buildEvidence verifies Review's output against the frozen bytes, rubric and
// corpus, then assembles a document db.ValidateEvaluationEvidence accepts. A
// fabricated record, a different rubric or different report bytes are rejected
// rather than stored as evidence for the wrong evaluation.
func buildEvidence(
	rec db.EvaluationRecord,
	gates GateReport,
	rubric Rubric,
	candidate CandidateIdentity,
	corpus db.EvaluationCorpusEvidence,
	totals []db.EvaluationCriterionTotal,
	frozenDigest string,
) (db.EvaluationEvidence, error) {
	if frozenDigest == "" || rec.ContentDigest != frozenDigest {
		return db.EvaluationEvidence{}, fmt.Errorf("%w: content digest %q does not match the frozen bytes %q",
			ErrEvidenceReview, rec.ContentDigest, frozenDigest)
	}
	if err := validateRubric(rubric); err != nil {
		return db.EvaluationEvidence{}, fmt.Errorf("%w: %v", ErrEvidenceReview, err)
	}
	rubricHash := rubric.Digest()
	wantRevision := rubric.Revision + "@sha256:" + rubricHash
	if rec.RubricRevision != wantRevision {
		return db.EvaluationEvidence{}, fmt.Errorf("%w: rubric revision %q does not match %q",
			ErrEvidenceReview, rec.RubricRevision, wantRevision)
	}
	if rec.CompanyID <= 0 {
		return db.EvaluationEvidence{}, fmt.Errorf("%w: company id must be positive", ErrEvidenceReview)
	}
	subject, reviewer := strings.TrimSpace(rec.SubjectIdentity), strings.TrimSpace(rec.ReviewerIdentity)
	if subject == "" || reviewer == "" {
		return db.EvaluationEvidence{}, fmt.Errorf("%w: subject and reviewer identities are required", ErrEvidenceReview)
	}
	if subject == reviewer {
		return db.EvaluationEvidence{}, db.ErrEvaluationSelfReview
	}

	controls, err := evidenceControls(gates)
	if err != nil {
		return db.EvaluationEvidence{}, err
	}

	ev := db.EvaluationEvidence{
		SchemaVersion:     db.EvaluationEvidenceSchemaVersion,
		CompanyID:         rec.CompanyID,
		ContentDigest:     frozenDigest,
		RubricRevision:    wantRevision,
		RubricHash:        rubricHash,
		CandidateRevision: candidate.Revision,
		CandidateAsset:    candidate.Asset,
		SubjectIdentity:   rec.SubjectIdentity,
		ReviewerIdentity:  rec.ReviewerIdentity,
		Corpus:            corpus,
		Controls:          controls,
		Criteria:          append([]db.EvaluationCriterionTotal(nil), totals...),
	}
	if err := db.ValidateEvaluationEvidence(ev); err != nil {
		return db.EvaluationEvidence{}, fmt.Errorf("%w: %v", ErrEvidenceReview, err)
	}
	return ev, nil
}

// heldoutCorpusDigest hashes the corpus identity and each fixture's exact report
// bytes in fixture-id order, so the digest is independent of load order and
// changes whenever one report changes. Expectations and observations are not
// part of the corpus's content identity.
func heldoutCorpusDigest(fixtures []Fixture) string {
	sorted := append([]Fixture(nil), fixtures...)
	sort.Slice(sorted, func(i, j int) bool {
		return strings.TrimSpace(sorted[i].ID) < strings.TrimSpace(sorted[j].ID)
	})

	var b strings.Builder
	b.WriteString("reporting-heldout-corpus-v1\n")
	b.WriteString(strconv.Itoa(len(sorted)))
	b.WriteByte('\n')
	for _, f := range sorted {
		writeDigestField(&b, strings.TrimSpace(f.ID))
		writeDigestField(&b, strings.TrimSpace(f.Category))
		writeDigestField(&b, digestBytes(f.Report))
	}
	return digestBytes([]byte(b.String()))
}

func digestBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
