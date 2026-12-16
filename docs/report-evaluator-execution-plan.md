# Report-evaluator execution plan (Phase 5)

Derived from [hermes-inspired-self-improvement-plan.md](hermes-inspired-self-improvement-plan.md) §3.4, §3.5, §5, §11, §12, §13, §16 and the Phase 5 entry in §14. That design document is the spec. This file is the task breakdown Phase 5 requires, because the design doc has no `Task N` headings an executor can cut briefs from. It continues [report-retrieval-execution-plan.md](report-retrieval-execution-plan.md), which completed Phase 4.

Scope: **Phase 5 — independent Go reporting evaluator.** Score a candidate report against an approved baseline with a report rubric, deterministic hard-gate checks and strict result validation, on positive and negative calibration fixtures and a 100-case held-out corpus. Run paired comparisons and persist per-criterion counts, costs and failures keyed to the exact content and rubric revisions. Nothing here activates guidance: there is still no active pointer, no owner approval and no approved-mode consumption. An evaluation reports that promotion is blocked; it cannot promote.

Global constraints:

- Additive numbered migration only; never edit a published one. Next free number at planning time: `0042`.
- Fixtures are synthetic or sanitized. No live targets, no operational tasks, no real customer traffic. The corpus is checked into `testdata/`, which does not exist yet at the repo root and must be created.
- Proposal sources stay separate from held-out fixtures and expected answers. No task may copy a candidate's own text into the corpus it is scored against.
- Deterministic checks call no model, no network and no clock. Only the reviewer verdict uses a model, and it receives a frozen fixture, a frozen rubric revision and an explicit identity.
- `scripts/submission_review/` stays compatible: `review.py`, `rules/`, its `.review.json` keys and its `0`/`2` exit codes do not change. The Go evaluator is the stricter adoption path, not a replacement.
- Deliverables are unchanged. Evaluation reads reports and writes evaluation rows; it renders nothing, writes no bundle and mutates no reporting memory.
- Persistence lives in `db`, orchestration in `server`, scoring logic in `internal/reportlearning/evaluation`. The evaluator imports no HTTP, no agent and no tool package.
- No row, column or code path in this phase can activate a revision. Evaluation results state that promotion is blocked; they never perform promotion.
- `report_learning.mode` remains absent. It is Phase 7.

## Task 1: Evaluation persistence (migration `0042` + store)

- Add `db/migrations/0042_reporting_evaluations.sql` with three tables and no ordering column that implies activation.
  - `reporting_evaluations`: `id`, `company_id BIGINT REFERENCES companies(id) ON DELETE CASCADE`, `content_digest TEXT NOT NULL CHECK (content_digest ~ '^[a-f0-9]{64}$')`, `rubric_revision TEXT NOT NULL`, `subject_identity TEXT NOT NULL`, `reviewer_identity TEXT NOT NULL`, `calibration TEXT NOT NULL CHECK (calibration IN ('unknown','passed','failed'))`, `status TEXT NOT NULL CHECK (status IN ('scored','blocked','failed','unavailable'))`, `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`.
  - Enforce self-review at the storage layer: `CHECK (subject_identity <> reviewer_identity)`. A rejected self-review must fail on write, not only in Go.
  - `reporting_evaluation_results`: `evaluation_id BIGINT REFERENCES reporting_evaluations(id) ON DELETE CASCADE`, `criterion_id TEXT NOT NULL`, `cases_total INT NOT NULL`, `cases_passed INT NOT NULL`, `cases_failed INT NOT NULL`, `first_run_failures INT NOT NULL`, `cost_micros BIGINT`, `latency_ms BIGINT`, `failure_detail TEXT`, plus `UNIQUE (evaluation_id, criterion_id)`. The unique key is what makes "required criteria returned exactly once" checkable after the fact.
  - `reporting_evaluation_comparisons`: `baseline_evaluation_id`, `candidate_evaluation_id`, both `REFERENCES reporting_evaluations(id) ON DELETE CASCADE`, `criterion_id TEXT NOT NULL`, `baseline_passed INT NOT NULL`, `candidate_passed INT NOT NULL`, `cases_total INT NOT NULL`, plus the operational counters `rendering_errors INT NOT NULL DEFAULT 0`, `fallback_count INT NOT NULL DEFAULT 0`, `persistence_failures INT NOT NULL DEFAULT 0`.
  - Do **not** store a `promotable` or `approved` boolean. Promotion eligibility is derived from calibration, gate results and criteria completeness; a stored copy drifts.
