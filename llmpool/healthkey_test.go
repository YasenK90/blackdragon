package llmpool

import "testing"

// A dead key must cool down ALONE: two keys of one profile (same profile ID,
// different KeyID) must have distinct breaker identities, so tripping key A leaves
// key B healthy. This is the whole point of a credential pool.
func TestHealthKeyIsPerKey(t *testing.T) {
	a := &Member{ID: 7, KeyID: 101}
	b := &Member{ID: 7, KeyID: 102} // same profile, different key
	if a.healthKey() == b.healthKey() {
		t.Fatal("two keys of one profile share a breaker identity — a dead key would poison the provider")
	}
	if a.healthKey() != 101 || b.healthKey() != 102 {
		t.Fatalf("healthKey should be KeyID: %d %d", a.healthKey(), b.healthKey())
	}
	// Legacy single-key member (KeyID 0) keys on the profile ID, one breaker/profile.
	if (&Member{ID: 9}).healthKey() != 9 {
		t.Fatal("legacy member must key on ID")
	}
}

// The Registry isolates breakers per id: a hard trip on key 101 must not open 102.
func TestBreakerTripsOnlyItsKey(t *testing.T) {
	reg := NewRegistry(nil, nil)
	reg.Trip(101, "401 invalid key", true) // hard: opens immediately
	if !reg.IsOpen(101) {
		t.Fatal("key 101 must be open after a hard trip")
	}
	if reg.IsOpen(102) {
		t.Fatal("tripping key 101 opened key 102 — keys share a breaker")
	}
}
