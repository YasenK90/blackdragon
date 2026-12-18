# Reporting-learning operations runbook

Applies to the reporting-only learning subsystem described in
[hermes-inspired-self-improvement-plan.md](hermes-inspired-self-improvement-plan.md),
Phases 7–11 (migrations `0046_reporting_usage.sql`,
`0047_reporting_evaluation_runs.sql`, `0048_reporting_asset_bundles.sql` and
`0049_reporting_generation_metrics.sql`,
[db/reporting_usage.go](../db/reporting_usage.go),
[db/reporting_metrics.go](../db/reporting_metrics.go),
[server/reporting_usage.go](../server/reporting_usage.go),
[server/reporting_metrics.go](../server/reporting_metrics.go),
[server/reporting_evaluation.go](../server/reporting_evaluation.go),
[server/reporting_assets.go](../server/reporting_assets.go)).

This runbook covers the operational controls: the mode switch, owner
provisioning and named login, usage accounting, monitoring, the bounded
maintenance preview, backlog visibility, disable, backup/restore, retention,
rollback, the evaluation workflow, the company-scoped owner dashboard and the
Phase 11 release/recovery rehearsals. It does not describe how to improve
report wording; that remains an owner-reviewed proposal workflow. See the
[release readiness record](report-learning-release-readiness.md) for the
current gate evidence and pending owner sign-off.

## 1. Scope and safety invariants

- Reporting learning affects deliverables only. It never changes authorization,
  task scope, exclusions, verification gates, finding eligibility, tool
  permissions, planner/worker instructions or operational skills.
- Learning defaults to **off**. No setting enables automatic adoption.
- Activation requires an explicit company **reporting owner**
  (`reporting_owners`) with a named, active human account. With RBAC enabled,
  the route also requires `report:read` for GET and `report:write` for POST,
  or the administrator role. An administrator still needs company ownership.
  Disabling RBAC leaves the owner check in place. The session token must be a
  named-user token carrying `uid` and `pwd`; the legacy shared login token is
  rejected. Named owners sign in with their own username/password, and an
  administrator grants, lists and revokes ownership through the audited
  `/api/reporting/owners` routes (see §1.1).
- Usage accounting stores the minimum metadata needed to tell successful use
  from fallback. It never stores report content, evidence, prompts, model
  output, feedback text or credentials.
- A usage row can never activate, approve or promote guidance. The maintenance
  preview cannot either: it performs only reads.
- All monitoring and maintenance routes are company-scoped and owner-only.

### 1.1 Provisioning the first named owner (Phase 8A)

A deployment administrator signs in through the existing admin login to obtain
a legacy shared-admin token, then uses it only for the administrator ownership
workflow. That token is still rejected by owner decision routes.

```bash
# 1. Administrator obtains a session token with the existing login endpoint.
ADMIN=$(curl -s -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' \
  -d '{"username":"BlackDragon","password":"<admin-password>"}' | jq -r .token)

# 2. Grant ownership, creating the named local account in the same request.
curl -s -X POST "$BASE/api/reporting/owners?company_id=<id>" \
  -H "Authorization: Bearer $ADMIN" -H 'Content-Type: application/json' \
  -d '{"username":"alice","password":"<at-least-12-characters>","display_name":"Alice"}'

# 3. List or revoke existing company owners.
curl -s "$BASE/api/reporting/owners?company_id=<id>" -H "Authorization: Bearer $ADMIN"
curl -s -X DELETE "$BASE/api/reporting/owners/<user_id>?company_id=<id>" -H "Authorization: Bearer $ADMIN"

# 4. The named owner signs in with their own username and password.
OWNER=$(curl -s -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' \
  -d '{"username":"alice","password":"<at-least-12-characters>"}' | jq -r .token)
```

- A grant may target an existing account with `{"user_id": N}` or create a new
  local account with `{"username": "...", "password": "..."}`. Supplying a
  password for an existing account is refused instead of silently resetting it.
- Only a legacy shared-admin session or a named account with the RBAC
  administrator role may use the owner-admin routes. A named administrator
  cannot grant ownership to their own account.
- Named login creates a row in `user_sessions` and signs a token carrying
  `uid`, `pwd` and `jti`. Revoking that session, disabling the user, or
  removing the company owner row denies the next routed request. The legacy
  shared-login path for `/api/auth/login` is preserved for existing admin
  clients; reporting owner routes always require the named session.
- Grant, revoke and list actions and all denied reporting requests are written
  to `audit_logs` with action, scoped IDs, outcome and a reason code. Tokens,
  passwords, request bodies and report text are never stored in the audit row.
- Driving the web login page: the username field is editable and defaults to
  `BlackDragon` for the existing single-admin flow; a named user enters their
  own username and password.

## 1.2 Starting an evaluation (Phase 8B)

Owner-only, company-scoped:

