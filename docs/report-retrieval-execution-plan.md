# Report-learning retrieval execution plan (Phase 4)

Derived from [hermes-inspired-self-improvement-plan.md](hermes-inspired-self-improvement-plan.md)
§6, §7, §11 and the Phase 4 entry in §14. That design document is the spec.
This file is the task breakdown Phase 4 requires, because the design doc has no
`Task N` headings an executor can cut briefs from. It continues
[report-memory-execution-plan.md](report-memory-execution-plan.md), which
completed Phase 3.

Scope: **Phase 4 — Scoped retrieval in shadow mode.** Select the eligible
reporting memory one generation may consume, deterministically and within size
limits, and record the selection without changing a single deliverable. Nothing
here activates guidance: there is still no active pointer, no owner approval and
no approved-mode consumption. Shadow mode means the selector runs, its result is
logged and recorded in the bundle, and the renderer ignores it.

Global constraints:

- Additive numbered migration only; never edit a published one. Next free
  number at planning time: `0041`.
- Read-only. Retrieval inserts, updates and deletes nothing and records no
  decision. A shadow run changes no row.
- Only `validated` revisions with at least one live (non-withdrawn) source and a
  non-NULL audience equal to the requested company are selectable. `candidate`,
  `quarantined`, `rejected`, `suspended`, `archived`, unavailable-audience and
  other-company rows are never returned. The selector is the future approved
  selector, so it must already enforce the approved bar.
- Deterministic throughout: no model call, no embedding, no network, no clock.
  The same rows produce the same selection, in the same order, every run.
- Deliverables are unchanged. `Bundle.MemoryRevisionIDs` records the selection
  and the bundle digest therefore changes, but the rendered report is
  byte-identical to a run with no selection. The renderer consumes no memory.
- Operational agents cannot reach reporting memory: `agent/`, `tools/` and the
  `report` renderer must not import `internal/reportlearning`.
- Every new behavior gets a test watched failing first. PostgreSQL tests skip
  without `BLACKDRAGON_PG_DSN`, like the rest of `db`.

## Task 1: Indexed retrieval query

Add the filtered, deterministic query the selector needs and the index that
keeps it cheap. Phase 3's `EligibleMemoryRevisions` stays as the unfiltered
view its exit-gate tests pin; this is a separate, narrower read.

Interfaces:

- `db/migrations/0041_reporting_memory_retrieval.sql`:

  ```sql
  -- Audience-first access path for scoped retrieval. The Phase 3 unique slot
  -- index leads with category, so it cannot serve "all slots for one audience".
  CREATE INDEX IF NOT EXISTS idx_report_memory_items_audience
      ON report_memory_items(company_id, section, locale)
      WHERE company_id IS NOT NULL;
  ```

- `db/reporting_memory.go`:
  - `func (d *DB) SelectMemoryRevisions(companyID int64, locale string, sections []string, limit int) ([]*MemoryCandidate, error)`
    - `companyID <= 0`, `locale == ""` or `len(sections) == 0` → empty slice, no query.
    - SQL: join `report_memory_items i` to `report_memory_revisions r` on
      `r.item_id = i.id`, `WHERE i.company_id = $1 AND i.locale = $2 AND i.section = ANY($3)
      AND r.status = 'validated' AND EXISTS (SELECT 1 FROM report_memory_sources s
      WHERE s.revision_id = r.id AND s.withdrawn_at IS NULL)
      ORDER BY i.section, r.id`.
    - `limit`: `<= 0` → 200; clamp to `[1, 200]`.
    - Reuse `memoryCandidateSelect` and `scanMemoryCandidates` so the row shape
      cannot drift from the Phase 3 reads.
- Section vocabulary: the eight values already pinned by the `0040` CHECK
  (`executive_summary`, `findings`, `remediation`, `compliance`, `formatting`,
  `privacy`, `methodology`, `appendix`). The query trusts the caller's filter;
  the selector validates the names.

Tests (`db/reporting_memory_retrieval_test.go`):

- A validated revision with a live source is returned; `candidate`,
  `quarantined`, `rejected`, `suspended` and `archived` revisions are not.
