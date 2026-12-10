package blackboard

import "testing"

// The Driver turns board state into actions — the alternative-orchestration seam.
// A real OODA worker set plugs in behind it; GreedyDriver is the default that walks
// open intents until the goal is reached.

func TestGreedyDriverWalksIntents(t *testing.T) {
	b := New()
	goal := func(f string) bool { return f == "root" }
	b.Add(Entry{ID: 1, Kind: Intent, Text: "enum"})
	b.Add(Entry{ID: 2, Kind: Intent, Text: "exploit"})
	d := GreedyDriver{Goal: goal}

	a1, ok := d.Next(b)
	if !ok || a1.Intent.ID != 1 {
		t.Fatalf("first action = %+v,%v want intent 1", a1, ok)
	}
	a2, ok := d.Next(b)
	if !ok || a2.Intent.ID != 2 {
		t.Fatalf("second action = %+v,%v want intent 2", a2, ok)
	}
	if _, ok := d.Next(b); ok {
		t.Fatal("no open intents remain; driver must stop")
	}
}

func TestGreedyDriverStopsAtGoal(t *testing.T) {
	b := New()
	goal := func(f string) bool { return f == "root" }
	b.Add(Entry{ID: 1, Kind: Intent, Text: "x"})
	b.Add(Entry{ID: 2, Kind: Fact, Text: "root"})
	d := GreedyDriver{Goal: goal}
	if _, ok := d.Next(b); ok {
		t.Fatal("goal already reached; driver must not act")
	}
}

func TestDriverEmptyBoardNoAction(t *testing.T) {
	d := GreedyDriver{Goal: func(string) bool { return false }}
	if _, ok := d.Next(New()); ok {
		t.Fatal("empty board -> no action")
	}
}
