package blackboard

import "testing"

// The blackboard (Cairn): Facts/Intents/Hints on a shared board; work is derived
// from board state (stigmergy), not assigned roles. These pin the primitives.

func TestAddAndQuery(t *testing.T) {
	b := New()
	b.Add(Entry{ID: 1, Kind: Fact, Text: "origin: target is up"})
	b.Add(Entry{ID: 2, Kind: Intent, Text: "enumerate endpoints"})
	b.Add(Entry{ID: 3, Kind: Hint, Text: "focus on /admin"})
	if len(b.Facts()) != 1 || len(b.OpenIntents()) != 1 || len(b.Hints()) != 1 {
		t.Fatalf("facts=%d intents=%d hints=%d", len(b.Facts()), len(b.OpenIntents()), len(b.Hints()))
	}
}

func TestClaimNextDeterministicAndOnce(t *testing.T) {
	b := New()
	b.Add(Entry{ID: 10, Kind: Intent, Text: "a"})
	b.Add(Entry{ID: 11, Kind: Intent, Text: "b"})
	e1, ok := b.ClaimNext()
	if !ok || e1.ID != 10 {
		t.Fatalf("first claim = %+v,%v want id 10", e1, ok)
	}
	e2, ok := b.ClaimNext()
	if !ok || e2.ID != 11 {
		t.Fatalf("second claim = %+v,%v want id 11", e2, ok)
	}
	if _, ok := b.ClaimNext(); ok {
		t.Fatal("no unclaimed intents remain; ClaimNext must return false")
	}
	// A claimed intent is no longer open.
	if len(b.OpenIntents()) != 0 {
		t.Fatalf("open intents after claiming all = %d", len(b.OpenIntents()))
	}
}

func TestAbsorbHintsOnce(t *testing.T) {
	b := New()
	b.Add(Entry{ID: 1, Kind: Hint, Text: "h1"})
	b.Add(Entry{ID: 2, Kind: Hint, Text: "h2"})
	got := b.AbsorbHints()
	if len(got) != 2 {
		t.Fatalf("first absorb = %v, want 2", got)
	}
	if again := b.AbsorbHints(); len(again) != 0 {
		t.Fatalf("hints must be absorbed once, got %v", again)
	}
	// A new hint after absorption is seen next time.
	b.Add(Entry{ID: 3, Kind: Hint, Text: "h3"})
	if got := b.AbsorbHints(); len(got) != 1 {
		t.Fatalf("next-read hint = %v, want 1", got)
	}
}

func TestGoalReached(t *testing.T) {
	b := New()
	goal := func(fact string) bool { return fact == "root" }
	if GoalReached(b, goal) {
		t.Fatal("empty board cannot reach the goal")
	}
	b.Add(Entry{ID: 1, Kind: Fact, Text: "shell as www-data"})
	if GoalReached(b, goal) {
		t.Fatal("stepping-stone fact is not the goal")
	}
	b.Add(Entry{ID: 2, Kind: Fact, Text: "root"})
	if !GoalReached(b, goal) {
		t.Fatal("a fact matching the goal must reach it")
	}
}

func TestFactsDoNotFabricateIntents(t *testing.T) {
	b := New()
	b.Add(Entry{ID: 1, Kind: Fact, Text: "x"})
	b.Add(Entry{ID: 2, Kind: Fact, Text: "y"})
	if len(b.OpenIntents()) != 0 {
		t.Fatal("adding facts must not create intents")
	}
}