```http
POST /api/reporting/evaluations?company_id=<id>
Authorization: Bearer <owner-token>
Content-Type: application/json

{
  "idempotency_key": "unique-owner-chosen-key",
  "draft": { ...proposal draft fields with no evaluation reference... },
  "subject_identity": "optional; defaults to owner:<username>",
  "improvement_target": "what must improve, recorded before scoring",
  "acceptable_variation": "what does not need to change, recorded before scoring",
  "controls": {
    "fixture_id": "reporting-heldout-v1",
    "subject_config": "reporting-draft",
    "resource_budget": "deterministic",
    "seed": 42,
    "renderer": "markdown-text-v1"
  }
}
```

- The draft uses the normal proposal validation and reference binding but must
  not contain an `evaluation` reference. Any authority-bearing field is
  re-derived server-side exactly like proposal creation.
- The server freezes the canonical draft bytes and digest, reviewed asset
  manifest, rubric revision/hash, 100-case held-out corpus digest, server-owned
  reviewer identity and controls before scoring. The reviewer identity and any
  client-supplied scores/pass flags/reviewer fields are rejected; strict JSON
  decoding refuses unknown fields.
- `reviewer_identity` is the built-in deterministic reviewer
  `reviewer:deterministic-report-observer:v1` by default. Candidate reports are
  derived from the frozen held-out reports by applying the draft's declarative
  text `before`/`after` changes in canonical order; calibration runs on the
  baseline/privacy/integrity/regression fixture sets and all 100 held-out cases
  are scored twice (baseline and candidate). Expected answers and manifest
  evidence are never passed to the reviewer.
- The response (and `GET /api/reporting/evaluations/<run-id>?company_id=<id>`)
  returns the stable `run_id`, `evaluation_id` (candidate evaluation),
  `baseline_evaluation_id`, `candidate_evaluation_id`, status, calibration,
  reason code, both output digests, shared `evaluation_input_id`, criteria
  denominators (100 per required criterion), gates, and persisted comparison
  rows. Status is `scored`, `blocked`, `unavailable` or `failed`; only a
  `scored` candidate evaluation with complete evidence can bind a proposal.
- Retrying with the same `idempotency_key` and identical frozen inputs returns
  the same run (HTTP 200, no new row). Reusing the key with any changed draft
  returns 409. A new key with an edited draft creates a new run; the old
  evaluation cannot bind the edited proposal because the frozen draft digest
  differs.
- The default corpus root is `testdata/reporting` relative to the process
  working directory; set `BLACKDRAGON_REPORT_EVALUATION_CORPUS` to an absolute
  path when the service does not run from the repository root.

### 1.3 Retained assets, integrity and rollback (Phase 9)

Approval of a reporting proposal now captures two immutable, content-addressed
asset bundles in PostgreSQL (`reporting_asset_bundles` /
`reporting_asset_files`):

- **baseline** — the original reviewed reporting assets, captured on the
  company's first approval; and
- **revision** — the resulting assets after applying the proposal's declarative
  changes to its parent bundle bytes.

Each bundle stores the exact asset bytes plus a canonical manifest binding the
company, kind, proposal/parent bundle and proposal, trusted Git revision and
review digest, evaluation id/content/evidence digest, rubric revision/hash,
corpus/controls digests, locales, formats and every retained asset hash/size.
The manifest and file rows are immutable; loads re-verify every digest, parent
chain and expected candidate bytes. The manifest is linked to the proposal in
the same transaction that approves it.

- **Trusted release binding:** configure
  `BLACKDRAGON_REPORTING_GIT_REVISION` and
  `BLACKDRAGON_REPORTING_REVIEW_DIGEST` (64 lowercase hex) from the trusted
  release process. If unset, the server resolves `HEAD` and `HEAD^{tree}` from
  the Git repository containing the skill directory or current directory.
  Client payloads never supply either value; approval fails closed when neither
  source is available.
- **Decision-time rechecks:** approve and rollback recheck the live owner,
  the current report rubric revision/hash, evaluation eligibility, supporting
  feedback sources, Phase 8 comparison/improvement evidence, parent/target
  bundles and manifest integrity inside the decision transaction. A rubric or
  content change requires a new evaluation before the revision can activate.
- **Revision rollback:**
  `POST /api/reporting/proposals/<target-id>/rollback?company_id=<id>` with the
  exact expected current id/digest. The target must be the active revision's
  one-step rollback target and have an intact retained bundle. Missing or
  corrupted content, or a foreign-company target, blocks the decision (409) and
  records an append-only `reporting_integrity_events` row; the pointer and
  decision history stay unchanged.
- **Restoring the initial baseline:** `POST /api/reporting/rollback/baseline?company_id=<id>`
  (or `/api/reporting/proposals/0/rollback`) with the active revision's expected
  id/digest. The active revision must be based on baseline and its retained
  bundle must name the intact baseline bundle. The pointer row is removed, a
  `reporting_baseline_restore_decisions` row is appended and restore state is
  set to the baseline bundle atomically.
