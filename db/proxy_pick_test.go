package db

import "testing"

// Proxy selection for a task: STICKY (a task keeps one egress IP for its whole
// run — a changed IP invalidates pinned scope/approval), rotating across tasks,
// and never choosing a disabled or known-dead entry.

func pe(id int64, enabled bool, ok *bool) ProxyPoolEntry {
	return ProxyPoolEntry{ID: id, Enabled: enabled, LastCheckOK: ok}
}
func yes() *bool { b := true; return &b }
func no() *bool  { b := false; return &b }

func TestPickProxySkipsDisabledAndDead(t *testing.T) {
	entries := []ProxyPoolEntry{pe(1, false, yes()), pe(2, true, no()), pe(3, true, yes())}
	got, ok := PickProxy(entries, 7, nil)
	if !ok || got.ID != 3 {
		t.Fatalf("pick = %+v ok=%v, want the healthy entry 3", got, ok)
	}
}

func TestPickProxyNoneHealthy(t *testing.T) {
	entries := []ProxyPoolEntry{pe(1, false, yes()), pe(2, true, no())}
	if _, ok := PickProxy(entries, 7, nil); ok {
		t.Fatal("no healthy entry must return ok=false, not a dead one")
	}
}

func TestPickProxySticky(t *testing.T) {
	entries := []ProxyPoolEntry{pe(1, true, yes()), pe(2, true, yes())}
	sticky := map[int64]int64{}
	a, _ := PickProxy(entries, 7, sticky)
	b, _ := PickProxy(entries, 7, sticky) // same task -> same entry
	if a.ID != b.ID {
		t.Fatalf("not sticky: %d then %d", a.ID, b.ID)
	}
	if sticky[7] != a.ID {
		t.Fatalf("sticky map not recorded: %v", sticky)
	}
}

func TestPickProxyStickyFallsBackWhenDead(t *testing.T) {
	// Task pinned to entry 1, but 1 later goes dead: pick another healthy one.
	sticky := map[int64]int64{7: 1}
	entries := []ProxyPoolEntry{pe(1, true, no()), pe(2, true, yes())}
	got, ok := PickProxy(entries, 7, sticky)
	if !ok || got.ID != 2 {
		t.Fatalf("sticky-dead must fall to a healthy entry, got %+v ok=%v", got, ok)
	}
	if sticky[7] != 2 {
		t.Fatalf("sticky must update to the new entry, got %v", sticky)
	}
}

func TestPickProxyRotatesAcrossTasks(t *testing.T) {
	entries := []ProxyPoolEntry{pe(1, true, yes()), pe(2, true, yes()), pe(3, true, yes())}
	sticky := map[int64]int64{}
	seen := map[int64]bool{}
	for task := int64(1); task <= 3; task++ {
		e, ok := PickProxy(entries, task, sticky)
		if !ok {
			t.Fatal("healthy entries exist")
		}
		seen[e.ID] = true
	}
	if len(seen) < 2 {
		t.Fatalf("rotation should spread tasks across entries, all got %v", seen)
	}
}
