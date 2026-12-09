package repetition

import (
	"encoding/json"
	"testing"
)

// The detector flags a worker looping on the SAME tool call with the SAME args.
// A legitimately repeated call with different args (scanning many hosts) must not
// trip it. It is a signal, not a gate.

func TestDetectsIdenticalRepeatedCall(t *testing.T) {
	d := New(3, 2) // window 3, threshold 2 repeats
	args := []byte(`{"command":"ls -la"}`)
	if d.Observe("Bash", args) {
		t.Fatal("first call must not be a repetition")
	}
	if d.Observe("Bash", args) {
		t.Fatal("second identical call is at threshold-1; not yet a loop")
	}
	if !d.Observe("Bash", args) {
		t.Fatal("third identical call crosses the threshold and is a loop")
	}
}

func TestDifferentArgsDoNotTrip(t *testing.T) {
	d := New(3, 2)
	for i := 0; i < 10; i++ {
		args := []byte(`{"host":"10.0.0.` + string(rune('0'+i%10)) + `"}`)
		if d.Observe("Bash", args) {
			t.Fatalf("distinct args tripped the detector on call %d", i)
		}
	}
}

func TestArgsOrderInsensitive(t *testing.T) {
	// JSON key order must not defeat the detector: canonicalise before hashing.
	d := New(3, 2)
	a := []byte(`{"a":1,"b":2}`)
	b := []byte(`{"b":2,"a":1}`)
	d.Observe("Bash", a)
	d.Observe("Bash", a)
	if !d.Observe("Bash", b) {
		t.Fatal("reordered-but-equal args must be treated as the same call")
	}
}

func TestWindowExpires(t *testing.T) {
	// Old calls fall out of the window, so an occasional repeat is not a loop.
	d := New(2, 2)
	args := []byte(`{"x":1}`)
	d.Observe("Bash", args)
	other := []byte(`{"y":2}`)
	d.Observe("Bash", other)
	d.Observe("Bash", other) // pushes args out of a window of 2
	if d.Observe("Bash", args) {
		t.Fatal("a call that fell out of the window must not count as a loop")
	}
}

func TestInvalidJSONStillHashes(t *testing.T) {
	d := New(3, 2)
	bad := []byte(`not json at all`)
	d.Observe("Bash", bad)
	d.Observe("Bash", bad)
	if !d.Observe("Bash", bad) {
		t.Fatal("invalid JSON must still be compared by raw bytes, not skipped")
	}
}

func TestNormalizeDropsVolatile(t *testing.T) {
	n := normalize([]byte(`{"command":"x","ts":"2026-01-01T00:00:00Z","id":"abc"}`))
	var m map[string]any
	if err := json.Unmarshal(n, &m); err != nil {
		t.Fatalf("normalize produced invalid JSON: %v", err)
	}
	if _, ok := m["ts"]; ok {
		t.Fatal("volatile field 'ts' should be dropped")
	}
	if _, ok := m["id"]; ok {
		t.Fatal("volatile field 'id' should be dropped")
	}
	if m["command"] != "x" {
		t.Fatalf("command lost: %v", m)
	}
}