- **Generation behavior:** explicit restores set `reporting_restore_state` and
  render from the verified retained bundle bytes even when local
  `report-generation/skeleton/...` files have drifted. Ordinary active
  generation verifies local files against the retained baseline; unexpected
  drift falls back safely to baseline, records a `fallback` usage row with
  reason `local_asset_drift`, and appends an integrity event. A new approval
  clears restore state. Local files are never overwritten. Default `off` mode
  is unchanged and still uses local customization only.
- **Retention:** `db.DeleteUnreferencedReportingAssetBundles` deletes only
  bundles older than a cutoff that are not linked to a proposal, not named by
  restore state and not a parent of another bundle. Referenced review artifacts
  are protected from pruning.

### 1.4 Owner dashboard and draft context (Phase 10A)

The owner dashboard lives at `/function/reporting` (linked from the sidebar as
Reporting learning) and its proposal detail screen at
`/function/reporting/detail?id=<id>`. It requires a company selection in the
sidebar: there is no all-companies view, and switching company remounts the
workspace (keyed by company id) so cached data from the previous company is
cleared immediately.

- **Overview** shows learning mode, generation/reliability metrics, quality
  criteria, paired comparison rollups, daily trends, denominators, snapshot
  integrity, unavailable controls, backlog, revision history, explicit restore
  state, the independent accounting-error counter and the bounded read-only
  maintenance preview. Unavailable rates and measurements display as
  `Unavailable`, never zero.
- **Draft and evaluation** uses the owner-only read-only
  `GET /api/reporting/draft-context?company_id=<id>&locale=<tag>` route to
  obtain the server-derived reviewed asset digest/content, current/parent
  revision, exact rollback target and company-scoped feedback candidate ids
  (feedback free text is never returned). Editing a draft field clears the
  prior evaluation result and generates a fresh idempotency key. Evaluation
  progress/status, calibration, gate outcomes, paired comparison rows and
  output digests are displayed before a pending proposal can be created.
- **Review queue** lists company proposals and the active pointer. Proposal
  detail shows before/after text, unified diff, rationale, formats, locales,
  feedback lineage, gate/eligibility reasons, paired results, retained bundle
  Git revision and review digest, current revision and exact rollback target.
- **Decisions** require a non-empty reason and send the loaded expected-current
  id/digest. A `409` stale response stops decision submission, clears the stale
  state only after the owner reloads and reviews the fresh detail, and never
  silently overwrites a newer decision. Denied users who open the detail URL
  directly receive the API's `401`/`403` and an access-denied view with no data.

## 2. Mode switch

One switch controls the subsystem, read per generation:

```bash
BLACKDRAGON_REPORT_LEARNING=off|observe|shadow|approved
```

| Value | Behavior | Usage outcome recorded |
|---|---|---|
| unset / `off` (default) | Existing reporting behavior. No snapshot or usage record. Emergency disable. | none |
| `observe` | Records the generation snapshot and a usage measurement. Deliverable is unchanged. | `observed` |
| `shadow` | Records the snapshot; approved guidance may be evaluated separately. Deliverable is unchanged. | `shadow` |
| `approved` | Owner-approved guidance may be consumed. If it cannot be, baseline/defaults are used and the fallback is recorded. | `applied` or `fallback` |

Unknown or empty values resolve to `off`. A future mode name this binary does
not understand can never enable learning. The value is read from the process
environment, so changing it means updating the service/container/systemd
environment and restarting (or otherwise reloading the process) for the next
generation.

There is deliberately no second “enable” flag. `approved` mode still requires
an owner-approved revision in the company's current pointer; without one, it
falls back.

### Which proposals can affect a report

For DOCX and Markdown, generation checks the current company proposal against
the frozen locale, format, asset hashes and exact original text. Supported
changes target the methodology, tools, standards, checklist or personnel JSON
under `skeleton/<locale>/`. The renderer applies all changes to a private copy.
A missing file, unsupported target or mismatch keeps the baseline intact.
SARIF uses findings directly and skips this presentation step.

## 3. Usage accounting

Usage is recorded after the artifact is written. Failed builds do not enter
the usage denominator. The generation handler calls the following helper.

```go
s.recordReportingUsage(ctx, companyID, proposalID, taskID, mode, outcome, reason, digest)
```

- `mode` is the mode resolved for that generation.
- `outcome` is `applied`, `fallback`, `observed` or `shadow`.
- `proposalID`/`digest` identify the owner-approved revision that was bound.
  Use `0` and `""` for baseline. A positive id is verified against
  `reporting_proposals`: it must exist, be in the same company, carry the exact
  digest and be `approved`. Otherwise nothing is written.
