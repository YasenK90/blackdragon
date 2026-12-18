# Reporting-learning release readiness (Phase 11)

**Date:** 2026-12-17 (final clean regression rerun 2026-12-18)  
**Reviewed revision:** `f9bc55def2d9e7c29f2371d00b8f41e4cdd0aa1b` plus the
uncommitted reporting-learning working tree (Phases 5–11; no commit or release
tag was created).  
**Scope:** reporting-only learning on DOCX/Markdown presentation assets. SARIF,
finding eligibility, operational agents, tools and authorization behavior are
unchanged.  
**Gate status:** Technical rehearsal complete. **Human owner sign-off is
pending** — this document does not self-approve a pilot or approved-mode
rollout.

## 1. Safety invariants verified

- `BLACKDRAGON_REPORT_LEARNING` defaults to `off`; unknown values resolve to
  `off`; off mode writes no snapshot, usage, manifest or metric row.
- Owners require an explicit named human session (`uid` + `pwd` + active
  `user_sessions` row) and an explicit company `reporting_owners` row. RBAC is
  not a substitute for ownership; revocation and account/session controls take
  effect on the next request. Legacy shared-login tokens and agent identities
  remain denied on owner routes.
- Every owner decision rechecks the live owner, expected-current pointer and
  digest, proposal/asset integrity, evaluation/source eligibility and
  improvement evidence inside the decision transaction. Stale decisions return
  `409` and write neither pointer nor history.
- The isolated PostgreSQL instance used for all database rehearsal was a
  disposable Dockerized PostgreSQL 16 service on `127.0.0.1:55432`. Synthetic
  companies, feedback, evaluations and report inputs were used; no live target
  or operational task was touched.
- No commits, pushes, live-target actions or production changes were made.

## 2. Regression gate evidence

Commands were run on the reviewed working tree with
`BLACKDRAGON_PG_DSN=postgres://artex:artex@127.0.0.1:55432/postgres`.

| Check | Command | Result |
|---|---|---|
| Go build | `go build ./...` | **PASS** |
| Go vet | `go vet ./...` | **PASS** |
| Report suite | `go test -v -count=1 ./report` | **54 PASS, 0 FAIL, 1 skipped** — `TestGenerateDocxEndToEnd` skipped: host `python3` has no `python-docx` module (existing optional runtime dependency). All deterministic Markdown/DOCX skeleton/presentation/exit-gate tests passed. |
| Reporting-learning | `go test -v -count=1 ./internal/reportlearning/...` | **156 PASS, 0 FAIL, 0 skipped** |
| Reporting-learning race | `go test -race -v -count=1 ./internal/reportlearning/...` | **156 PASS, 0 FAIL, 0 skipped** |
| Knowledge | `go test -v -count=1 ./knowledge` | **9 PASS, 0 FAIL, 0 skipped** |
| Verification | `go test -v -count=1 ./verify` | **27 PASS, 0 FAIL, 0 skipped** |
| Database | `go test -v -count=1 -timeout 110m ./db` | **843 passed, 0 failed, 0 skipped** (final clean rerun; an earlier full run hit the 60m timeout under host load, see §2.1). No PostgreSQL-required test skipped. |
| Server | `go test -v -count=1 -timeout 120m ./server` | **1644 passed, 0 failed, 31 skipped** (final clean rerun after stabilizing two pre-existing claim-liveness test-harness races; skips are the same root-only/external tests). No reporting or database-backed test skipped. |
| Phase 11 rehearsals | `go test ./server -run '^TestPhase11' -count=1 -v` | **2 PASS, 0 FAIL, 0 skipped** (`TestPhase11EndToEndReleaseRehearsal`, `TestPhase11RecoveryBackupRestoreAndEmergencyDisable`). |
| Web lint | `cd web && npm run lint` | **PASS (exit 0)** — 0 errors, 165 existing warnings (style/nursery; no failing diagnostics). Fixed one pre-existing `noFloatingPromises` lint error in `web/src/app/(main)/system/rbac/page.tsx` by explicitly marking the async IIFE `void`. |
| Web TypeScript | `cd web && ./node_modules/.bin/tsc --noEmit` | **PASS** |
| Web auth tests | `cd web && npm run test:auth` | **40 PASS, 0 FAIL** |
| Web localization tests | `cd web && npm run test:i18n` | **11 PASS, 0 FAIL** |
| Web reporting tests | `cd web && npm run test:reporting` | **4 PASS, 0 FAIL** |
| Web static build | `cd web && npm run build` | **PASS (exit 0)**; all 41 static pages generated including `/function/reporting` and `/function/reporting/detail`. |

