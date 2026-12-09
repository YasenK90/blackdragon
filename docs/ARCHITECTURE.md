# BlackDragon architecture

BlackDragon is a self-hosted, multi-agent autonomous pentest platform. This index maps the
capability layers built phase by phase onto the code, and records what is intentionally deferred.

## The one rule

**The engine stays honest and the edges stay pluggable.** A finding cannot reach a deliverable
unless it is *proven*, and a phase cannot be called *covered* unless it was *tested*. Every later
capability sits on top of that guarantee.

## Phase → capability → where

| Phase | Capability | Key code | Report |
|---|---|---|---|
| 0 | Base import + finding UI + RBAC route coverage + review seam | `review/`, `server/rbac_enforce.go`, `web/.../findings/detail` | — |
| 1 | **Verification wedge** | `verify/` (score, chain, gates, exit, status), `agent/goal_gate.go`, `review/rubric.go` | `docs/phase1-report.md` |
| 2 | Safety, scope, identity | `internal/otguard`, `internal/toolguard` (host bash), `db/company_isolation_test.go`, `intercept/target_bypass_test.go` | — |
| 3 | Capability packages | `internal/{llmquota,honeyguard,pricing,docpreview,resource,proxyprobe,mihomo}` | — |
| 4 | Long-horizon control | `agent/budget.go` (cost readout), `internal/repetition` | `docs/phase4-report.md` |
| 5 | Deliverables, CI | `report/sarif.go`, `report/coverage.go`, `docs/ci/sarif-gate.md` | `docs/phase5-report.md` |
| 6 | Skills corpus + router | `internal/skillrouter`, `server/route_skill.go` | `docs/phase6-report.md` |
| 7 | Platform / product | module rename, `server/metrics.go` | `docs/phase7-report.md` |

## The verification chain (Phase 1)

`verify.Chain` is the single answer to "may this ship?": server-side provenance (OG) → capability
severity floor (Pojun) → evidence-sufficiency score (Redstrike) → independent reviewer + rubric
(Dark-Moon). A Kill short-circuits; the weakest non-kill verdict wins. Deliverable generation
(`report.GenerateDocx`/`GenerateMarkdownFile`, `format=sarif`) refuses while any confirmed finding is
unproven (`verify.CheckReportable`).

## Deferred (named, not faked)

Larger standalone components carried from the program, each its own project:

- Observability stack (pentagi: ClickHouse/Grafana/Jaeger/Loki/OTel) — `/api/metrics` covers the
  scrape surface; the full stack is deferred.
- Attack-surface graph store (redamon Neo4j / pentagi Graphiti).
- http-recorder record/replay + `hackbrowser` extension (CyberStrike).
- Privacy Gateway (Dark-Moon); supervisor/Butler (Nebula); blackboard driver (Cairn).
- Remediation-as-PRs (redamon); share-safe export + coverage request path (open-kritt).
- redcat skills library import (5,858 files) with a build_rank index.
- Deferred ports: `tlsmgr` (ACME), `vulnintel` (EPSS, needs a db rewrite), `port_oast` (OAST).
