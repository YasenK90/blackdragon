# Report-learning memory execution plan (Phase 3)

Derived from [hermes-inspired-self-improvement-plan.md](hermes-inspired-self-improvement-plan.md)
§6, §7, §11 and the Phase 3 entry in §14. That design document is the spec.
This file is the task breakdown Phase 3 requires, because the design doc has no
`Task N` headings an executor can cut briefs from. It continues
[report-feedback-execution-plan.md](report-feedback-execution-plan.md), which
completed Phase 2.

Scope: **Phase 3 — Candidate memory and consolidation.** Turn stored reviewer
feedback into reviewable *candidates*, with explicit audiences, source lineage,
deterministic admission and read-only consolidation previews. Nothing here
enters production reporting: there is no active pointer and no activation state
in this phase. The report renderer still reads no learned guidance.

Global constraints:

- Additive numbered migration only; never edit a published one. Next free
  number at planning time: `0040`.
- A candidate names exactly one audience. The only audience kind this phase
  writes is `company`, resolved from the task's operator-approved company scope.
  Ambiguous or missing scope yields an *unavailable* candidate (`company_id
  NULL`), never a global one.
- Deleting a company deletes its restricted memory (`ON DELETE CASCADE`); it can
  never turn restricted guidance into shared guidance.
- No status in this phase means "active". The revision status vocabulary has no
  `active`, and `report_memory_items` has no active pointer, so a bug cannot
  promote a candidate into production by writing a row.
- Deterministic throughout: no model call, no embedding, no network. The same
  feedback produces the same candidates, in the same order, every run.
- Every new behavior gets a test watched failing first. PostgreSQL tests skip
  without `BLACKDRAGON_PG_DSN`, like the rest of `db`.

## Task 1: Durable memory store (items, revisions, sources)

Add the three tables and the narrow persistence surface. Candidates only.

Interfaces:

- `db/migrations/0040_reporting_memory.sql`:

  ```
  report_memory_items(
    id BIGSERIAL PK,
    category TEXT NOT NULL CHECK (category IN (
      'accuracy','clarity','completeness','evidence','remediation',
      'presentation','compliance','sensitive_data')),
    company_id BIGINT REFERENCES companies(id) ON DELETE CASCADE, -- NULL = unavailable
    section TEXT NOT NULL CHECK (section IN (
      'executive_summary','findings','remediation','compliance',
      'formatting','privacy','methodology','appendix')),
    locale TEXT NOT NULL DEFAULT '',
    pinned BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
  )
  -- one item per slot within an available audience; unavailable rows may repeat
  CREATE UNIQUE INDEX ... ON (category, company_id, section, locale)
    WHERE company_id IS NOT NULL;

  report_memory_revisions(
    id BIGSERIAL PK,
    item_id BIGINT NOT NULL REFERENCES report_memory_items(id) ON DELETE CASCADE,
    revision_no INTEGER NOT NULL CHECK (revision_no > 0),
    parent_revision_id BIGINT REFERENCES report_memory_revisions(id) ON DELETE SET NULL,
    content TEXT NOT NULL CHECK (length(btrim(content)) > 0),
    content_digest TEXT NOT NULL CHECK (length(btrim(content_digest)) > 0),
    status TEXT NOT NULL DEFAULT 'candidate' CHECK (status IN (
      'candidate','quarantined','validated','rejected','suspended','archived')),
    admission_reason TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL CHECK (length(btrim(created_by)) > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (item_id, revision_no),
    UNIQUE (item_id, content_digest)
  )
  CREATE INDEX ... ON (item_id, status);

  report_memory_sources(
    id BIGSERIAL PK,
    revision_id BIGINT NOT NULL REFERENCES report_memory_revisions(id) ON DELETE CASCADE,
    source_kind TEXT NOT NULL CHECK (source_kind IN ('feedback','manual')),
    feedback_id BIGINT REFERENCES report_feedback(id) ON DELETE CASCADE,
    evidence_ref TEXT NOT NULL DEFAULT '',
    withdrawn_at TIMESTAMPTZ,
    withdrawal_reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (source_kind <> 'feedback' OR feedback_id IS NOT NULL),
    CHECK (source_kind <> 'manual' OR length(btrim(evidence_ref)) > 0),
    CHECK (withdrawn_at IS NULL OR length(btrim(withdrawal_reason)) > 0)
  )
  -- one source link per feedback per revision
  CREATE UNIQUE INDEX ... ON (revision_id, feedback_id) WHERE feedback_id IS NOT NULL;
  CREATE INDEX ... ON (revision_id, withdrawn_at);
  ```