### 2.1 Failures found and resolved during the regression pass

All failures below were outside the reporting-learning subsystem; none left an
integrity or access failure unresolved.

1. **Migration-isolation test failures (test setup only).**
   `TestEvaluationEvidenceMigration0043` and
   `TestReportingProposalMigration0044UpAndDown` opened the full migration
   chain, then attempted the historical 0043/0044 Down statements while later
   migrations (0047 run FKs and 0048 proposal-bundle FK) were present. They were
   changed to migrate only through the migration under test
   (`openWithMigrations(..., reportingMigrationsThrough(...))`), matching the
   pattern already used by other migration tests. Both tests were rerun and
   **PASS**.
2. **`TestUsersMigrationUpgradeKeepsPasswordInSetting` (test setup only).**
   The test dropped `users` after a full migration, which is blocked by
   incremental foreign keys (including `reporting_owners.user_id`). It now
   starts from the pre-0029 schema (`0028_proxy_pool.sql`) and upgrades through
   `Open()`, which is the scenario the test is meant to cover; its expected
   username also accounts for the later 0037 rebrand on full-chain replay.
   Rerun: **PASS**.
3. **SSE through `Server.Handler` (`TestSideHTTPBusyIsolationClearAndReconnect`).**
   The request/metrics `statusRecorder` did not implement `http.Flusher`, so
   SSE endpoints returned 500 through the full middleware stack. Added `Flush`
   and `Unwrap` in `server/httpmetrics.go`; the test rerun **PASS**.
4. **Timing-sensitive operational tests under concurrent load.**
   The first full server run under concurrent load failed
   `TestClaimHeartbeatRenewsThenCancelsOnTakeover`,
   `TestRetestSandboxSharesWorkspaceAndApprovedScope`,
   `TestEnginePauseKillSwitchKillsProcessTrees` (and its `curl_pipe_bash`
   subtest), and `TestClaimLostEndsGateWait`. The first clean server rerun then
   failed `TestClaimLostEndsGateWait` (and its isolated repeat failed/livelocked)
   with `could not take the claim over: reclaimed=0`; the second clean rerun
   failed `TestEnginePauseAndDeleteKillOnlyTheirTask/pause` once under host
   memory/IO pressure, after that test passed 10/10 isolated iterations.
   Resolution:
   - `TestClaimHeartbeatRenewsThenCancelsOnTakeover` and
     `TestClaimLostEndsGateWait` raced a 20ms heartbeat against the
     expiry/reset takeover: on a slow database the heartbeat could renew the
     claim between the two statements every time. The test harness now stops
     the heartbeat during the takeover and restarts it with the stale token
     afterward so it observes the lost claim and cancels the run
     (`server/claim_heartbeat_test.go`, `server/target_gate_flag_test.go`). Both
     tests passed **10/10** (five iterations each) and passed in the final full
     server run. No production code change was needed.
   - `TestEnginePauseAndDeleteKillOnlyTheirTask/pause` passed **10/10** isolated
     runs and the final full server run; no code change was made.
   - The other timing-sensitive tests above passed in the final full server run.

Final clean verification rerun (2026-12-18, sequential, no concurrent builds):

