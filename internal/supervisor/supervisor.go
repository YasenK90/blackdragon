// Package supervisor is the supervised-self-repair core: a recovery-case state
// machine for repeated failures and long stalls, modelled on Nebula's Butler
// (docs/design/butler-proactive-recovery.md).
//
// It turns a failure/long-stall signal into at most ONE durable case, records what
// was tried, and counts a repair only when the OUTCOME is observed. Two safety
// rules it enforces:
//
//  1. an operational failure (unavailable runtime, missing capability, quota,
//     transport) may justify a repaired retry; an explicit task/safety-policy
//     refusal does NOT authorize routing the same task to a more permissive model.
//     A PolicyRefusal case therefore can never enter the runtime-change repair path.
//  2. repeating the same failed operation WITHOUT new evidence terminates the case
//     and surfaces a concrete blocker — never an indefinite loop.
//
// The machine is pure: ids, evidence and time are injected; it makes no call.
package supervisor

// FailureKind distinguishes what opened a case.
type FailureKind int

const (
	// Operational: a runtime/capability/quota/transport failure — may be repaired.
	Operational FailureKind = iota
	// PolicyRefusal: an explicit task or safety-policy refusal — must not be routed
	// to a more permissive runtime; a case may explain it but not "recover" it that way.
	PolicyRefusal
)

// EventKind is one transition input.
type EventKind int

const (
	// FailureSeen records the failing attempt (opens/refreshes a case).
	FailureSeen EventKind = iota
	// RepairAttempted records that an action was taken (intermediate).
	RepairAttempted
	// OutcomeObserved records the verifiable outcome of a retry.
	OutcomeObserved
	// RepairFailed records that a repair did not work.
	RepairFailed
)

// State is the case lifecycle.
type State int

const (
	Idle State = iota
	Investigating
	Repairing
	AwaitingOutcome
	Recovered
	Blocked
)

func (s State) String() string {
	switch s {
	case Idle:
		return "idle"
	case Investigating:
		return "investigating"
	case Repairing:
		return "repairing"
	case AwaitingOutcome:
		return "awaiting_outcome"
	case Recovered:
		return "recovered"
	case Blocked:
		return "blocked"
	default:
		return "unknown"
	}
}

// Event is one transition input.
type Event struct {
	Kind        EventKind
	Evidence    string // identifies the failure/outcome; "new evidence" reopens a case
	FailureKind FailureKind
	Success     bool // for OutcomeObserved
}

// Case is one recovery case. One case per exact failure.
type Case struct {
	id      string
	kind    FailureKind
	state   State
	tried   int
	lastEv  string
	blocker string
	refused bool
}

// Open starts a case for a failure of the given kind.
func Open(id string, kind FailureKind) *Case {
	return &Case{id: id, kind: kind, state: Investigating}
}

// State returns the current state.
func (c *Case) State() State { return c.state }

// Tried returns how many repair attempts have failed.
func (c *Case) Tried() int { return c.tried }

// Blocker returns the recorded blocker (empty unless Blocked).
func (c *Case) Blocker() string { return c.blocker }

// Refused reports whether a runtime-change attempt on a policy refusal was refused.
func (c *Case) Refused() bool { return c.refused }

// Apply advances the case by one event and returns the new state.
func (c *Case) Apply(e Event) State {
	switch e.Kind {
	case FailureSeen:
		if c.state == Blocked && e.Evidence != "" && e.Evidence != c.lastEv {
			// New evidence reopens a blocked case for investigation.
			c.blocker = ""
			c.state = Investigating
			c.lastEv = e.Evidence
			return c.state
		}
		if e.Evidence == c.lastEv && c.lastEv != "" && c.state == Investigating {
			return c.state // identical failure: same case, no-op
		}
		c.lastEv = e.Evidence
		if c.state == Idle || c.state == Recovered {
			c.state = Investigating
		}
		return c.state

	case RepairAttempted:
		// A policy refusal must NOT be routed to a runtime change.
		if c.kind == PolicyRefusal {
			c.refused = true
			if c.state == Investigating || c.state == Repairing {
				c.state = Investigating // stays: no repair route
			}
			return c.state
		}
		if c.state == Investigating || c.state == Blocked {
			c.state = Repairing
		}
		return c.state

	case OutcomeObserved:
		// Success is reachable ONLY here, and only after a repair was attempted.
		if e.Success && c.state == Repairing {
			c.state = Recovered
		}
		return c.state

	case RepairFailed:
		if c.kind == PolicyRefusal {
			// A policy refusal has no repair route to fail through.
			return c.state
		}
		c.tried++
		if c.tried >= 2 {
			c.state = Blocked
			c.blocker = "repeated the same failed operation without new evidence; a human must review (last evidence: " + c.lastEv + ")"
			return c.state
		}
		c.state = Investigating
		return c.state
	}
	return c.state
}
