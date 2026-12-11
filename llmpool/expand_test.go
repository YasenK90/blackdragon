package llmpool

import "testing"

// Expand makes one member per key: a profile with 3 keys yields 3 members that
// share the profile's Rank but differ by KeyID (so a per-key breaker is possible).
func TestExpandOneMemberPerKey(t *testing.T) {
	ms := Expand([]ProfileSpec{{
		ProfileID: 7, Name: "p", Model: "m", Rank: 5,
		Strategy: RoundRobin,
		Keys:     []KeySpec{{KeyID: 1, Weight: 1}, {KeyID: 2, Weight: 2}, {KeyID: 3, Weight: 1}},
	}})
	if len(ms) != 3 {
		t.Fatalf("members = %d, want 3", len(ms))
	}
	if ms[0].ID != 7 || ms[1].KeyID != 2 || ms[2].KeyID != 3 {
		t.Fatalf("bad expansion: %+v", ms)
	}
	if ms[1].Weight != 2 || ms[0].Rank != 5 || ms[0].Strategy != RoundRobin {
		t.Fatalf("fields not carried: %+v", ms[1])
	}
}

func TestExpandSingleKeyLegacy(t *testing.T) {
	ms := Expand([]ProfileSpec{{ProfileID: 1, Keys: []KeySpec{{KeyID: 0}}}})
	if len(ms) != 1 || ms[0].KeyID != 0 {
		t.Fatalf("legacy single key: %+v", ms)
	}
}

func TestStatsKeyedByKeyID(t *testing.T) {
	ms := []*Member{{KeyID: 10, Weight: 3, WindowTokens: 200000}, {KeyID: 11, WindowTokens: 200000}}
	st := Stats(ms, map[int64]int64{10: 2})
	if st[0].ID != 10 || st[0].InFlight != 2 || st[1].ID != 11 {
		t.Fatalf("stats = %+v", st)
	}
}