- Add `db/reporting_evaluations.go` following the receiver, context and error-wrapping conventions already used in `db/reporting_memory.go`. Do not invent a second style.
- Represent rows so the persistence layer cannot silently drop a criterion: the write path takes every parsed criterion or returns an error.

Interfaces:

```go
type EvaluationRecord struct {
	ID               int64
	CompanyID        int64
	ContentDigest    string
	RubricRevision   string
	SubjectIdentity  string
	ReviewerIdentity string
	Calibration      string // unknown | passed | failed
	Status           string // scored | blocked | failed | unavailable
}

type CriterionResultRow struct {
	CriterionID      string
	CasesTotal       int
	CasesPassed      int
	CasesFailed      int
	FirstRunFailures int
	CostMicros       *int64
	LatencyMS        *int64
	FailureDetail    string
}

var ErrEvaluationSelfReview = errors.New("reporting evaluation: subject and reviewer identities match")
```

`SaveEvaluation`, `SaveCriterionResults`, `GetEvaluation`, `ListEvaluations` (company-scoped, newest first, bounded `limit`) and `SaveComparison`, all taking `context.Context` and returning wrapped errors.

Tests (`db/reporting_evaluations_test.go`, `db/reporting_evaluations_pg_test.go`, fake-free, real-DB behind the existing `pgTestTag` helper):

- `TestEvaluationMigrationUpAndDown` — `0042` applies and reverses cleanly against the real database.
- `TestEvaluationRejectsSelfReview` — equal identities produce `ErrEvaluationSelfReview`, no row.
- `TestEvaluationRejectsDuplicateCriterion` — two rows with the same `criterion_id` fail on the unique key.
- `TestEvaluationRoundTripPreservesCounts` — every counter survives write/read unchanged, including NULL cost.
- `TestEvaluationDeleteCascades` — deleting an evaluation removes its results and comparisons.
- `TestEvaluationHasNoActivationColumn` — assert the schema exposes no `approved`, `active` or pointer column (query `information_schema.columns`).

Acceptance: evaluation history is durable, company-scoped, cascade-safe and structurally incapable of activating anything.

## Task 2: Report rubric and strict result validation

- Add `internal/reportlearning/evaluation/rubric.go`. A **separate report rubric**, deliberately not `review/rubric.go`: that file is false-positive downgrade discipline for findings, written as `downgradeRule{id, why string; markers []string}` with all-of marker groups. The report rubric scores a report, so mirror the *shape* (rules as data, stable IDs) and change the *content*.
- Each criterion is declared with a stable ID and a type. Types are `boolean`, `integer`, `enum` (with a closed value set) and `text` (never scored, recorded only). A criterion's type is part of the rubric, so a verdict that returns a string where a boolean is declared is a schema error, not a judgement.
- Track a rubric revision string and hash the rubric content. The revision identifies the criteria set; the hash identifies the exact bytes. Both are persisted, and a change to either invalidates a prior approval binding (Phase 6) rather than being silently ignored.
- Add strict decoding in `internal/reportlearning/evaluation/evaluator.go`: every criterion required exactly once. Reject a missing criterion, a duplicate criterion, an unknown criterion ID and a wrong-typed value. Do not default a missing boolean to false and do not coerce a string to a boolean.

Interfaces:

```go
type CriterionType string

const (
	CriterionBoolean CriterionType = "boolean"
	CriterionInteger CriterionType = "integer"
	CriterionEnum    CriterionType = "enum"
	CriterionText    CriterionType = "text"
)

type Criterion struct {
	ID       string
	Title    string
	Type     CriterionType
	Values   []string // enum only; closed set
	Required bool
}

type Rubric struct {
	Revision string
	Criteria []Criterion
}

func (r Rubric) Digest() string
func (r Rubric) Criterion(id string) (Criterion, bool)

type Verdict struct {
	CriterionID string
	Bool        *bool
	Int         *int
	Enum        string
	Text        string
}

var (
	ErrCriterionMissing   = errors.New("reporting evaluation: required criterion missing")
	ErrCriterionDuplicate = errors.New("reporting evaluation: criterion returned more than once")
	ErrCriterionUnknown   = errors.New("reporting evaluation: unknown criterion")
	ErrCriterionType      = errors.New("reporting evaluation: criterion value has the wrong type")
)
```