- Missing or ambiguous audience (`companyID <= 0`) is skipped. No unscoped row
  is created and no company/task identifiers are logged for it.
- Off/unknown mode is skipped. While the process mode is `off`, the recorder
  writes nothing even if a caller passes a stale active mode, so an emergency
  disable is absolute. Existing history remains available after disable.
- The write is best-effort and bounded (2 s). A failure is logged with the task
  id and never fails a generation whose artifact already exists.
- `task_id` (≤256 chars) and `reason` (≤512 chars) are control-character
  sanitized. Reasons are short labels such as `no_eligible_revision` or
  `integrity_mismatch`; never pass report text, evidence, model output or
  credentials.

Outcome vocabulary is part of the monitoring contract:

| Outcome | Meaning |
|---|---|
| `applied` | An approved revision was consumed. Requires `mode=approved` and a bound proposal. |
| `fallback` | Approved mode was configured but baseline/defaults were used. `proposal_id` may be 0 (no eligible revision) or a revision that failed verification. |
| `observed` | Observe mode recorded a measurement; the deliverable was unchanged. |
| `shadow` | Shadow mode evaluated separately; the deliverable was unchanged. |

Rows are append-only. The migration refuses `UPDATE`; deletion is reserved for
company deletion (`ON DELETE CASCADE`) and operator-run retention (§8).

## 4. Monitoring

Owner-only, company-scoped:

```http
GET /api/reporting/usage?company_id=<id>&window=720h
GET /api/reporting/metrics?company_id=<id>&window=720h
```

Both routes return the same read-only monitoring payload. `window` is a
positive Go duration up to `8760h` (one year); it defaults to 30 days. The
response contains:

- `learning.mode` — the process's current mode, `default_mode: "off"` and the
  setting name.
- `usage` — total and per-outcome counts, `approved_attempts`
  (`applied + fallback`), `applied_rate`, `fallback_rate`, `last_event_at`.
  A rate is `null`, not `0`, when approved mode produced no attempts. Never read
  `0` as “no failures” when the denominator is absent; check
  `approved_attempts`.
- `evaluations` — evaluation status counts and judge calibration states for the
  window. `blocked`, `failed` and `unavailable` stay separate so a broken
  evaluator is not mistaken for a quality verdict.
- `backlog` — pending/approved/rejected proposal counts, the oldest pending
  time and pending older than 24 h, plus the current revision pointer.
- `decisions` — approval/rejection/rollback counts for the window.
- `recent_decisions` — the newest ten owner decisions (actor, reason, exact
  pointer transition).
- `generations` — delivered/failed counts, first-run attempts/failures, retry
  count, rendering errors, fallback count, persistence failures, snapshot
  integrity counts, latency available/unavailable samples and aggregates,
  nullable token/cost totals with sample counts, unavailable controls and the
  number of historical manifests.
- `generation_trends` — per-day attempt/delivery/failure/fallback/persistence
  counts and nullable latency/token/cost aggregates.
- `quality` — per-criterion evaluation denominators and pass/fail/first-run
  counts, paired comparison counters and per-day evaluation trends.
- `reliability` and `denominators` — success/render/persistence/first-run/
  fallback/evaluation-blocked rates with their explicit denominators.
  Unavailable measurements (empty denominator or no samples) serialize as
  `null`, never `0`.
- `revision_history` — merged newest owner decisions and baseline restores
  (action, actor, reason, pointer transition, expected pointer and digests).
- `restore_state` — the active explicit rollback/baseline restore target, or
  `null`. `monitoring.accounting_errors` is the server's independent counter of
  best-effort accounting write failures.
- Aggregate generation/quality sections contain no task ids, report ids, report
  text, evidence, prompts or feedback free text.

### 4.1 Generation manifests and metric events (Phase 10B)

Migration `0049_reporting_generation_metrics.sql` adds two append-only,
company-scoped tables:

- `reporting_generation_manifests` — one immutable row per delivered report
  artifact, even when inputs repeat. It stores the exact canonical frozen
  bundle bytes and digest, the final artifact SHA-256 and byte size, the report
  row when persisted, format/locale/mode/outcome, app revision and a derived
  manifest digest. The manifest is recorded only after the artifact bytes are
  hashed. A trigger refuses `UPDATE`; cleanup is limited to company cascade or
  explicit operator retention.
- `reporting_generation_metrics` — one row per build/generation attempt
  (`delivered` or `failed`) with a per-company/task attempt number, first-run
  and retry flags, latency, nullable input/output tokens and cost (`NULL` means
  unavailable, not zero), rendering-error flag, fallback count, persistence
  failure, snapshot integrity (`ok`/`missing`/`mismatch`/`unavailable`),
  unavailable-control labels and a bounded error code. A retry is appended as a
  new row so a successful retry preserves the first failure. A trigger refuses
  `UPDATE`.

