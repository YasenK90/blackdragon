package agent

import "github.com/blackdragon/blackdragon/internal/repetition"

// roundRepetition adapts the repetition detector to a planner round. The planner
// sees tool RESULT activities (tool + summary), so the signature is that pair: the
// same tool returning the same summary repeatedly is a loop. It feeds the existing
// no-progress path; it is a signal, not a new gate.
type roundRepetition struct{ d *repetition.Detector }

func newRoundRepetition() *roundRepetition {
	return &roundRepetition{d: repetition.New(6, 2)}
}

// observe reports whether (tool, summary) is now a loop within this round.
func (r *roundRepetition) observe(tool, summary string) bool {
	return r.d.Observe(tool, []byte(summary))
}