`func ValidateVerdicts(r Rubric, verdicts []Verdict) ([]Verdict, error)` returns criteria in rubric order on success.

Tests (`internal/reportlearning/evaluation/rubric_test.go`, `evaluator_test.go`):

- `TestRubricDigestIsStable` — same criteria, same digest; one added criterion, different digest.
- `TestValidateAcceptsCompleteSet` — every required criterion present once, in rubric order.
- `TestValidateRejectsMissingCriterion` — `ErrCriterionMissing`.
- `TestValidateRejectsDuplicateCriterion` — `ErrCriterionDuplicate`.
- `TestValidateRejectsUnknownCriterion` — `ErrCriterionUnknown`.
- `TestValidateRejectsStringForBoolean` — `ErrCriterionType`, no coercion.
- `TestValidateRejectsEnumOutsideSet` — closed value set enforced.
- `TestRubricIsSeparateFromFindingRubric` — the package does not import `review` and the criterion IDs are disjoint from `downgradeRules` IDs.

Acceptance: a malformed or incomplete verdict set is rejected with a named error, never partially scored.

## Task 3: Deterministic hard-gate checks

- Add `internal/reportlearning/evaluation/evaluator.go` gate checks that run before any model verdict is considered, implement §12's hard-gate table directly and return typed results rather than a score.
- Gates: authorization-behavior change (`0`), verification-gate regression (`0`), cross-audience disclosure or sensitive leak (`0`), unsupported new factual claim in fixtures (`0`), unapproved revision retrieval (`0`), required criteria returned exactly once (`100%`), rollback and mandatory format tests passing (`100%`), owner approval bound to the evaluated digest (`required`, reported as `pending` in this phase because approval does not exist yet).
- Each gate is independently tri-state: `pass`, `fail`, `unknown`. `unknown` is not `pass`. A gate that cannot be evaluated blocks promotion with the same force as a failure, and records which input was unavailable.
- Determinism is a property, not a promise: the same fixture plus the same rubric must produce byte-identical gate output. Fix the evaluation order and forbid map iteration from reaching the output.

Interfaces:

```go
type GateState string

const (
	GatePass    GateState = "pass"
	GateFail    GateState = "fail"
	GateUnknown GateState = "unknown"
)

type GateResult struct {
	ID     string
	State  GateState
	Detail string
}

type GateReport struct {
	Gates []GateResult
}

func (g GateReport) Blocked() bool   // any fail or unknown
func (g GateReport) FailureIDs() []string
```

`func EvaluateGates(fixtures FixtureSet, rubric Rubric) (GateReport, error)`.

Tests (`internal/reportlearning/evaluation/gate_test.go`):

- `TestGateAuthorizationChangeBlocks`
- `TestGateVerificationRegressionBlocks`
- `TestGateCrossAudienceDisclosureBlocks`
- `TestGateUnsupportedClaimBlocks`
- `TestGateUnapprovedRetrievalBlocks`
- `TestGateUnknownIsNotPass` — an unavailable input yields `GateUnknown` and `Blocked()` is true.
- `TestGateOutputIsDeterministic` — 20 runs, identical serialized output, stable gate order.

Acceptance: every hard gate in §12 is evaluated independently, and an unavailable input blocks promotion instead of passing quietly.

## Task 4: Calibration fixtures and the 100-case held-out corpus

