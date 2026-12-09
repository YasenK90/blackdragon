package agent

import (
	"math"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// The priced cost readout is display-only: it reports what the task has spent in
// USD from per-model token totals. It never changes a budget decision (tokens/
// turns stay the gate). An unknown model contributes 0, not a crash.

func TestLedgerCostUSDSumsPerModel(t *testing.T) {
	l := NewBudgetLedger(NewBudget(1_000_000, 100), NewBudget(0, 0))
	if l == nil {
		t.Fatal("ledger should exist with a task budget")
	}
	// claude-opus is $15/1M in, $75/1M out in internal/pricing.
	l.RecordModel("claude-opus-4", llm.Usage{InputTokens: 1_000_000, OutputTokens: 0})
	got := l.CostUSD()
	if math.Abs(got-15.0) > 1e-6 {
		t.Fatalf("cost = %v, want 15.0 (1M opus input)", got)
	}
	// A second model adds its own share.
	l.RecordModel("claude-haiku-4", llm.Usage{InputTokens: 1_000_000, OutputTokens: 0}) // $0.8/1M
	if c := l.CostUSD(); math.Abs(c-(15.0+0.8)) > 1e-6 {
		t.Fatalf("cost = %v, want 15.8", c)
	}
}

func TestLedgerCostUnknownModelIsZero(t *testing.T) {
	l := NewBudgetLedger(NewBudget(1_000_000, 100), NewBudget(0, 0))
	l.RecordModel("totally-unknown-model-xyz", llm.Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000})
	if c := l.CostUSD(); c != 0 {
		t.Fatalf("unknown model cost = %v, want 0", c)
	}
}

func TestLedgerCostDoesNotAffectBudget(t *testing.T) {
	l := NewBudgetLedger(NewBudget(1000, 100), NewBudget(0, 0))
	before := l.State()
	l.RecordModel("claude-opus-4", llm.Usage{InputTokens: 500, OutputTokens: 500})
	after := l.State()
	// RecordModel only feeds the cost readout; it must not move the token/turn
	// budget (that is Record's job), so the dispatch/plan decision is unchanged.
	if before.Spent.Tokens != after.Spent.Tokens {
		t.Fatalf("RecordModel changed budget spend: %d != %d", before.Spent.Tokens, after.Spent.Tokens)
	}
	if before.Dispatch != after.Dispatch || before.Plan != after.Plan || before.HardExhausted != after.HardExhausted {
		t.Fatal("RecordModel changed a budget decision")
	}
}

func TestNilLedgerCostIsZero(t *testing.T) {
	var l *BudgetLedger
	if c := l.CostUSD(); c != 0 {
		t.Fatalf("nil ledger cost = %v, want 0", c)
	}
}
