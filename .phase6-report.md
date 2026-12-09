# Phase 6 verification report

Date: 2026-12-09
Plan: `docs/superpowers/plans/2026-12-09-blackdragon-phase6-plan.md`

## What the base already had (not re-implemented)

- Skill parse + registry: `norma/skill` (`Skill` with Name/Description/WhenToUse/MCPs/Dir).
- Filesystem load with path confinement: `server/loadSkillsConfined`.
- Per-agent skill visibility by name: `pg.AgentSkillNames`.
- MCP gating behind a loaded skill: `server/assembly.go` (`gated` set).

The base was NOT auto-loading a whole library; it lacked a *router*.

## What Phase 6 added

| Task | Deliverable | Proven by |
|---|---|---|
| 6.1 | `internal/skillrouter` — deterministic BM25-lite router (Route/Best/RequireFields) | `skillrouter_test.go` — relevance, name>description, AD, fallback, empty/stopword, determinism, top-N |
| 6.2 | `route_skill(hint)` tool wired into agent assembly | `server/route_skill_test.go` — picks-relevant, honest no-match fallback |
| 6.3 | undescribed skills surfaced via `warnBrokenSkills` | `TestRequireFieldsFlagsUndescribed` |

## Exit criteria (spec §8 Phase 6)

- **The agent loads exactly one routed skill per task** — the `route_skill` tool names one skill (or
  none), never the library. Explicit per-agent skill selection is unchanged; the router augments it.
- **The library is deduped and indexed** — NOT in this phase. Importing the redcat 5,858-file library
  (with its mixed provenance and a build_rank index) is a separate import project, named as a later
  increment.
- **Every skill has a completion check** — partial: `RequireFields` flags an undescribed skill as not
  safely routable; full redstrike-style per-skill `review.md` is deferred.

## Gate

`go build ./...`, `go vet ./...` clean; `go test ./...` (no DSN): **40 packages ok, 0 FAIL**.