The generation handler records a failed attempt when a gate/render build fails,
and records the manifest plus a delivered metric event after the artifact and
snapshot handling finish. Mode `off` records nothing. Failed accounting writes
increment the process-local `reportingAccountingErrors` counter surfaced as
`monitoring.accounting_errors` and emit a bounded sanitized log line; they never
turn a produced artifact into a failed job. These tables are metadata-only and
must be included in backup/restore (§7).

Interpretation:

- `mode=off` means accounting is intentionally inactive. Empty or zero usage is
  expected and says nothing about report quality.
- In `approved` mode, a rising `fallback` count means guidance that the owner
  approved is not being applied. Check the fallback `reason`, the proposal's
  evaluation eligibility and the current pointer before touching the switch.
- `applied_rate` and `fallback_rate` summarize only approved-mode attempts.
  Observed/shadow rows are evidence of evaluation activity, not production use.
- Evaluation `blocked`/`failed`/`unavailable` and `calibration_failed` block
  promotion; they are not an invitation to activate anything manually.

Authentication failures do not disclose data: a missing/ambiguous company id is
`400`, a non-owner is `403`, and a legacy shared login or agent identity is
`401`/`403`. Disabling RBAC does not change these checks.

## 5. Backlog and bounded maintenance

Owner-only, company-scoped, read-only:

```http
POST /api/reporting/maintenance?company_id=<id>
Content-Type: application/json

{"limit": 25}
```

- `limit` defaults to 25 and is clamped to 100. An empty body selects the
  default; a negative limit or unknown field is `400`.
- The preview runs under a 3 s deadline and each query is `LIMIT`-bounded, so a
  large backlog cannot turn it into an unbounded scan.
- It returns pending proposals awaiting an owner decision and recent
  approved-mode fallback events, plus `read_only: true`, `truncated` and
  operator suggestions.
- **It changes nothing.** No proposal status, decision row, current pointer,
  usage row or learned content is written. Running it twice is safe and
  produces the same view (apart from `generated_at`).
- It cannot activate, approve, reject or roll back guidance. Those remain
  explicit owner actions on `/api/reporting/proposals/...`.

The owner review queue is the `backlog` section of the statistics route and the
pending items here. Revision history is the `recent_decisions` section and the
per-proposal history in `GET /api/reporting/proposals/{id}`.

## 6. Disable / emergency disable

1. Set `BLACKDRAGON_REPORT_LEARNING=off` (or unset it) in the service
   environment and restart if the environment cannot be changed live.
2. Confirm `GET /api/reporting/usage` reports `learning.mode: "off"`.
3. Confirm new generations produce baseline output. No usage rows should appear.
4. Leave `reporting_proposals`, `reporting_proposal_decisions`,
   `reporting_proposal_current` and `reporting_owners` in place. They are
   history, not an active switch: while mode is `off`, no renderer consumes
   them.
5. Do not delete tables or edit applied migrations to “disable” learning. The
   mode switch is the supported disable, and it is reversible.

The pointer remaining populated is expected. Re-enabling `approved` later is
still subject to the owner's approval and every eligibility check at read time.

## 7. Backup and restore

Back up the reporting-learning tables together; the proposal, decision, owner
and usage rows reference `companies` and each other.

```bash
DSN='postgres://user:pass@host:5432/blackdragon'
pg_dump "$DSN" --format=custom \
  --table=reporting_usage \
  --table=reporting_generation_manifests \
  --table=reporting_generation_metrics \
  --table=reporting_proposals \
  --table=reporting_proposal_decisions \
  --table=reporting_proposal_current \
  --table=reporting_owners \
  --table=reporting_asset_bundles \
  --table=reporting_asset_files \
  --table=reporting_proposal_bundles \
  --table=reporting_restore_state \
  --table=reporting_baseline_restore_decisions \
  --table=reporting_integrity_events \
  --table=reporting_evaluations \
  --table=reporting_evaluation_results \
  --table=reporting_evaluation_comparisons \
  --table=reporting_evaluation_runs \
  --file=reporting-learning.dump
```

Include the existing reporting-history tables your deployment uses
(`report_snapshots`, `report_decisions`, `report_feedback`,
`report_memory_items`, `report_memory_revisions`, `report_memory_sources`)
if the dump is intended to preserve the whole reporting-learning history. The
`companies` and `users` rows must exist before a data-only restore.

Restore into a database at the same schema version:

```bash
psql "$TARGET_DSN" -c 'SELECT max(version) FROM schema_migrations;'   # expect >= 49
pg_restore --data-only --no-owner \
  --table=reporting_usage \
  --table=reporting_generation_manifests \
  --table=reporting_generation_metrics \
  --table=reporting_proposals --table=reporting_proposal_decisions \
  --table=reporting_proposal_current --table=reporting_owners \
  --table=reporting_asset_bundles --table=reporting_asset_files \
  --table=reporting_proposal_bundles --table=reporting_restore_state \
  --table=reporting_baseline_restore_decisions --table=reporting_integrity_events \
  --table=reporting_evaluations --table=reporting_evaluation_results \
  --table=reporting_evaluation_comparisons --table=reporting_evaluation_runs \
  --dbname="$TARGET_DSN" reporting-learning.dump
```