- A revision whose only source is withdrawn is not returned.
- Another company's item and an unavailable-audience (`company_id NULL`) item
  are not returned.
- `locale` and `sections` filter exactly; a matching revision in a different
  locale or section is not returned.
- Ordering is `(section, revision id)` regardless of insertion order; `limit`
  truncates deterministically and is clamped (0 → 200, 999 → 200).
- Degenerate inputs (`companyID <= 0`, empty locale, empty sections) return an
  empty slice without error.
- The new index exists (`pg_indexes` lookup), and the migration applies on a
  database that already ran `0040`.

Acceptance: only eligible revisions are reachable, filters are exact, ordering
is total and the access path is indexed.

## Task 2: Deterministic selector

Turn raw eligible rows into a bounded, ordered selection. Pure logic over the
Task 1 query; no I/O beyond the store call.

Interfaces:

- `internal/reportlearning/retrieval.go`:
  - `type RetrievalLimits struct { PerSection int; TotalRunes int; MaxItems int }`
  - `func DefaultRetrievalLimits() RetrievalLimits` — `{PerSection: 3, TotalRunes: 1200, MaxItems: 12}`.
    A non-positive field means "unlimited" for that dimension; the default is
    what callers use.
  - `type SelectedRevision struct { RevisionID, ItemID int64; Category, Section, Locale, Content string; LiveSources int }`
  - `type RetrievalResult struct { Selected []SelectedRevision; Considered int; Dropped int; Reason string }`
  - `func (r RetrievalResult) IDs() []int64` — selected revision ids, in result order.
  - `func (s *Service) Retrieve(companyID int64, locale string, sections []string, limits RetrievalLimits) (RetrievalResult, error)`
    - Normalize `sections`: trim, drop empty and unknown names, dedupe keeping
      the caller's order. Empty result → empty selection, `Reason:
      "no_sections"`.
    - `companyID <= 0` or empty locale → empty selection, `Reason:
      "no_audience"` / `"no_locale"`.
    - Fetch with `SelectMemoryRevisions(companyID, locale, sections, 0)`
      (the query's own cap), then rank **within each section**:
      1. `LiveSources` descending (better-supported first);
      2. content rune length ascending (shorter, more focused guidance first);
      3. `RevisionID` ascending.
    - Apply `PerSection` cap per section, `MaxItems` overall, and `TotalRunes`
      over selected content: a candidate that would exceed the rune budget is
      skipped and counted in `Dropped` (never truncated — guidance is not cut
      mid-sentence).
    - Output order is the normalized section order, then the section's rank.
    - `Considered` is every row the store returned; `Dropped` is every
      considered row not selected for a limit reason.
  - `Store` gains `SelectMemoryRevisions(companyID int64, locale string, sections []string, limit int) ([]*db.MemoryCandidate, error)`.
- Section names come from the `0040` vocabulary; a small package-level set
  (`validSection`) rejects typos instead of silently selecting nothing.

Tests (`retrieval_test.go`, fake store):

- Ranking is deterministic regardless of the store's row order (shuffled fake
  input yields one identical result).
- Support beats recency; shorter content breaks a support tie; revision id
  breaks a length tie.
- Per-section cap, `MaxItems` and `TotalRunes` each drop the expected rows and
  report the expected `Dropped` count; an oversized single item is skipped
  rather than truncated.
- Unknown and duplicate section names are dropped/deduped while order is kept;
  all-unknown sections → `no_sections`.
- Degenerate inputs return empty results with the documented `Reason`.
- `IDs()` preserves result order.

Acceptance: one deterministic selection for one input, every limit enforced,
and no non-eligible row can appear because the store never returns one.

## Task 3: Shadow selection, logging and bundle recording

Run the selector for a task and record what it chose, without touching the
deliverable.

Interfaces:

- `internal/reportlearning/retrieval.go` (same file):
  - `func (s *Service) ShadowSelect(taskID, locale string, sections []string, limits RetrievalLimits) (RetrievalResult, error)`
    - Resolve the audience with `Store.ReportTaskAudience(taskID)`. `nil` →
      empty selection, `Reason: "ambiguous_audience"`, no store read of memory.
    - Otherwise call `Retrieve`.
    - Emit exactly one structured log line via the service logger:
      `slog.Info("report memory shadow selection", "task_id", taskID,
      "company_id", companyID, "selected", result.IDs(), "considered", n,
      "dropped", n, "reason", result.Reason)`.
    - Never write. No decision row, no status change.
  - `Service` gains a logger: `New(store)` keeps using `slog.Default()`;
    `NewWithLogger(store Store, logger *slog.Logger) *Service` is the testable
    constructor (nil logger → `slog.Default()`).
- `report` package: **no production change**. The caller records a shadow
  selection with the existing hook:
  `in.SetBundleMemoryIDs(result.IDs())` before `ResolveGenInput(in)`. The bundle
  then records the ids (sorted, `CanonicalJSON`) and the digest changes; the
  renderer still reads no memory, so the output bytes do not.

Tests (`retrieval_test.go` fake-store logging, `report/shadow_memory_test.go`):

- `ShadowSelect` with an ambiguous audience returns an empty result, logs the
  reason, and performs no memory query.
- `ShadowSelect` logs the selected ids, considered and dropped counts exactly
  once (buffer `slog.Handler`), and leaves item/revision/source/decision counts
  unchanged.
- A document built twice from the same input — once with no memory ids, once
  with a selection — renders **byte-identical** output; the second bundle
  records the sorted ids and a different bundle digest.
- `Bundle.MemoryRevisionIDs` stays empty when no selection is recorded (the
  Phase 3 behavior is preserved).

Acceptance: shadow selection is observable, auditable and read-only, and no
deliverable changes.

## Task 4: Exit-gate proofs

Prove every Phase 4 exit-gate sentence with a named test, and pin the package
boundary.

Interfaces: no production surface beyond Tasks 1–3.

Tests:

- `internal/reportlearning/retrieval_pg_test.go`:
  - **Deliverables are unchanged** — `TestExitGateDeliverablesUnchanged`: a
    real-DB selection recorded on `GenInput` still renders the same bytes as no
    selection (golden comparison, both locales used by the fixtures).
  - **Only eligible revisions appear in the approved selector** —
    `TestExitGateOnlyEligibleRevisionsSelected`: seed `candidate`,
    `quarantined`, `rejected`, `suspended`, `archived`, withdrawn-source,
    other-company and NULL-audience rows next to validated ones; only the
    validated, live, in-scope rows come back.
  - **Scope, size and fallback tests pass** —
    `TestExitGateScopeAndSizeLimits`: non-positive company, empty locale,
    unknown section and no-memory audience return empty selections; per-section,
    total-rune and `MaxItems` caps hold on real rows; deleting the company makes
    the selection empty; a no-memory generation still renders the baseline.
  - **Retrieval quality with controlled approved test records** —
    `TestRetrievalQualityOnControlledRecords`: a fixed corpus of validated
    records across sections plus ineligible noise yields exactly the expected
    revision ids, in the expected order, with the expected per-section counts
    (precision/recall asserted as a table, not a prose claim).
  - **Operational agents cannot access reporting memory** —
    `TestExitGateOperationalAgentsCannotReachMemory` (in package
    `reportlearning`): parse the non-test files of `agent/`, `tools/` and
    `report/` with `go/parser` and assert none imports
    `internal/reportlearning`; assert `report/` carries memory only as
    `[]int64`. No new dependency.

Acceptance: every exit-gate sentence has a named, passing test; the selector is
read-only; the renderer and operational agents are provably isolated.

## Verification commands

```bash
gofmt -l internal/reportlearning db report
go build ./...
go vet ./...
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db ./internal/reportlearning ./report ./server ./verify ./knowledge -count=1
go test -race ./internal/reportlearning -count=1
```

`./server` must stay green: Phase 4 adds no route and changes no generation
path. The renderer still consumes no learned guidance; `MemoryRevisionIDs` is
recorded in shadow runs but nothing reads it. Approved-mode consumption and the
`report_learning.mode` setting remain Phase 7 work.
