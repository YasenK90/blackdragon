package blackboard

// Action is one orchestration step a driver chooses from board state.
type Action struct {
	Kind   string // "explore"
	Intent Entry
	Text   string
}

// Driver turns board state into the next action, or none. This is the alternative-
// orchestration seam: a real OODA worker set, or the planner/worker engine, plugs
// in behind Driver without changing the board.
type Driver interface {
	Next(b *Board) (Action, bool)
}

// GreedyDriver is the default: claim the next open intent until the goal is
// reached, then stop. Deterministic and terminating (the board's intents are
// finite; claiming removes them from the open set).
type GreedyDriver struct {
	Goal func(fact string) bool
}

// Next returns the next exploration action, or false when the goal is reached or
// no intent remains.
func (d GreedyDriver) Next(b *Board) (Action, bool) {
	if b == nil {
		return Action{}, false
	}
	if d.Goal != nil && GoalReached(b, d.Goal) {
		return Action{}, false
	}
	intent, ok := b.ClaimNext()
	if !ok {
		return Action{}, false
	}
	return Action{Kind: "explore", Intent: intent, Text: intent.Text}, true
}