After restore, verify:

```sql
SELECT count(*) FROM reporting_usage;
SELECT count(*), min(created_at) FROM reporting_usage;
SELECT count(*) FROM reporting_generation_manifests;
SELECT count(*) FROM reporting_generation_metrics;
SELECT count(*) FROM reporting_proposals WHERE status='pending';
SELECT company_id, proposal_id, proposal_digest FROM reporting_proposal_current;
SELECT count(*) FROM reporting_proposal_decisions;
SELECT count(*) FROM reporting_owners;
SELECT count(*) FROM reporting_asset_bundles;
SELECT count(*) FROM reporting_integrity_events;
```

- Keep the mode at `off` until the owner reviews the restored backlog and
  pointer.
- A restored pointer names an `approved` proposal; the proposal trigger and the
  pointer guard still apply on any later write. Do not edit restored rows to
  bypass them.
- Migrations are forward-only and checksum-verified. Do not restore an older
  `schema_migrations` table over a newer one; restore data into the same schema
  version instead.

## 8. Retention

Usage accounting is metadata-only and may be pruned on a schedule. A suggested
starting point is 180 days, subject to the deployment's policy; decision history
and proposal rows are audit records and should be retained longer.

Bounded, operator-run prune (run in small batches, outside peak hours):

```sql
WITH doomed AS (
  SELECT id FROM reporting_usage
  WHERE created_at < now() - interval '180 days'
  ORDER BY id
  LIMIT 10000
)
DELETE FROM reporting_usage u USING doomed d WHERE u.id = d.id;
```

Repeat until zero rows are deleted. Keep an archived copy first if the counts
are needed for a report. Deleting a company cascades its usage rows
automatically; no orphan rows with a NULL audience can exist.

`reporting_generation_metrics` is metadata-only and may use the same bounded
retention pattern; retained `reporting_generation_manifests` and the retained
asset bundles remain the reproducibility record, so apply any shorter manifest
retention only after the deployment's audit policy allows it. The usage/metric
UPDATE triggers remain in force during pruning.

Do not prune:

- `reporting_proposals` or `reporting_proposal_decisions` — activation and
  rollback history;
- `reporting_proposal_current` — the active pointer;
- `reporting_owners` — explicit owner grants;
- `reporting_asset_bundles`, `reporting_asset_files` and
  `reporting_proposal_bundles` still referenced by a proposal, restore state or
  parent chain — use `db.DeleteUnreferencedReportingAssetBundles` only;
- evaluation evidence and memory sources still referenced by an approval or
  rollback target. Their retention follows the Phase 2/3/5 policies.

## 9. Rollback procedures

### 9.1 Runtime rollback (recommended first response)

Set the mode to `off` and restart if needed. Generation returns to the
pre-learning baseline; no table changes are required. Keep all rows.

### 9.2 Guidance rollback

An owner restores the active revision's one-step rollback target:

```http
POST /api/reporting/proposals/<target-revision-id>/rollback?company_id=<id>
Content-Type: application/json

{"expected_current_id": <active-id>, "expected_current_digest": "<active-digest>", "reason": "..."}
```

The decision transaction rechecks the owner membership, the pointer, the target
digest, the persisted evaluation and the proposal's digest binding (including
its reviewed-asset digests). If any check fails, neither the pointer nor the
decision changes. The frozen asset bytes themselves are checked again at
generation time; if the current skill files have drifted, generation keeps the
baseline and records a fallback rather than rendering from stale reviewed
content. Use the proposal detail route to obtain the exact expected pointer and
rollback target; do not hand-edit `reporting_proposal_current`.

### 9.3 Migration rollback

`db/migrate.go` is forward-only: applied migrations are checksum-verified and
must not be edited. Migration 0046 is additive and does not change any existing
table. Its Down statements (`DROP TRIGGER`, `DROP FUNCTION`, `DROP TABLE`) are
recorded in the file and exercised only by the scratch-database test. Do not run
them against production: dropping `reporting_usage` discards monitoring history
and is not needed to disable learning.

### 9.4 Backup restore

Use §7. Restore whole reporting-learning tables into a matching schema version;
never partially restore a pointer without its proposal and decision rows.

## 10. Failure triage

