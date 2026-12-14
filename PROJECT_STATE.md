# BlackDragon — Project State

_Generated 2026-12-12. This file is a point-in-time snapshot of the repository, the program of
work completed across this series of sessions, and what remains._

---

## 1. What BlackDragon is

BlackDragon is a merged AI autonomous penetration-testing platform at
`/home/ashenf4ll/Documents/Projects/BlackDragon/blackdragon`. It combines the orchestration of
the former **Artex** engine with the bug-bounty/scope model of **RedDragon**, keeping a
Next.js operator UI and a Go backend.

- **Language/runtime:** Go 1.26.11 (`module github.com/blackdragon/blackdragon`), PostgreSQL 16,
  Next.js 16 + TypeScript (Turbopack) frontend.
- **Size:** ~281k lines of Go across ~40 packages, ~70k lines of web (tsx/ts).
- **Tests:** 712 test files; 36 SQL migrations (`db/migrations/0001..0036`).
- **Repo state:** branch `main`, **101 commits**, working tree clean.
- **Deployment:** docker-compose stack — `postgres`, `artex` (server), `artex-runner`,
  `artex-worker`, `artex-egress-proxy` (plus bench/egress/sandbox/ghidra/observability overlays).

### Architecture at a glance

| Package | Role |
|---|---|
| `cmd/artex` | server entrypoint (flags: `-addr`, `-data`, `-proxy`, `-dev-insecure-no-isolation`) |
| `server/` | HTTP API, task orchestration, LLM wiring, verify/supervisor wiring |
| `agent/` | planner/worker/main-agent loop, tools, progress + stall detection |
| `db/` | Postgres stores, migrations, credential sealing (`secrets.go`), scope, proxy pool |
| `llmpool/` | credential-pool expansion, routing strategies, per-key health breakers |
| `verify/` | verification wedge: ordered gates (CapabilityFloor → ScoreGate → ReviewerGate) |
| `review/` | concrete model-backed reviewer |
| `internal/supervisor/` | recovery-case state machine |
| `internal/programimport/` | bug-bounty program scope ingestion |
| `intercept/` | target gate (asset rules, exclusions), interception |
| `db/egress_mode.go`, `egress/`, `egress-guard/` | egress modes + WireGuard deployment |
| `web/` | Next.js operator UI (static export → embedded via `-tags embedui`) |

---

## 2. Program of work completed (this series)

Work proceeded in phases (0–7) plus deferred items A–G, then a multi-model/proxy/VPN feature
set, the program-import integration, and a UI pass. Highlights, by theme:

### 2.1 Revalidation + planning
- Revalidated every claim in `docs/comparison/` against source trees (fixed ~15 errors: licenses,
  counts, file:line refs; added a Revalidation section).
- Authored the 8-phase BlackDragon program plan and 7 deferred-item plans
  (`docs/superpowers/plans/2026-12-08..12-11-*.md`), executed one at a time.

### 2.2 Verification wedge — from dead code to live (the biggest fix)
`verify.Chain` (CapabilityFloor → ScoreGate → ReviewerGate) existed but had **zero production
callers**. Wired it live via an `ObserveFinding` seam:
- `agent/tools.go` `addFinding()` calls `ObserveFinding(...)`.
- `server/verify_wedge.go` `buildVerifyChain` + `wireVerificationWedge`; `verify.Chain.EvaluateObservation`.
- `review/model_reviewer.go` — the previously missing concrete model-backed reviewer
  (`parseVerdict` fails closed on garbage/error).
- Exit gate now treats only `confirmed/resolved/fixed` as confirmed (was a denylist that passed
  default `pending`).

### 2.3 Supervisor — stalls actually escalate
`ObserveStall` seam was never set. Wired `server/supervisor_sink.go`: each stall-evidence string
maps to a recovery case, repeats escalate to Blocked via `RepairFailed`.

### 2.4 Multi-model routing + credential pools
- **`llm_profile_keys`** table (migration 0033): N encrypted API keys per profile.
  - Credential-pool AAD bug fixed: a SQL `INSERT..SELECT` copied keys under the wrong column's
    AAD → "authentication failed". Now lazily synthesized in Go (`db/llm_profile_keys.go`).