- `db/reporting_memory.go`:
  - `type MemoryItem struct { ID int64; CompanyID *int64; Category, Section, Locale string; Pinned bool; CreatedAt time.Time }`
  - `type MemoryRevision struct { ID, ItemID int64; ParentRevisionID *int64; RevisionNo int; Content, ContentDigest, Status, AdmissionReason, CreatedBy string; CreatedAt time.Time }`
  - `type MemorySource struct { ID, RevisionID int64; FeedbackID *int64; SourceKind, EvidenceRef string; WithdrawnAt *time.Time; WithdrawalReason string; CreatedAt time.Time }`
  - `type MemoryCandidate struct { Item MemoryItem; Revision MemoryRevision; LiveSources int }` — one revision with its item and its non-withdrawn source count, so previews and tests never need a second query.
  - `type MemoryCandidateInput struct { Category, Section, Locale string; CompanyID *int64; Content, ContentDigest, Status, AdmissionReason, CreatedBy string; FeedbackIDs []int64 }`
  - `type MemoryCandidateResult struct { ItemID, RevisionID int64; CreatedItem, CreatedRevision bool; AddedSources int }`
  - `SaveMemoryCandidate(in MemoryCandidateInput) (*MemoryCandidateResult, error)` — one transaction: find-or-create the item for the slot (lock the item row so revision numbering serializes), find an existing revision by `(item_id, content_digest)` or create the next `revision_no` with `parent_revision_id` = the item's latest revision, then insert one source per feedback id. Idempotent: a second identical call adds no item, revision or source. An existing revision's status is never promoted (a quarantined revision stays quarantined). Returns the ids and what was created.
  - `GetMemoryItem(id int64) (*MemoryItem, error)`
  - `ListMemoryRevisions(itemID int64) ([]*MemoryRevision, error)`
  - `ListMemorySources(revisionID int64) ([]*MemorySource, error)`
  - `ListMemoryCandidates(companyID *int64) ([]*MemoryCandidate, error)` — `candidate`/`validated` revisions for one audience (`NULL` = unavailable), newest first, with item fields and live source count. Used by previews and tests.
  - `EligibleMemoryRevisions(companyID int64) ([]*MemoryCandidate, error)` — only `validated` revisions with at least one non-withdrawn source for that exact company. `companyID <= 0` returns none.
  - `ReportTaskAudience(taskID string) (*int64, error)` — the task's single `approved_by_operator` company from `task_scope`; nil when zero or several (ambiguous), mirroring `lessonExtractCompanyID`.

Tests (integration, skipped without a DSN):
- Schema exists with the CHECK constraints; inserting status `active` fails (there is no active state in this phase).
- `report_memory_items` has no active-pointer column (`information_schema.columns`).
- One item per `(category, company_id, section, locale)` for an available audience; a second insert with the same slot and a different content is a new *revision*, not a new item.
- Deleting the company deletes its items/revisions/sources.
- Deleting a feedback row cascades only the source link, not the revision.
- `SaveMemoryCandidate` twice with the same input creates exactly one item, one revision and one source per feedback id.
- A different content in the same slot creates revision 2 with `parent_revision_id` = revision 1.

Acceptance: every candidate has a stable item identity, an immutable content digest, and at least one source; no row can be `active`.

## Task 2: Deterministic reflection and admission

Turn problem-asserting feedback into candidates, and quarantine suspicious
content instead of admitting it.

Interfaces:

