# Phase 4 verification report

Date: 2026-12-09
Plan: `docs/superpowers/plans/2026-12-09-blackdragon-phase4-plan.md`
Spec: `docs/superpowers/specs/2026-12-08-blackdragon-program-design.md` §8 Phase 4

## Scope honesty: what the base already had (not re-implemented)

Phase 4 deliberately did NOT port a second long-horizon stack. Verified present:

- Hierarchical token/turn budgets — `agent/budget.go` (`Budget`, `BudgetLedger`, margins, `ErrTaskBudgetExhausted`).
- Compaction — `agent/compaction.go` (596 LOC, `Compactor`).
- Planning no-progress detection — `agent/planner_progress.go` (`checkPlanningProgress`, `PlanningNoProgressError`).
- Context assembly — `agent/intent_context.go`, `review_context.go`.
- Usage ledger — `db/llm_usage.go`, migration `0002_llm_usage.sql`.

Adding Pojun's context/compaction again would have created the two-stacks anti-goal.

## What Phase 4 added

| Task | Deliverable | Proven by |
|---|---|---|
| 4.1 | Priced USD cost readout on the budget ledger (`RecordModel`, `CostUSD`, `SpendCost` via `internal/pricing`) | `agent/budget_cost_test.go` — per-model sum, unknown→0, nil→0, and **display-only** (no dispatch/plan/exhaustion change) |
| 4.2 | Tool-result repetition detector (`internal/repetition`) wired into the planner's existing no-progress path | `internal/repetition/repetition_test.go` (identical-repeat trips; distinct args don't; args-order-insensitive; window expiry; invalid JSON) + `agent/repetition_wire_test.go` |

## Exit criteria (spec §8 Phase 4) — partial, honestly

- **A stalled goal is recovered without a human** — NOT in this phase. The Butler-style
  supervisor is a large standalone component; it is listed as a later Phase-4 increment in the plan.
  What ships is the *signal* a supervisor will consume (repetition) and the *cost visibility*.
- **An engagement runs unattended to a budget cap and stops cleanly** — already true in the base
  (budgets + wrap-up); Phase 4 adds the dollar readout on top.
- **The blackboard driver can run the same task behind a flag** — NOT in this phase (later increment).

## Gate

- `go build ./...`, `go vet ./...`: clean.
- `go test ./...` (no DSN; DB tests skip): **39 packages ok, 0 FAIL**.