| Suite | Result |
|---|---|
| `go test -v -count=1 -timeout 110m ./db` | **843 passed, 0 failed, 0 skipped** |
| `go test -v -count=1 -timeout 120m ./server` | **1644 passed, 0 failed, 31 skipped** (root-only/external skips; no reporting or database-backed skip) |

Earlier in the regression pass the full database suite hit the 60-minute host
timeout after **789 PASS lines**; the two migration-isolation setup failures
were fixed (above), the remaining top-level tests passed in a targeted batch,
and the final complete rerun above passed cleanly. No test requiring PostgreSQL
was skipped in either run.

Skipped tests recorded separately:

- **Report (1):** `TestGenerateDocxEndToEnd` — `python-docx` not installed in
  the host Python. This is an optional subprocess renderer dependency, not a
  database test.
- **Server (31):** root-only privilege/isolation/exec tests (run as non-root in
  this environment) plus `TestLiveContextReview` (requires its external
  context). No reporting or database-backed test was skipped.
- **Database:** 0 skipped.

## 3. Database migration gate

New additive migrations (committed baseline schema is 0042):

| Version | Migration | SHA-256 |
|---|---|---|
| 0043 | `0043_reporting_evaluation_evidence.sql` | `3a62bdb8a1bafe9e3765756a75f56bb86baefb6b3882eb675c9f5de760d81d03` |
| 0044 | `0044_reporting_proposals.sql` | `7a99ddfa2d1333d299c2858591476dd648d861a963321ffcfd8744ff33429156` |
| 0045 | `0045_reporting_owners.sql` | `e49febb87f4b104d04457ad776bb200ac6dc7822b78ac83ae3e797bc0825ed53` |
| 0046 | `0046_reporting_usage.sql` | `aeac884b7c84c3229a4c04e41850ad379e6fe38e87e26048515cbe2f56678308` |
| 0047 | `0047_reporting_evaluation_runs.sql` | `461b144c9ec8f898fe0960eeb10435945613992b329d35bcb93f90e2e4f9ef2e` |
| 0048 | `0048_reporting_asset_bundles.sql` | `28dd3f570b7ef90b8a4cce6d1f18d4c32e605e8ec1bc9d04c2c1fd9e03b123ce` |
| 0049 | `0049_reporting_generation_metrics.sql` | `de7facbac5cee349227bf109d87abb6af24c3294acfbcf8486f0c635d35ddf6a` |

Commands and results:

```bash
BLACKDRAGON_PG_DSN='postgres://artex:artex@127.0.0.1:55432/postgres' \
  go test ./db -run 'TestReportingReleaseFreshAndUpgradeMigrations|TestReportingReleaseNewMigrationsRollbackAndReplay' -count=1 -v
```

- **Fresh installation:** PASS (all embedded migrations 0001–0049 applied;
  new tables/columns/functions/triggers present; checksums recorded).
- **Upgrade from current schema 0042:** PASS (seeded 0042 company and
  evaluation preserved across upgrade).
- **Rollback and replay of each new migration 0043–0049:** PASS (each Down
  statement executed; objects removed; migration row deleted and runner
  reopened; objects restored and checksum matches).
- No migration test skipped. See
  [report-learning-operations.md](report-learning-operations.md) §13 for the
  exact rehearsal notes.

## 4. End-to-end gate

`TestPhase11EndToEndReleaseRehearsal` (see
[server/reporting_phase11_test.go](../server/reporting_phase11_test.go)) ran
through the routed HTTP handler with two companies, synthetic feedback and the
deterministic reviewer:

- named owner login for company A and B;
- draft evaluation → scored run → pending proposal creation with pointer
  unchanged;
- cross-company detail/decision denial (403), recorded once in audit, with no
  pointer change;
- approval → shadow generation (baseline deliverable, `shadow` usage) →
  approved generation (retained A revision, `applied` usage);
- stale approval for B using baseline expectation → `409`, pointer/decision
  history unchanged, `stale_pointer` denial recorded;
