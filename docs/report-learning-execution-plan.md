# Report-learning execution plan (Phases 0–1)

Derived from [hermes-inspired-self-improvement-plan.md](hermes-inspired-self-improvement-plan.md).
That design document is the spec; this file is the task breakdown Phases 0
and 1 require, written because the design doc has no `Task N` headings the
executor can cut briefs from.

Scope: the plan's own first milestone — **Phase 0 (baseline and immutable
boundaries)** and **Phase 1 (reporting snapshots and persistence)**. Nothing
here changes what a report says. Phase 1 adds the record of *which inputs
produced* a report; learned guidance stays out of the renderer until Phase 4+.

Global constraints:

- Additive, numbered migration only. Never edit a published migration
  (checksum gate in `db/db.go`). Next free number: check `db/migrations/` at
  implementation time.
- No change to authorization, verification gates, finding eligibility,
  scoring, or agent/prompt behavior.
- Existing report output must be byte-identical in `off` mode. The new
  snapshot must never fail a generation that works today.
- Every new behavior gets a test that was watched failing first.
- Persistence lives in `db`; orchestration in `server`; rendering in `report`.
  The renderer receives a resolved value and imports no proposal service.

## Task 1: Resolved report bundle and its digest

Carry the inputs that produced one report as a single resolved value, frozen
once per generation, plus a stable content digest.

Interfaces:
- `report/bundle.go`: `type Bundle struct { Revision string; Locale string;
  TemplateDigests map[string]string; FallbackDecisions []FallbackDecision;
  MemoryRevisionIDs []int64; ModelConfigID string; EvidenceDigest string
  SchemaVersion int }`
- `(*Bundle) Digest() string` — deterministic SHA-256 over canonical JSON.
- `ResolveBundle(skillDir, locale string, memIDs []int64) (*Bundle, *skillContent)`
  reads the skill files once and records, per file, whether the editable file
  or the built-in default was used (the fallback decision) and the file's
  SHA-256 when present.

Tests:
- Digest is stable across calls and independent of map iteration order.
- Editing a skill file after resolution does not change the already-resolved
  bundle or its digest (snapshot, not live view).
- Every skeleton file records a fallback decision naming `file` vs `builtin`.

Acceptance: a generation that resolves a bundle twice while a file changes
between the calls produces two different digests, and each digest matches the
content that was actually read.

## Task 2: Migration — report snapshots and decisions

Add the durable record linking a report to the inputs that produced it.

Interfaces:
- `db/migrations/NNNN_reporting_snapshots.sql` creating
  `report_snapshots` and `report_decisions` (columns below).
- `db/report_snapshots.go`: `SaveReportSnapshot`, `GetReportSnapshot`,
  `ListReportSnapshots(taskID)`.

Schema (locked in the migration, immutable once published):

```
report_snapshots(
  id BIGSERIAL PK,
  task_id TEXT NOT NULL DEFAULT '',
  report_id BIGINT REFERENCES reports(id) ON DELETE SET NULL,
  bundle_digest TEXT NOT NULL,
  bundle JSONB NOT NULL DEFAULT '{}'::jsonb,
  locale TEXT NOT NULL DEFAULT '',
  app_revision TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
)
report_decisions(
  id BIGSERIAL PK,
  subject_kind TEXT NOT NULL,     -- 'report_snapshot' now; later revision/approval
  subject_id BIGINT NOT NULL,
  actor TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  before_digest TEXT NOT NULL DEFAULT '',
  after_digest TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
)
```

Tests (integration, skipped without a DSN like the rest of `db`):
- Migration applies once and is checksum-stable (existing suite covers the
  mechanics; a new test asserts the tables and columns exist).
- Saving the same bundle digest twice for one task is idempotent (no
  duplicate rows) — reconcile with the plan's "one snapshot per generation".
- Deleting the parent `reports` row keeps the snapshot (ON DELETE SET NULL).

Acceptance: a report generated today can be traced to a digest that
reproduces the exact resolved bundle JSON.

## Task 3: Generation records its snapshot (off-mode safe)

Wire Phase 1 into the job without changing output.

Interfaces:
- `server/report.go`: after a successful generation AND after `AddReport`,
  save one snapshot row keyed to the new report id. Persistence failure logs
  and never fails the job (mirrors the plan: "separate artifact success from
  metadata persistence success").

Tests:
- With a nil DB and a successful markdown generation, the job still succeeds
  (persistence is best-effort).
- The snapshot row's `bundle_digest` equals `Bundle.Digest()` computed from
  the same resolved inputs.
- A second generation for the same task with the same inputs does not create
  a second snapshot (idempotent by digest+task).

Acceptance: `BLACKDRAGON_REPORT_LEARNING` unset (off) changes no output bytes
and adds only a snapshot row.

## Task 4: Feature-mode switch, default off

Introduce the single mode switch the plan's §13 specifies, checked per
generation, unknown values treated as off.

Interfaces:
- `server/reportlearning.go`: `reportLearningMode() string` returning
  `off|observe|shadow|approved`, mirroring `rsiLessonsMode()`.

Tests:
- Unset/unknown/garbage values → `off`.
- `off` disables snapshot writing entirely (no row).
- `observe` writes the snapshot; `shadow`/`approved` also write it but do not
  yet consume learned guidance.

Acceptance: no configuration can enable adoption in this milestone.