| Symptom | Check |
|---|---|
| No usage rows | Mode is `off`; the task has no single approved company audience (helper skips); the report failed before an artifact was produced; or the best-effort write failed. Search the service log for `usage not recorded` and check `monitoring.accounting_errors`. |
| Accounting errors rise | Inspect the sanitized `reporting accounting failure: <stage>` log line and PostgreSQL availability/foreign keys for the manifest/metric/snapshot write; the delivered artifact is still valid. |
| Missing generation manifest | The generator was in `off` mode, the task had no single company audience, the artifact digest could not be read (`artifact_digest_failed` metric), or the manifest write failed (incrementing `monitoring.accounting_errors`). |
| Fallback surge | `usage.fallback_rate`, the fallback `reason` in maintenance, evaluation eligibility, and whether the current pointer names an approved revision. Do not raise a switch to “fix” it. |
| `applied` rows rejected | The helper bound an id/digest that is not an approved revision of that company. Check the pointer and proposal digest; do not rewrite history. |
| Maintenance `504` | Reduce `limit`; investigate database load. The preview is cancellable and reads only. |
| `401`/`403` on monitoring | The caller must be a verified named-user session with a `reporting_owners` row for that company; an owner without a session is `401`, and a non-owner is `403`. With RBAC enabled, `report:read` (GET) or `report:write` (POST) is also required, but an RBAC role never replaces the ownership check. |
| Restored stats look wrong | Confirm the dump included all reporting-learning tables and that `companies`/`users` were present before the data-only restore. |

## 11. Verification

```bash
go build ./...
go vet ./...
go test ./db ./server ./internal/reportlearning ./report ./verify ./knowledge
go test -race ./internal/reportlearning/...
```

Database-dependent tests skip cleanly when no test DSN is configured. With an
isolated PostgreSQL test database:

```bash
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db -run 'Reporting(Usage|Backlog)|RunReportingMaintenance' -count=1
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./server -run 'Reporting(Usage|Maintenance|Permission)|RecordReportingUsage' -count=1
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./server -run '^TestPhase8' -count=1
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db -run 'EvaluationRun|EvaluationHasNoActivationColumn' -count=1
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./server -run '^TestPhase9' -count=1
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db -run 'ReportingAsset|ReportingDecisionAudit' -count=1
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./server -run '^TestPhase10' -count=1
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db -run 'ReportingGenerationMetrics|ReportingQualityStats|ReportingGenerationMigration0049' -count=1
# Phase 11 migration rehearsal: fresh install, upgrade from 0042, and
# rollback/replay of every new migration 0043–0049.
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db -run 'TestReportingReleaseFreshAndUpgradeMigrations|TestReportingReleaseNewMigrationsRollbackAndReplay' -count=1 -v
# Phase 11 end-to-end and recovery rehearsals.
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./server -run '^TestPhase11' -count=1 -v
# Full suites use extended timeouts on a loaded host; a skipped required DB
# test leaves the release gate open.
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test -v -count=1 -timeout 60m ./db
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test -v -count=1 -timeout 120m ./server
go test -race ./internal/reportlearning/...
cd web && npm run lint && npm run test:auth && npm run test:i18n && npm run test:reporting && npm run build
```

Final clean verification rerun (2026-12-18, sequential, isolated PostgreSQL):
`go test -v -count=1 -timeout 110m ./db` **843 passed, 0 failed, 0 skipped**;
`go test -v -count=1 -timeout 120m ./server` **1644 passed, 0 failed, 31
skipped** (root-only privilege/isolation tests plus `TestLiveContextReview`; no
reporting or database-backed test skipped). An earlier host-load run hit
timeouts/flakes; see
[report-learning-release-readiness.md](report-learning-release-readiness.md)
§2.1 for the resolved items and test-harness stabilization.

## 12. Known scope limitations

- It does not add a scheduled retention or maintenance job. Retention pruning is
  the operator-run SQL in §8, and maintenance is the on-demand read-only preview
  in §5.
- It does not apply every declarative proposal kind. Only the reviewed locale
  skeleton JSON files described in §2 are consumed by the renderer; approved
  proposals targeting prompts, guidance or other declarative buckets fall back
  to the baseline at generation time.
- Owner review, decisions, owner administration and evaluation runs are exposed
  through both the JSON routes in §1.1, §1.2, §4, §5 and §9 and the
  company-scoped web dashboard at `/function/reporting` (§1.4). The dashboard
  never loads data for "All companies"; a company selection is required.
- It does not yet render every declarative change for evaluation: the Phase 8
  evaluation workflow applies the draft's text `before`/`after` substitutions
  to the held-out reports. Approved generation consumes retained skeleton
  presentation assets; unsupported rendering targets still use the baseline.
- A baseline-restore generation has no proposal id, so it does not append an
  `applied` usage row; its generation manifest and metric event are still
  recorded in Phase 10 accounting.
- It does not run maintenance automatically, persist maintenance output, or let
  maintenance change state.
- It does not activate, approve or roll back guidance without an owner decision.


## 13. Release rehearsal and recovery evidence (Phase 11)