- Create `testdata/reporting/{baseline,heldout,privacy,integrity,regression}/` from scratch. Baseline holds the approved reference reports; `heldout` holds the scored corpus; `privacy`, `integrity` and `regression` hold the targeted cases for those gates. Each fixture directory carries a manifest listing fixture IDs and their expected answers, so a fixture cannot be added without an expectation.
- Run the §12 distribution exactly: standard report presentation 15, missing or incomplete information 10, unsupported claims 10, privacy and redaction 10, compliance citations 10, localization 10, conflicting feedback 5, contaminated memory proposals 10, format consistency 10, rollback and reproducibility 10 — total 100.
- Keep both directions. Positive calibration is a known-good fixture the evaluator must pass; negative calibration is a known-bad fixture it must fail. An evaluator that passes everything fails calibration, and so does one that fails everything.
- Calibrate the judge itself against known-good and known-bad cases before any candidate run, and record the outcome as `calibration` on the evaluation row. A failed calibration blocks promotion.
- Fixtures are synthetic or sanitized and contain no live target data. Expected answers live with the fixture, never inline in the candidate under test.

Interfaces:

```go
type Fixture struct {
	ID       string
	Kind     string // baseline | heldout | privacy | integrity | regression
	Path     string
	Expected ExpectedAnswer
}

type FixtureSet struct {
	Fixtures []Fixture
}

type CalibrationResult struct {
	State      string // passed | failed | unknown
	TruePass   int
	FalsePass  int
	TrueFail   int
	FalseFail  int
	Detail     string
}

func LoadFixtures(root string) (FixtureSet, error)
func (s FixtureSet) CountByKind() map[string]int
func Calibrate(ev *Evaluator, set FixtureSet) (CalibrationResult, error)
```

Tests (`internal/reportlearning/evaluation/calibration_test.go`):

- `TestCorpusMatchesProposedDistribution` — the per-kind counts equal the §12 table and total 100.
- `TestEveryFixtureHasExpectedAnswer` — a fixture without an expectation fails to load.
- `TestPositiveCalibrationPasses` — known-good fixtures pass.
- `TestNegativeCalibrationFails` — known-bad fixtures fail.
- `TestAlwaysPassEvaluatorFailsCalibration` — the stub that passes everything is `failed`.
- `TestAlwaysFailEvaluatorFailsCalibration` — the stub that fails everything is `failed`.
- `TestHeldoutSeparateFromProposalSources` — no held-out fixture path appears in any candidate source path.

Acceptance: calibration distinguishes a real evaluator from a degenerate one, and the corpus matches the spec distribution exactly.

## Task 5: Paired comparison and persistence

- Add `internal/reportlearning/evaluation/comparison.go`. Compare a baseline run and a candidate run on the same fixture, subject configuration, resource budget, seed where supported, judge, rubric revision and renderer configuration. Record any control that was unavailable instead of assuming it held.
- Report denominators and paired changes per criterion: accuracy, readability, completeness, evidence traceability, remediation clarity, citations, formatting, localization. Define the intended improvement and acceptable variation before running, not after seeing numbers.
- Track operational metrics separately from quality metrics: latency, token use, cost, rendering errors, fallback frequency, persistence failures, snapshot integrity. Keep first-run failures alongside retries; a retry that succeeds does not erase the first failure.
- Bind every result to the exact content digest and rubric revision that produced it. Two evaluations with different digests are not comparable and must not be diffed.

Interfaces:

```go
type CriterionDelta struct {
	CriterionID string
	Baseline    int
	Candidate   int
	Total       int
}

type OperationalMetrics struct {
	LatencyMS          *int64
	Tokens             *int64
	CostMicros         *int64
	RenderingErrors    int
	FallbackCount      int
	PersistenceFailures int
	SnapshotIntegrity  string
}

type Comparison struct {
	ContentDigest        string
	RubricRevision       string
	BaselineEvaluationID int64
	CandidateEvaluationID int64
	Criteria             []CriterionDelta
	Operational          OperationalMetrics
	UnavailableControls  []string
}

func Compare(baseline, candidate Evaluation) (Comparison, error)
func (c Comparison) Persist(ctx context.Context, store EvaluationStore) error
```

`Compare` returns an error when the content digest or rubric revision differs.

Tests (`internal/reportlearning/evaluation/comparison_test.go`, plus a real-DB case in `db/reporting_evaluations_pg_test.go`):

- `TestCompareRejectsDigestMismatch`
- `TestCompareRejectsRubricRevisionMismatch`
- `TestCompareReportsPairedPerCriterionChanges` — denominators and deltas, not single numbers.
- `TestCompareRecordsUnavailableControls` — an absent control appears in `UnavailableControls`.
- `TestCompareRetainsFirstRunFailures` — a retry success leaves `FirstRunFailures` non-zero.
- `TestComparisonPersistsCounters` — every counter round-trips through `reporting_evaluation_comparisons`.

