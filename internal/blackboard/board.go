// Package blackboard is Cairn's orchestration primitive: a shared board of Facts,
// Intents and Hints, from which the next work is DERIVED (stigmergy), not assigned
// by role.
//
//   - Fact:   a confirmed, objective finding on the board (a stepping stone).
//   - Intent: a declared direction of exploration, not yet executed.
//   - Hint:   human judgment injected at any time; absorbed on the next read.
//
// The board is pure: it takes explicit entries and returns the next claimable
// intent. A Driver (separate file) turns board state into actions; the runtime
// that runs OODA workers is deferred behind that seam.
package blackboard

import "sort"

// Primitive is the kind of a board entry.
type Primitive int

const (
	// Fact is a confirmed finding.
	Fact Primitive = iota
	// Intent is a declared direction of exploration.
	Intent
	// Hint is human judgment absorbed on next read.
	Hint
)

// Entry is one board record.
type Entry struct {
	ID      int64
	Kind    Primitive
	Text    string
	Parent  int64 // the fact/intent it grew from (0 = origin)
	Claimed bool  // an intent already taken by a worker
}

// Board is the shared blackboard.
type Board struct {
	entries    []Entry
	hintCursor map[int64]bool
}

// New returns an empty board.
func New() *Board { return &Board{hintCursor: map[int64]bool{}} }

// Add writes one entry to the board.
func (b *Board) Add(e Entry) { b.entries = append(b.entries, e) }

// Facts returns the board's facts in insertion order.
func (b *Board) Facts() []Entry { return b.byKind(Fact) }

// Hints returns the board's hints in insertion order.
func (b *Board) Hints() []Entry { return b.byKind(Hint) }

// OpenIntents returns intents that are not yet claimed, ordered by id (FIFO).
func (b *Board) OpenIntents() []Entry {
	var out []Entry
	for _, e := range b.entries {
		if e.Kind == Intent && !e.Claimed {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ClaimNext returns the next unclaimed intent (lowest id) and marks it claimed.
// This is the stigmergic "take one step" action: no two drivers take the same one.
func (b *Board) ClaimNext() (Entry, bool) {
	open := b.OpenIntents()
	if len(open) == 0 {
		return Entry{}, false
	}
	chosen := open[0]
	for i := range b.entries {
		if b.entries[i].ID == chosen.ID && b.entries[i].Kind == Intent {
			b.entries[i].Claimed = true
			chosen = b.entries[i]
			break
		}
	}
	return chosen, true
}

// AbsorbHints returns hints not yet seen and marks them seen (next-read semantics).
func (b *Board) AbsorbHints() []string {
	var out []string
	for _, e := range b.entries {
		if e.Kind == Hint && !b.hintCursor[e.ID] {
			b.hintCursor[e.ID] = true
			out = append(out, e.Text)
		}
	}
	return out
}

// GoalReached reports whether any Fact satisfies the goal predicate.
func GoalReached(b *Board, goal func(fact string) bool) bool {
	for _, e := range b.entries {
		if e.Kind == Fact && goal(e.Text) {
			return true
		}
	}
	return false
}

func (b *Board) byKind(k Primitive) []Entry {
	var out []Entry
	for _, e := range b.entries {
		if e.Kind == k {
			out = append(out, e)
		}
	}
	return out
}
