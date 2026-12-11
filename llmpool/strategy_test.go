package llmpool

import "testing"

func m3() []MemberStat {
	return []MemberStat{{ID: 1, Weight: 1, WindowTokens: 200000}, {ID: 2, Weight: 1, WindowTokens: 200000}, {ID: 3, Weight: 1, WindowTokens: 200000}}
}

func TestStrategySequential(t *testing.T) {
	if i, ok := Choose(Sequential, m3(), 0, 99); !ok || i != 0 {
		t.Fatalf("sequential idx=%d ok=%v, want 0", i, ok)
	}
}

func TestStrategyRoundRobin(t *testing.T) {
	if i, _ := Choose(RoundRobin, m3(), 0, 5); i != 2 {
		t.Fatalf("rr=5 over 3 -> idx=%d, want 2", i)
	}
	if i, _ := Choose(RoundRobin, m3(), 0, 6); i != 0 {
		t.Fatalf("rr=6 over 3 -> idx=%d, want 0", i)
	}
}

func TestStrategyRespectsWindow(t *testing.T) {
	small := []MemberStat{{ID: 1, WindowTokens: 8000}, {ID: 2, WindowTokens: 200000}}
	i, ok := Choose(LeastUsed, small, 16000, 0)
	if !ok {
		t.Fatal("a big-enough member exists; Choose must succeed")
	}
	if small[i].WindowTokens < 16000 {
		t.Fatalf("routed to too-small window (%d) for a 16000-token request", small[i].WindowTokens)
	}
	// Nothing fits -> ok=false (a hard fail, not a silent truncation).
	if _, ok := Choose(Sequential, []MemberStat{{ID: 9, WindowTokens: 4096}}, 16000, 0); ok {
		t.Fatal("no member holds 16000; Choose must return ok=false")
	}
}

func TestStrategyCostAware(t *testing.T) {
	priced := []MemberStat{
		{ID: 1, WindowTokens: 200000, PricePerMIn: 15, PricePerMOut: 75},    // expensive
		{ID: 2, WindowTokens: 200000, PricePerMIn: 0.27, PricePerMOut: 1.1}, // cheap
	}
	if i, _ := Choose(CostAware, priced, 0, 0); i != 1 {
		t.Fatalf("cost-aware picked idx=%d, want the cheaper (1)", i)
	}
	// Cost-aware must still skip a too-cheap-but-too-small member.
	priced[1].WindowTokens = 4096
	if i, _ := Choose(CostAware, priced, 16000, 0); i != 0 {
		t.Fatalf("cost-aware must not pick a too-small window; idx=%d", i)
	}
}

func TestStrategyLeastUsed(t *testing.T) {
	stats := []MemberStat{{ID: 1, Completed: 10}, {ID: 2, Completed: 3}, {ID: 3, Completed: 7}}
	if i, _ := Choose(LeastUsed, stats, 0, 0); i != 1 {
		t.Fatalf("least-used idx=%d, want 1 (3 completions)", i)
	}
}

func TestStrategyWeighted(t *testing.T) {
	stats := []MemberStat{{ID: 1, Weight: 3}, {ID: 2, Weight: 1}}
	// sum=4: rr 0,1,2 -> idx0; rr 3 -> idx1.
	for _, tc := range []struct {
		rr   uint64
		want int
	}{{0, 0}, {1, 0}, {2, 0}, {3, 1}, {4, 0}} {
		if i, _ := Choose(Weighted, stats, 0, tc.rr); i != tc.want {
			t.Errorf("weighted rr=%d -> idx=%d, want %d", tc.rr, i, tc.want)
		}
	}
}
