# Phase 1 verification report

Date: 2026-12-08
Plan: `docs/superpowers/plans/2026-12-08-blackdragon-phase0-1-plan.md`
Spec: `docs/superpowers/specs/2026-12-08-blackdragon-program-design.md`

## Phase 1 exit criteria (spec §8) — PASS/FAIL

| Exit criterion | Status | Proven by |
|---|---|---|
| A capability goal cannot be marked met by a low/medium or negative evidence node | PASS | `agent/TestProveGoalEnforcesSeverityFloor` (RED without the wired gate, GREEN with it) + `agent/TestCapabilityEvidenceError*` |
| A goal with criteria needs per-criterion high/critical proofs | PASS | `agent/TestProveGoalRequiresPerCriterionProofs` (partial proofs refused naming the gap; low proof refused; two high proofs met + persisted) |
| A report cannot be generated while any confirmed finding is unproven | PASS | `verify/TestCheckReportable*` (mutation-proven: removing the gate fails them) + `report/TestGenerate*HonoursGate` + `db/TestReportableFindings` |
| The score and the reviewer agree by construction (score floor + reviewer authority) | PASS | `verify/TestScoreFloorMatchesReviewFloor`; `review/TestLLMReviewerFloorOverridesAccept` (score 40 forces Reject over a model Accept) |

## The wedge, as built

1. **Severity floor** (`agent/goal_gate.go`, wired in `proveGoal`): capability goals need high/critical; existence-check goals exempt (recon not blocked).
2. **Per-criterion proofs** (`agent/tools.go` + `proveGoalByCriteria`, `db.MergeGoalPayload`): a goal carrying `criteria` needs one high/critical finding proof each; proofs persist via jsonb `||`.
3. **Evidence score** (`verify/score.go`): Go port of `evidence_score.py`; 55/75 bands; all Python selftest cases reproduced.
4. **Gate chain** (`verify/chain.go` + `gates.go`): provenance → severity floor → score floor → reviewer; Kill short-circuits; weakest non-kill wins; nil reviewer fails closed.
5. **Exit gate** (`verify/exit.go` + generators): deliverable generation refuses while a confirmed finding is unproven or a verdict is provisional.
6. **Status grading** (`verify/status.go`): EXPLOITED/CONFIRMED/UNCONFIRMED; Unconfirmed caps severity at low.
7. **Independent reviewer** (`review/`): Reviewer interface, `RuleDowngrade` (Dark-Moon's false-positive patterns), `LLMReviewer` applying the score floor first then the rubric.
8. **Dedupe**: one path (`agent/triage.go`), unchanged — no second algorithm added (ledgered).

## Anti-goals (spec §5) checked

- **Two gates disagree?** One `verify.Chain`; `review.ScoreFloor` is pinned equal to `verify.BandKill` by a test; the severity floor has a single definition (`agent.capabilityEvidenceError`) and a single call site.
- **Unproven finding reaches a deliverable?** Blocked: `CheckReportable` + the generator pre-flight gate + `Qualify` capping.
- **Dead code?** Every ported gate/route/tool has a test and a call site; dedupe wrapper deliberately not added.

## Scope honestly reported

- The independent reviewer is the **interface + rubric + score-floor wrapper**; the fresh-context model call (`review.LLMReviewer`'s inner model) is wired through the `Reviewer` seam and is the remaining Phase-1 follow-up to bind to `agent`'s LLM pool. The floor and rubric guarantees are fully tested today.
- Frontend for the wedge is not built in this phase (the gate is server-side; reports reflect the capped status).

## Gate results

- `go build ./...`, `go vet` on the touched packages: clean.
- `go test ./verify/ ./review/ ./report/`: green.
- `go test ./db/ ./agent/ ./server/` (with Postgres): see sweep log.

## Self-review fixes (author pass, no subagent per instruction)

The final review — done as a separate pass after the last task, as the author —
caught and fixed two real bugs before they shipped:

1. **Exit gate blocked nearly every report.** `isConfirmed` used a denylist, so
   the default `pending` (and `in_progress`/`risk_accepted`) counted as confirmed
   and froze report generation. Now it matches exactly `confirmed`/`resolved`/`fixed`;
   `pending`/`in_progress`/`risk_accepted` pass. Test updated (`TestCheckReportableAllowsNonConfirmed`).
   *Provisional* likewise no longer treats the default `unverified` as blocking.
2. **Proofs could be lost on a failed write.** `proveGoalByCriteria` marked the goal
   `met` before persisting proofs; a failed jsonb merge left it met with no proof.
   Now it persists proofs first, then marks met.

A self-review by the author is weaker than a fresh reviewer; the human partner
decides whether that is enough before merge.