- artifact drift → safe fallback, `local_asset_drift` usage and integrity event;
- approve B with exact A pointer → rollback B→A → restored A render matches
  original approved A output;
- emergency `off` → baseline inputs, no applied digest, no new usage, history
  and pointer intact, company B unfiltered;
- owner revocation → next router request and decision denied, history/pointer
  unchanged;
- SARIF bytes for fixed findings unchanged and finding eligibility gate
  unchanged (eligible passes, unproven-confirmed and provisional blocked).

Result: **PASS**.

## 5. Recovery gate

- `TestPhase11RecoveryBackupRestoreAndEmergencyDisable`: opens a populated
  source database, snapshots it into an isolated database with
  `CREATE DATABASE … TEMPLATE`, verifies retained baseline/revision asset
  bundles and bytes, proposal/decision history, usage, generation manifest,
  metric and current pointer against source counts/digests, confirms approved
  generation on the restored database renders the retained A document, then
  sets mode to `off`, confirms baseline rendering, no new usage and unchanged
  history. Result: **PASS**.
- Actual `pg_dump`/`pg_restore`: custom-format dump via the Docker PostgreSQL 16
  service restored into a separate isolated database. Verification: dump
  416,802 bytes; restored baseline bundle `bundle=1 files=1
  manifest_digest=5e385e27…497d`, `decisions=1 usage=1 manifests=1 metrics=1`;
  `pg_dump/pg_restore rehearsal PASS`. Scratch databases and dump were removed.
- Emergency disable procedure and commands are documented in
  [report-learning-operations.md](report-learning-operations.md) §6 and §13.3.

## 6. Unresolved findings and limitations

1. **Owner sign-off is not yet given.** The technical rehearsal cannot approve
   a pilot or approved-mode rollout; the sign-off block below must be completed
   by the company owner/operator.
2. **The reviewed tree is uncommitted.** Phase 5–11 changes remain in the
   working tree on top of `f9bc55d`; no commit/tag was created per no-commit
   instruction. A release tag/review must pin the exact commit before production.
3. **Existing non-reporting test debt/friction:** some timing-sensitive
   process/DB tests can flake under host memory/IO pressure; two claim-liveness
   test-harness races were stabilized test-only during the final pass. The
   isolated DOCX end-to-end test was skipped because host Python lacks
   `python-docx`; root-only server tests skip as non-root. Final clean `db` and
   `server` runs passed with no reporting or database test skipped; no
   reporting integrity or access failure remains.
4. **Reporting scope limitations (same as §12 of the runbook):** only reviewed
   locale skeleton JSON presentation assets are consumed; unsupported
   declarative targets fall back to baseline; evaluation derives candidate
   outputs by applying text changes to held-out reports; baseline-only restores
   have no `applied` usage row (their manifest/metric is still recorded); no
   scheduled retention/maintenance job; SARIF is independent by design.
5. **Owner pilot defaults remain open:** choose the pilot company, quality
   thresholds/fallback limits and retention schedule before collecting pilot
   results. Start in **shadow** mode for one company; approved mode requires a
   separate explicit owner decision; revert to `off` on any isolation or
   integrity failure.

## 7. Owner sign-off (required before pilot)

- [ ] Shadow-mode pilot approved for one company: `company_id = ________`
- [ ] Approved mode explicitly approved (separate decision, after shadow review)
- [ ] Owner name / accountable role: ______________________________
- [ ] Review date / expiry: ______________________________
- [ ] Approval record reference (ticket/audit): ______________________________
- [ ] Conditions / thresholds (fallback limit, verification cadence, rollback trigger): ______________________________
- Notes:
  ____________________________________________________________________________

**Pilot operating rule:** begin with
`BLACKDRAGON_REPORT_LEARNING=shadow` for the named company only; switch to
`approved` only via the completed separate sign-off above; switch to `off`
immediately on any isolation, authorization or integrity failure and preserve
all history rows.