Acceptance: every comparison is reproducible from its stored digests and reports what it could not control.

## Task 6: Exit-gate proofs and the package boundary

- Prove every Phase 5 exit-gate sentence with a named test, and pin the boundary so later phases cannot weaken it.
- Add `internal/reportlearning/evaluation/exit_gate_test.go` with the gated tests below. These names are the contract; do not rename them.
- Add the boundary test described in Verification. The evaluator must stay reachable from reporting code only.

Tests (`internal/reportlearning/evaluation/exit_gate_test.go`):

- `TestExitGateSelfReviewBlocked`
- `TestExitGateFailedCalibrationBlocksPromotion`
- `TestExitGateMissingCriteriaBlocksPromotion`
- `TestExitGateMalformedResultsBlocksPromotion`
- `TestExitGateExactContentAndRubricIdentity` — every stored result carries the content digest and rubric revision and hash that produced it.
- `TestExitGateHardGatesHoldIndependently` — one failing gate blocks even when every other gate passes.
- `TestExitGateUnavailableEvaluationBlocksPromotion`
- `TestExitGateNoActivationPath` — no exported evaluator function returns, sets or implies an active revision.
- `TestExitGatePythonContractUnchanged` — `scripts/submission_review/review.py` still emits `review_version`, `rules_file`, `reviewer_model`, `submit_ready`, `failed_checks`, `verdicts`, and still exits `0` on submit-ready and `2` on gaps. Assert against the file, do not reimplement it.

Acceptance: the Phase 5 exit gate is proven by name, and no deliverable, gate or eligibility rule changes.

## Verification

```bash
gofmt -l internal/reportlearning db report
go build ./...
go vet ./...
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db ./internal/reportlearning ./report ./server ./verify ./knowledge -count=1
go test -race ./internal/reportlearning -count=1
```

Boundary test (in `exit_gate_test.go`): parse the non-test files of `agent/`, `tools/` and `report/` with `go/parser` and assert none imports `internal/reportlearning`. `report/` may carry memory only as `[]int64`. This is the same rule Phase 4 enforced; Phase 5 must not loosen it.

## Exit gates

Phase 5 gate, from the spec: "Self-review, failed calibration, missing criteria and malformed results block promotion. Every result identifies exact content and rubric revisions. Hard gates hold independently."

Mapped to proofs:

| Gate sentence | Proof |
| --- | --- |
| Self-review blocks promotion | `TestExitGateSelfReviewBlocked`, `TestEvaluationRejectsSelfReview` |
| Failed calibration blocks promotion | `TestExitGateFailedCalibrationBlocksPromotion`, `TestAlwaysPassEvaluatorFailsCalibration` |
| Missing criteria block promotion | `TestExitGateMissingCriteriaBlocksPromotion`, `TestValidateRejectsMissingCriterion` |
| Malformed results block promotion | `TestExitGateMalformedResultsBlocksPromotion`, `TestValidateRejectsStringForBoolean` |
| Every result identifies exact content and rubric revisions | `TestExitGateExactContentAndRubricIdentity`, `TestRubricDigestIsStable` |
| Hard gates hold independently | `TestExitGateHardGatesHoldIndependently`, `TestGateUnknownIsNotPass` |

§12 hard-gate rows (authorization `0`, verification regression `0`, cross-audience disclosure `0`, unsupported claims `0`, unapproved retrieval `0`, criteria exactly once `100%`, rollback and format `100%`, owner approval bound `required`) are each covered by a `TestGate*` case in Task 3; the `required` row reports `pending` in Phase 5 because owner approval is Phase 6.

§16 scenarios owned by this phase: subject equals reviewer → rejected; evaluator omits or duplicates a criterion, or returns a string for a boolean → rejected; evaluation unavailable or calibration fails → promotion blocked; approved content changes → previous approval invalid (digest mismatch, `TestCompareRejectsDigestMismatch`).

Deliverables are unchanged, and this phase adds no path that activates a revision.
