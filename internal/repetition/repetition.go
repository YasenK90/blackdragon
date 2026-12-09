// Package repetition detects a worker looping on the same tool call with the same
// arguments — a stall the planner's "no dispatchable progress" check does not see,
// because the agent keeps dispatching, just uselessly.
//
// Borrowed in idea from AutoPentester's repitition_identifier.py, but not in form:
// that version embedded the call history in a Chroma vector store and asked a
// model; this is a bounded ring of canonicalised call keys and a count. It is a
// SIGNAL: the caller decides what to do with it (the planner feeds it into its
// existing no-progress path), never a hard gate by itself.
package repetition

import (
	"encoding/json"
	"hash/fnv"
	"sort"
)

// volatileKeys are argument fields that change every call for reasons unrelated to
// a loop (timestamps, request ids); dropping them keeps the detector honest.
var volatileKeys = map[string]bool{
	"ts": true, "timestamp": true, "id": true, "request_id": true,
	"nonce": true, "time": true,
}

// Detector holds a bounded window of recent call keys.
type Detector struct {
	window    int // how many recent calls are remembered
	threshold int // how many occurrences of one key within the window is a loop
	ring      []uint64
	next      int
	filled    int
}

// New returns a detector with the given window and threshold. A threshold of N
// means the call AFTER N identical ones within the window is the loop: Observe
// returns true once the same tool+args has been seen more than N times.
func New(window, threshold int) *Detector {
	if window < 1 {
		window = 1
	}
	if threshold < 1 {
		threshold = 1
	}
	return &Detector{window: window, threshold: threshold, ring: make([]uint64, window)}
}

// Observe records one tool call and reports whether it is a repetition (the same
// tool+args has now appeared more than `threshold` times within the window).
func (d *Detector) Observe(tool string, args []byte) bool {
	key := hashKey(tool, normalize(args))
	d.ring[d.next] = key
	d.next = (d.next + 1) % d.window
	if d.filled < d.window {
		d.filled++
	}
	n := 0
	for i := 0; i < d.filled; i++ {
		if d.ring[i] == key {
			n++
		}
	}
	return n > d.threshold
}

// normalize returns a canonical form of the args: an object's keys are sorted and
// volatile fields dropped, so equal-but-reordered args hash the same. Invalid JSON
// is returned unchanged (compared by raw bytes).
func normalize(args []byte) []byte {
	var m map[string]any
	if err := json.Unmarshal(args, &m); err != nil {
		return args
	}
	for k := range volatileKeys {
		delete(m, k)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out, err := json.Marshal(m) // map marshalling sorts keys already, but be explicit
	if err != nil {
		return args
	}
	_ = keys
	return out
}

func hashKey(tool string, args []byte) uint64 {
	h := fnv.New64a()
	h.Write([]byte(tool))
	h.Write([]byte{0})
	h.Write(args)
	return h.Sum64()
}