- **Routing strategies** (migration 0034 `strategy`): `sequential | round-robin | weighted |
  least-used | cost-aware`, pure `llmpool.Choose`, each respecting context window.
- **Per-key health breakers**: `llmpool.Registry` keyed by `Member.healthKey()` (KeyID, not
  profile ID) — previously one breaker was shared across a profile's keys, defeating the pool.
- **API + UI**: `server/llm_profile_keys_api.go` endpoints (`GET/POST/DELETE .../keys`,
  `POST .../strategy`); web `ProfileKeysPanel` in the LLM profile sheet; typed client.

### 2.5 Proxy + VPN egress
- **Per-task sticky proxy** (`db.PickProxy`): one egress IP per task, dead/disabled excluded.
- **`server/task_proxy.go`** `taskProxyAddr(taskID)`: prefers the task's pool proxy when traffic
  capture is OFF; returns the recording MITM when capture is ON (never bypass capture).
- Wired into **custom HTTP tools**, **Bash env**, and **WebFetch** (`agentsForTask` `SetProxy`).
- **`db/egress_mode.go`**: `direct | proxy | vpn` + validator; `docs/egress-vpn.md` documents the
  WireGuard sidecar deployment (a separate compose file — it needs the same network namespace).

### 2.6 Program import (bug-bounty scope ingestion)
The tweet's "3,636 program records" idea, built on the existing model (**a program IS a company
with scope** — no parallel store):
- `internal/programimport/program.go`: pure `Normalize` — classifies cidr/url/domain, **rejects
  over-broad/garbage with a report** (never imports `*`), reconciles an excluded host out of scope.
- migration **0035** `company_scope_exclusion`; `db/company_scope_exclusion.go` (`Set/Company/
  IsExcluded`, `matchExclusion`, `ExclusionBlockRules` → gate rules).
- `internal/programimport/import.go`: `Import` (Fetcher seam) + `ImportInline`; empty program
  creates no tenant (reported); re-import idempotent.
- migration **0036** program metadata (handle/platform/reward_min/max/rules) on `companies`.
- Routes `GET /api/programs` (asset:read), `POST /api/programs/import` (asset:write) — honest
  **501 when no platform client**, plus an **inline `{"program":{…}}`** path that works today.
- **Exclusions feed the target gate**: `ExclusionBlockRules` appended in `BlockRules`, so an
  excluded host is refused even when scope would allow it.

### 2.7 Operator UI additions
- **Programs page** (`web/.../function/programs/page.tsx`): list imported programs
  (handle/platform/payout/rules) + an import dialog (paste scope/exclusions/payout), delete.
- **Egress page** (`web/.../function/egress/page.tsx`): two tabs — **Proxies** (pool list, add/
  enable/disable/delete, active egress + global proxy) and **VPN** (egress-mode select via new
  `GET/POST /api/egress`). Sidebar entries under Functions.
- Corrected client to real proxy-pool response shapes (bare entry, `{deleted:id}`).

### 2.8 Embedded UI
Diagnosed and exercised the release path: `npm run build:static` (Next static export, 37 routes)
→ copy `web/out` to `server/webui/dist` → `go build -tags embedui`. **Verified by running the
binary**: `/`, `/function/programs`, `/function/egress` all return 200 and serve the built chunks
(no "Frontend is not embedded" stub).

### 2.9 Assorted defects fixed along the way
`/api/metrics` auth exemption; OT-guard false positives; `\brce\b` word-boundary capability
matching; SARIF fingerprint collision; IPv6/CIDR tokenization in Privace; remediation fence
escape; dead cost readout wired (`llmrec.WithModelUsageSink`); husky pre-commit in a new repo.

---

## 3. Verification status

| Gate | Result |
|---|---|
| `go build ./...` | ✅ exit 0 |
| `go vet ./...` | ✅ exit 0 |
| `npx tsc --noEmit` (web) | ✅ exit 0 |
| `biome check` (new pages) | ✅ no errors |
| `go test ./...` | ✅ 47 packages ok; two known PID-timing flakes (`TestFindLocalTaskPIDs…`, `TestEnginePauseAndDeleteKillOnlyTheirTask`) pass in isolation |
| embedded binary run | ✅ `/`, `/function/programs`, `/function/egress` = 200 |

