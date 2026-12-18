# Reporting learning completion plan

**Proposed phases 8–11 · 17 December 2026**
Companion to the [original plan](hermes-inspired-self-improvement-plan.md#14-phased-implementation-plan), [operations runbook](report-learning-operations.md) and [release readiness record](report-learning-release-readiness.md). Baseline is the local working tree on top of `f9bc55d`, including uncommitted phases 5–11. Phases 8–11 items are implemented and rehearsed in the working tree; human owner sign-off remains required before any pilot (see the readiness record).

**Release objective** — A named company owner can sign in, evaluate a frozen reporting change, review the evidence, approve it, see its effect on a report and restore a previous version. The entire exercise must work without manual SQL, handcrafted tokens or custom Go programs.

Keep `BLACKDRAGON_REPORT_LEARNING=off` by default. Use isolated PostgreSQL and synthetic reports for verification. Preserve existing report eligibility, operational agents, tool permissions, shared-login behavior for existing routes, and the Python submission-review contract. Limit adoption to the existing DOCX and Markdown presentation scope. SARIF stays independent. Use additive migrations and existing dependencies.

## Delivery order

| Priority | Work | Can start | Required before |
|---|---|---|---|
| P0 · Phase 8 | Named owners and evaluation entry point | Start 8A and 8B together | Real owner workflow |
| P0 · Phase 9 | Reviewed assets, approval integrity and recovery | Design the artifact format with 8B | Any approved-mode pilot |
| P1 · Phase 10 | Owner dashboard and durable measurements | Start metric storage and UI fixtures once 8B defines IDs | Release verification |
| P0 release gate · Phase 11 | Rehearsal, isolation and rollback tests | Write tests alongside each phase | Production adoption |

**First milestone** — Sign in as a named owner, submit a synthetic change, obtain a persisted evaluation ID, then open the resulting pending proposal through the API. Confirm that the current pointer and delivered report remain unchanged. Stop rollout at this point if a test requires a synthetic login token or directly seeded evaluation rows.

## Phase 8 — Make the workflow reachable

### 8A · Identity and access — server and web authentication

See [login](../server/auth.go#L664), [login page](../web/src/app/%28auth%29/login/page.tsx#L20), [owner check](../server/reporting_owner.go#L144), [membership](../db/reporting_owners.go#L100), [RBAC](../server/rbac_enforce.go#L156).

- [x] Add named-account sign-in using the existing user store and session protections. Issue the identity and password-version claims consumed by the owner check. Preserve revocation, expiry, rate limiting and existing shared login.
- [x] Provide an audited administrator workflow to grant, list and revoke company ownership. Document how a deployment administrator provisions the first named owner. Prevent self-grants through proposal routes. Keep report read/write permission checks when RBAC is enabled.
- [x] Record denied decisions at both middleware and handler boundaries, once per request. Store action, scoped IDs, outcome and reason code. Exclude tokens, report text and credentials.

**Acceptance** — Test the real login and routed HTTP stack. A named owner with the required permissions succeeds only for their company. Missing permission, wrong company, shared login, agent identity, disabled user and revoked membership all deny access. Repeat ownership checks with RBAC disabled. A denied decision leaves one audit event and no pointer change.

### 8B · Evaluation workflow — reporting service

See [canonical content](../internal/reportlearning/proposal.go#L603), [evidence bridge](../internal/reportlearning/evaluation/evidence.go#L157), [paired comparison](../internal/reportlearning/evaluation/comparison.go#L129), [proposal creation](../server/reporting_approvals.go#L93).

- [x] Add a company-scoped owner API for starting an evaluation and retrieving its status and results. Use a draft that needs no evaluation ID. Freeze its canonical bytes, reviewed asset manifest, rubric hash, corpus digest, reviewer identity and comparison controls before scoring.
- [x] Run calibration and all 100 held-out cases through an independent reviewer. Derive observations from the actual candidate run. Keep expected answers inaccessible to candidates and reviewers. Reject client-supplied pass flags, reviewer identities and scores.
- [x] Record the improvement target and acceptable variation before the run. Use a common evaluation input ID for pairing and separate output digests for baseline and candidate. Preserve existing mismatch rejection until explicit pairing fields and regression tests are in place.
- [x] Persist evidence and comparison results, including failed attempts. Return a stable run ID for retries. Allow proposal creation only for matching, complete evidence. Editing the draft invalidates the previous result.

**Acceptance** — Run the first milestone through HTTP with a deterministic test reviewer. Assert the exact corpus distribution, complete denominators and one evaluation per idempotency key. Reject self-review, missing criteria, unavailable reviewers, failed calibration, incomplete writes and changed inputs. Two different outputs for the same controlled pair remain distinguishable.

## Phase 9 — Make approvals reproducible

See [eligibility](../db/reporting_evaluation_evidence.go#L403), [verification](../server/reporting_approvals.go#L121), [atomic decisions](../db/reporting_proposals.go#L649), [generation](../server/reporting_generation.go#L135), [renderer](../report/presentation.go#L98).

- [x] Retain immutable reviewed asset bytes, including the original baseline, or a verifiable release artifact. Bind company, parent, Git revision, review evidence, asset hashes, locale, format and evaluator inputs in a manifest. Resolve Git review from a trusted release process. Reject unverified client assertions.
- [x] Recheck active ownership, current rubric hash, source validity, improvement evidence and manifest integrity inside the decision transaction. Verify eligibility again at generation. Require new evaluation after rubric or content drift.
- [x] Restore only an eligible retained target using expected-current ID and digest. Update the pointer and append the decision atomically. Never overwrite local files. Missing or corrupted retained content must block rollback and produce an integrity event.
- [x] Preserve default-off local customization. Unexpected drift during ordinary generation must fall back safely and be recorded. An explicit rollback uses the verified retained version. Protect referenced artifacts from retention cleanup.

**Acceptance** — Approve A then B, change local assets, restore A and compare the restored input manifest and deterministic rendered sections with A. Also restore the initial baseline. Test corrupted content, withdrawn feedback, changed rubric, cross-company references, concurrent approvals and injected audit-write failure. A stale decision never overwrites a newer one.

## Phase 10 — Give owners visibility

### 10A · Review dashboard — web

See [reports page](../web/src/app/%28main%29/function/reports/page.tsx#L16), [feedback form](../web/src/components/report-feedback-form.tsx#L34), [usage routes](../server/reporting_usage.go#L53).

- [x] Add company-scoped draft, evaluation progress, review queue and detail screens. Show before/after text, rationale, formats, locales, feedback lineage, gate reasons, paired results, Git review, current revision and exact rollback target.
- [x] Require an explicit decision with a reason and expected pointer. On stale state, reload and require fresh review. Include keyboard operation, accessible errors, empty states and a read-only history view. Clear cached company data when switching scope.

**Acceptance** — An owner completes the workflow in a browser. Two open sessions cannot silently overwrite each other. Denied users cannot retrieve data by directly opening a URL. The UI distinguishes pending, failed, unavailable and approved states.

### 10B · Metrics and manifests — database and server

See [comparison persistence](../internal/reportlearning/evaluation/comparison.go#L304), [usage statistics](../db/reporting_usage.go#L248), [output digest](../report/bundle.go#L51), [snapshot writes](../db/report_snapshots.go#L30), [artifact completion](../server/report.go#L171).

- [x] Persist latency, tokens, cost, rendering errors, first-run failures, retries, fallback counts, persistence failures, unavailable controls and snapshot integrity. Keep unavailable values distinct from zero. Count failed builds separately from delivered artifacts.
- [x] Compute SHA-256 over the final artifact bytes before recording the generation manifest. Retain one historical record per generation, even when inputs repeat. Surface failed accounting through an independent error counter or sanitized log.
- [x] Expose company-scoped quality trends, denominators, reliability, backlog and revision history. Use the existing bounded, read-only maintenance preview. Keep raw content and identifiers out of aggregate metrics.

**Acceptance** — Round-trip every metric through PostgreSQL, API and UI. Verify two generations with identical inputs retain separate records, the digest matches the downloaded file, and a successful retry preserves the first failure. Compare known synthetic counts with dashboard totals and verify empty denominators show unavailable.

## Phase 11 — Prove readiness

- [x] **Regression.** Run `go build ./...`, `go vet ./...`, the report, reporting-learning, database, server, knowledge and verification suites, and `go test -race ./internal/reportlearning/...`. Run web lint, build, auth and localization tests using [existing scripts](../web/package.json#L5). *(Run recorded in the [readiness record](report-learning-release-readiness.md); final clean rerun 18 Dec: `db` 843 passed, `server` 1644 passed with 31 expected skips; earlier host-load timeouts/flakes were resolved and two claim-liveness test-harness races stabilized test-only.)*
- [x] **Database.** Set `BLACKDRAGON_PG_DSN` to a disposable PostgreSQL instance. Test fresh installation, upgrade from the current schema, rollback and replay of each new migration. Record skips separately. A skipped required database test leaves the gate open. *(0043–0049 fresh/upgrade/down/replay PASS; no database test skipped.)*
- [x] **End to end.** Start with two companies and synthetic feedback. Exercise named login → evaluation → pending review → approval → shadow → approved generation → rollback → off. Verify isolation, owner revocation, stale decisions, artifact drift, recorded denials and unchanged SARIF and finding eligibility. *(Phase 11 HTTP rehearsal PASS.)*
- [x] **Recovery.** Restore a backup into an isolated database, verify retained assets and history, then rehearse emergency disable. Confirm the next generation uses baseline inputs. Update the runbook with the actual commands, recovery evidence and remaining limitations. *(Template-clone recovery test and real pg_dump/pg_restore rehearsal PASS; documented in operations §13.)*
- [ ] **Release decision.** Record test results, migration versions, reviewed revision, unresolved findings and owner sign-off. Require all mandatory checks to pass, zero unresolved integrity or access failures and a successful recovery rehearsal. A pilot starts in shadow mode for one company. Approved mode requires a separate explicit owner decision. Revert to off on any isolation or integrity failure. *(Readiness record prepared with results, migration checksums, reviewed revision, unresolved findings and pilot rules; **human owner sign-off is still pending** and no pilot/approved mode is authorized.)*

**Proposed defaults for implementation** — Use the existing web and server stack, an API-first evaluation flow and a company-scoped pilot. Select the artifact storage backend and retention period before Phase 9 implementation. Set quality thresholds and fallback limits before collecting pilot results. These choices remain open for owner review.
