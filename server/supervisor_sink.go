package server

import (
	"log/slog"
	"sync"

	"github.com/blackdragon/blackdragon/agent"

	"github.com/blackdragon/blackdragon/internal/supervisor"
)

// supervisorSink turns planner stalls into durable recovery cases: one case per
// distinct stall (keyed by its detail text), advanced on each repeat so a repeated
// stall without new evidence reaches Blocked (a human must review) rather than
// looping. It never repairs anything itself — it surfaces the case and its state.
type supervisorSink struct {
	mu        sync.Mutex
	cases     map[string]*supervisor.Case
	order     []string
	lastState map[string]supervisor.State
}

func newSupervisorSink() *supervisorSink {
	return &supervisorSink{cases: map[string]*supervisor.Case{}, lastState: map[string]supervisor.State{}}
}

// observe records one stall and returns the case's new state, or false when it is
// a no-op (the same stall already seen and no state change).
func (s *supervisorSink) observe(kind supervisor.FailureKind, evidence string) (supervisor.State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cases[evidence]
	if c == nil {
		c = supervisor.Open(evidence, kind)
		s.cases[evidence] = c
		s.order = append(s.order, evidence)
		s.lastState[evidence] = c.State()
		return c.State(), true
	}
	// A repeat of the same stall: treat it as a failure-with-no-new-evidence so the
	// machine escalates toward Blocked instead of looping forever.
	c.Apply(supervisor.Event{Kind: supervisor.RepairFailed, Evidence: evidence})
	st := c.State()
	if s.lastState[evidence] == st {
		return st, false
	}
	s.lastState[evidence] = st
	return st, true
}

// cases returns a snapshot of active cases (state + blocker) for logging/UI.
func (s *supervisorSink) snapshot() map[string]supervisor.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]supervisor.State, len(s.cases))
	for k, c := range s.cases {
		out[k] = c.State()
	}
	return out
}

// wireSupervisor attaches the sink to agent.ObserveStall: each planner stall opens
// or advances a recovery case, and a state change is logged (a Blocked case is the
// "human must review" signal). Never repairs anything itself — surfaces the case.
func (s *Server) wireSupervisor() {
	s.supervisorSink = newSupervisorSink()
	sink := s.supervisorSink
	agent.ObserveStall = func(kind supervisor.FailureKind, evidence string) {
		st, changed := sink.observe(kind, evidence)
		if !changed {
			return
		}
		if st == supervisor.Blocked {
			slog.Error("[supervisor] recovery case blocked — a human must review", "stall", evidence, "state", st.String())
		} else {
			slog.Warn("[supervisor] recovery case", "stall", evidence, "state", st.String())
		}
	}
}