---

## 4. Known limits / honest boundaries

- **No live HackerOne/Bugcrowd client.** `programimport.Fetcher` is an interface; `programFetcher()`
  returns nil, so a bare-handle import is a **501**. Paste-a-payload import works today. A real
  client (auth, pagination, rate limits, scope-change deltas) is a separate increment.
- **VPN mode records intent.** Actual WireGuard routing is the deployment in `docs/egress-vpn.md`
  (separate compose file, same-namespace requirement). Proxies route real task traffic today.
- **Server isolation is fail-closed.** Without Linux root + `-exec-uid`, the binary refuses to
  start unless `BLACKDRAGON_ALLOW_UNISOLATED=1` (or `-dev-insecure-no-isolation`) — a development-only
  opt-out. Also: the `BLACKDRAGON_SECRET_KEY` must match whatever sealed the target database, or
  startup fails with `decrypt … authentication failed` (this is a DB/key mismatch, not a bug).

## 5. Remaining follow-ons (named, not built)

- Live platform client (the `Fetcher` implementation).
- Program scope-change diff/history; program dashboard detail (scope list per program).
- Browser-profile fleet (persistent Chrome profiles + VNC); findings-RAG over validated findings;
  full run recovery beyond the Blocked escalation now wired.

---

## 6. Commit trail (most recent first)

```
8724484 fix(web): match proxy-pool response shapes (bare entry, {deleted:id})
8d5a66b feat(web): Egress page — proxy pool + VPN/egress-mode sections
c26c135 feat(web): Programs page — list + import from an inline payload
9505b60 feat(program): import from an inline program payload (testable without a platform client)
6a412c0 docs: program-import report
58bd380 feat(program): feed exclusions into the target gate
7602f47 feat(program): payout/rules metadata + /api/programs list and import routes
df33185 feat(programimport): import a program into a company (Fetcher seam)
1d268c6 feat(program): company scope exclusions (migration 0035)
2689f12 feat(programimport): pure program-scope normalization
b1e7f2d feat(egress): per-task proxy now reaches Bash + WebFetch (capture-off)
516e3c8 docs: routing report — Tasks 5/6/8 complete
e0dc17a feat(web): API-key pool + routing-strategy panel in the LLM profile sheet
e63ceb3 feat(web): typed client for the credential-pool + strategy endpoints
fb9a459 feat(api): credential-pool + strategy HTTP endpoints
a4356ca feat(egress): live per-task proxy dispatch for custom HTTP tools
2437f66 feat(supervisor): wire planner stalls into recovery cases
7d7b444 docs: record that the verification wedge is now live
462c275 feat(verify): append the independent reviewer to the live wedge chain
ea650e3 feat(review): concrete model-backed Reviewer
4b936f3 feat(verify): wire the verification wedge into the live finding path
c19c0c0 docs: multi-model routing / credential pool / proxy-VPN report
03dfa54 fix(llm): health breaker keys per credential (KeyID), not per profile
32d4f79 feat(egress): egress_mode validation (direct|proxy|vpn) + VPN deployment doc
```
`main`, 101 commits total.

---

## 7. Plan / report documents on disk

Plans (repo root `docs/superpowers/plans/`, tracked by the parent repo):
- `2026-12-07-artex-three-way-merge.md`
- `2026-12-08-blackdragon-phase0-1-plan.md`
- `2026-12-09-blackdragon-phase2-plan.md` … `phase7-plan.md`
- `2026-12-10-deferred-a..g-*.md`
- `2026-12-11-multi-model-routing-proxy-vpn.md`
- `2026-12-11-program-import.md`

Session reports (in `blackdragon/`, dot-prefixed):
`.merge-report.md`, `.phase1/4/5/6-report.md`, `.deferred-a..g-report.md`, `.routing-report.md`,
`.program-import-report.md`, `.observability-report.md`.