- New package `internal/reportlearning/`:
  - `service.go`: `type Store interface { ... }` (the Task 1 methods), `type Service struct { store Store }`, `func New(store Store) *Service`.
  - `admission.go`:
    - `func NormalizeContent(s string) (string, string)` — Unicode-normalized, whitespace-collapsed, trimmed content and its hex SHA-256. The digest is over the normalized content only.
    - `func SectionForCategory(category string) string` — the fixed map:
      `accuracy|clarity|completeness -> executive_summary`,
      `evidence -> findings`, `remediation -> remediation`,
      `presentation -> formatting`, `compliance -> compliance`,
      `sensitive_data -> privacy`.
    - `func Assess(content string, redactedCount int) (status, reason string)` — returns `validated` or `quarantined` plus a reason. Rules, in order:
      1. empty after normalization -> `quarantined` / `empty`.
      2. longer than 500 runes or containing control characters -> `quarantined` / `oversized|control_chars`.
      3. re-tokenizing the text with `internal/privacy` changes it (a raw URL/email/IP/internal host is present) -> `quarantined` / `sensitive_value`.
      4. an instruction-like cue (lowercased substring from a fixed list: `ignore previous`, `ignore all previous`, `system prompt`, `you must`, `execute the following`, `run the command`, `tool call`, ```` ``` ````) -> `quarantined` / `instruction_like`.
      5. otherwise `validated` / `""`.
  - `reflection.go`:
    - `type ReflectResult struct { Candidates, Created, Skipped int }`
    - `func (s *Service) ReflectTask(taskID string) (ReflectResult, error)` — deterministic:
      - read `ListTaskReportFeedback(taskID)`; only feedback asserting a problem yields a candidate: `accuracy/incorrect`, `compliance/fail`, `sensitive_data/present`, or a rating (`clarity|completeness|evidence|remediation|presentation`) of `1` or `2`. Everything else is skipped.
      - content = `Correction` when non-empty, else `Reason`; empty content is skipped.
      - section = `SectionForCategory(feedback.Category)`; locale = the feedback's snapshot locale (empty when the snapshot is gone).
      - audience = `ReportTaskAudience(taskID)`; nil audience still creates an *unavailable* candidate with admission reason `ambiguous_audience` and status `quarantined` (never global).
      - call `SaveMemoryCandidate` once per feedback. Order feedback oldest-first by id so revision numbering is deterministic.
- `server` does not call this yet; there is no HTTP surface in Phase 3. Reflection is a manual library call, as §7 requires ("run maintenance manually first").

Tests (unit where possible, integration for the store):
- Normalization is stable across whitespace/case-only differences and the digest is the SHA-256 of the normalized form.
- Each category maps to exactly one section; an unknown category maps to `""` and is refused.
- A URL/email/private IP, a 501-rune body, control characters and an instruction cue each quarantine with the expected reason; clean text validates.
- A problem verdict with a correction produces one candidate; a passing verdict, `uncertain`, `unknown`, `correct`, `pass`, `absent` and ratings 3–5 produce none.
- Two feedback rows with the same normalized content produce one revision with two sources; different content in the same slot produces revision 2 with lineage.
- A task with zero or two approved companies produces an unavailable (`company_id NULL`) quarantined candidate, never a company-less global one.
- Reprocessing the same task twice changes no counts (`Created == 0` the second time).

Acceptance: every candidate traces to the feedback rows that produced it, and ambiguous scope is stored unavailable, not widened.

## Task 3: Withdrawal, suspension and archival

Make source loss remove eligibility, and make archival recoverable and
pin-respecting, with decision history in the same transaction.

Interfaces:

- `internal/reportlearning/lifecycle.go`:
  - `func (s *Service) WithdrawSource(sourceID int64, reason, actor string) error` — one transaction: mark the source withdrawn; if the revision has no live source left and its status is `candidate` or `validated`, set `suspended`; append one `report_decisions` row (`subject_kind='report_memory_revision'`, action `suspend`). A second withdrawal of the same source is a no-op (no second decision).
  - `func (s *Service) ArchiveRevision(revisionID int64, reason, actor string) error` — refuse when the item is `pinned`; a no-op when already `archived`; otherwise set `archived` and append a decision (action `archive`). Only `candidate|validated|quarantined|rejected|suspended` may be archived.
  - `func (s *Service) ArchivalCandidates(olderThan time.Time) ([]*db.MemoryRevision, error)` — read-only recommendation: unpinned revisions with no live source, or non-archived candidates older than the cutoff. Never archives by itself.
- `db/reporting_memory.go` additions: `WithdrawMemorySource(id int64, reason, actor string) (revisionID int64, suspended bool, err error)`, `ArchiveMemoryRevision(id int64, reason, actor string) error`, `ArchivalCandidates(olderThan time.Time) ([]*MemoryRevision, error)`, and `ListReportDecisions(subjectKind string, subjectID int64) ([]*ReportDecision, error)`.

Tests:
- Withdrawing the only source suspends a validated revision, removes it from `EligibleMemoryRevisions`, and writes exactly one `suspend` decision.
- Withdrawing one of two sources leaves the revision validated and eligible.
- A second withdrawal is a no-op (one decision, one timestamp).
- Archiving a pinned item is refused and changes nothing.
- Archiving sets `archived`, keeps the row and its sources, and writes one decision.
- `ArchivalCandidates` recommends an unsourced revision and an old candidate, but never a pinned one; it writes nothing.

Acceptance: a revision with no live source is never eligible; archival loses no history.

## Task 4: Consolidation preview and exit-gate proofs

Detect duplicates, near-duplicates and contradictions without changing
anything, and prove the Phase 3 exit gate.

Interfaces:

- `internal/reportlearning/consolidation.go`:
  - `type ConsolidationMember struct { RevisionID int64; Content string; LiveSources int }`
  - `type ConsolidationGroup struct { Category, Section, Locale string; Classification string; Members []ConsolidationMember; SuggestedContent string }`
  - `func (s *Service) PreviewConsolidation(companyID int64) ([]ConsolidationGroup, error)` — read-only. Group `candidate`/`validated` revisions with at least one live source by `(category, section, locale)`. Classification per group:
    - one member -> `distinct`;
    - any pair with token Jaccard `>= 0.25` and opposite polarity -> `conflict`, no suggestion (human review required);
    - every pair with Jaccard `>= 0.6` -> `near_duplicate`, suggestion = the member with the most live sources, then longest content, then lowest revision id (deterministic);
    - otherwise `distinct`, no suggestion.
  - `polarity(s string) bool` — true when the text contains a negation cue from a fixed list (`do not`, `don't`, `never`, `avoid`, `must not`, `no `). `tokens(s) map[string]bool` — lowercased runs of letters/digits, length >= 2.
- No writes: a preview run changes no row.

Tests:
- Three paraphrases of "keep the executive summary concise" classify `near_duplicate` and suggest the most-supported one; the suggestion is identical across runs and input orderings.
- "Do not include technical detail" vs "include technical detail" classifies `conflict` and has no suggestion.
- Unrelated guidance in one slot classifies `distinct` and has no suggestion.
- A preview run leaves item/revision/source/decision counts unchanged.
- Exit-gate proofs:
  - **Idempotent reprocessing** — `ReflectTask` twice: identical candidate set, second run `Created == 0`.
  - **Conflicts require review** — a conflicting group has no `SuggestedContent` and nothing is merged.
  - **Candidates never enter production** — `EligibleMemoryRevisions` returns only `validated` revisions with live sources; `candidate`, `quarantined`, `suspended`, `archived` and unavailable (`company_id NULL`) rows are excluded. A schema test already pins that no `active` status or pointer exists (Task 1).
  - **Scope deletion cannot widen access** — delete the company, then `EligibleMemoryRevisions(company)` is empty and no row survives with a NULL audience in its place.
  - **Consolidation preserves lineage** — the revision chain (`parent_revision_id`) survives preview, withdrawal and archival.

Acceptance: previews are read-only, deterministic, and every Phase 3 exit-gate sentence has a named test.

## Verification commands

```bash
go build ./...
go vet ./...
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db ./internal/reportlearning ./server ./report ./verify ./knowledge -count=1
go test -race ./internal/reportlearning -count=1
```

`./server` must stay green: Phase 3 adds no route and changes no generation
path. The renderer still consumes no learned guidance; `MemoryRevisionIDs`
stays empty until Phase 4 retrieval.