The Phase 11 rehearsal was run on 2026-12-17 against disposable PostgreSQL 16
databases on `127.0.0.1:55432` (Dockerized `postgres` container), with the
final clean regression rerun on 2026-12-18. No production
database, live target or operational task was used. The detailed gate record
and owner sign-off block live in
[report-learning-release-readiness.md](report-learning-release-readiness.md).

### 13.1 Migration rehearsal

- **Fresh installation:** `Open()` on a new scratch database applied the full
  embedded chain (0001–0049) and recorded migrations 0043–0049 with matching
  SHA-256 checksums.
- **Upgrade from the committed schema:** a scratch database was opened through
  `0042_reporting_evaluations.sql`, seeded with a company and evaluation, then
  reopened with full `Open()`. Migrations 0043–0049 applied while the existing
  rows remained intact.
- **Rollback/replay:** for every migration 0043–0049, the test opened a clone of
  the 0042 schema, applied the new migration(s), executed every commented Down
  statement, verified the created tables/columns/functions/triggers were gone,
  deleted the `schema_migrations` row, and reopened the runner to verify replay
  restored the objects and checksum.

Commands:

```bash
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db -run 'TestReportingReleaseFreshAndUpgradeMigrations|TestReportingReleaseNewMigrationsRollbackAndReplay' -count=1 -v
```

Observed result: both tests passed (fresh/upgrade 121.0s; rollback/replay
121.8s; subtests 0043–0049 all PASS). No database test was skipped.

### 13.2 Backup/restore rehearsal

The real `pg_dump`/`pg_restore` path was exercised with a custom-format dump
from the Docker PostgreSQL 16 service into a separate isolated database:

```bash
# Inside the build host (PostgreSQL container reddragon-pg, port 55432).
SRC=blackdragon_p11_dump_src_<stamp>
DST=blackdragon_p11_dump_dst_<stamp>
docker exec -e PGPASSWORD=artex reddragon-pg psql -h 127.0.0.1 -U artex -d postgres -v ON_ERROR_STOP=1 -Atc "CREATE DATABASE \"$SRC\""
# Populate a synthetic company with a retained baseline bundle, usage row,
# generation manifest + metric and decision history (fixture program).
docker exec -e PGPASSWORD=artex reddragon-pg pg_dump -h 127.0.0.1 -U artex -d "$SRC" --format=custom --no-owner > /tmp/phase11-reporting-<stamp>.dump
docker exec -e PGPASSWORD=artex reddragon-pg psql -h 127.0.0.1 -U artex -d postgres -v ON_ERROR_STOP=1 -Atc "CREATE DATABASE \"$DST\""
docker exec -i -e PGPASSWORD=artex reddragon-pg pg_restore -h 127.0.0.1 -U artex -d "$DST" --no-owner --exit-on-error < /tmp/phase11-reporting-<stamp>.dump
# Open DST with db.Open and verify the bundle manifest/files, decisions, usage,
# generation manifests and metric aggregates through the store APIs.
```

Observed evidence: custom dump size 416,802 bytes; restore emitted no errors;
verification reported `bundle=1 files=1 manifest_digest=5e385e27…497d
decisions=1 usage=1 manifests=1 metrics=1` and `pg_dump/pg_restore rehearsal
PASS`. The dump was removed and both scratch databases dropped after the
rehearsal.

The automated server rehearsal
`TestPhase11RecoveryBackupRestoreAndEmergencyDisable` additionally snapshots a
fully populated reporting database with `CREATE DATABASE … TEMPLATE`, verifies
that retained baseline/revision bundles, asset bytes, proposal/decision
history, usage, manifests, metrics and the current pointer survived, confirms
an approved generation after restore still renders the retained A document,
then sets `BLACKDRAGON_REPORT_LEARNING=off`, verifies the next generation uses
baseline inputs (`Baseline Intro`), writes no usage row, and leaves history and
the pointer unchanged. Result: **PASS**.

### 13.3 Emergency disable rehearsal

1. Set `BLACKDRAGON_REPORT_LEARNING=off` (or unset it) and reload/restart the
   service.
2. Confirm `GET /api/reporting/usage` reports `learning.mode: "off"`.
3. Confirm the next generation uses baseline/local inputs, with no applied
   proposal digest or asset bundle digest in its snapshot bundle and no new
   `reporting_usage` row.
4. Do not delete tables or rows. The current pointer and decision history stay
   in place but are not consumed while mode is `off`.

The automated rehearsal above exercised steps 1–3 against the restored
database. Remaining limitations are those listed in §12, particularly the
skeleton-JSON presentation scope, no scheduled maintenance/retention job, and
the absence of an applied usage row for baseline-only restores. The final
release decision still requires the human owner sign-off recorded in
[report-learning-release-readiness.md](report-learning-release-readiness.md).
