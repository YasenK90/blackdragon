package agent

import "testing"

// The planner feeds repeated identical tool RESULT signatures into the existing
// no-progress path. observeToolResult returns true when the (tool, summary) pair
// is a loop across the round; the caller then adds a repetition note.

func TestObserveToolResultFlagsLoop(t *testing.T) {
	d := newRoundRepetition()
	key := func() bool { return d.observe("Bash", "exit 1: permission denied") }
	key()
	key()
	if !key() { // threshold 2 exceeded on the third
		t.Fatal("third identical tool result should be flagged as a repetition")
	}
}

func TestObserveToolResultIgnoresDistinct(t *testing.T) {
	d := newRoundRepetition()
	if d.observe("Bash", "output one") {
		t.Fatal("first result must not be a repetition")
	}
	if d.observe("Bash", "output two") {
		t.Fatal("a different result summary must not be a repetition")
	}
}
