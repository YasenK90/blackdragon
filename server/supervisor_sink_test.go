package server

import (
	"testing"

	"github.com/blackdragon/blackdragon/internal/supervisor"
)

// A first stall opens a case (Investigating); a repeated identical stall advances
// it toward Blocked (no new evidence) rather than looping silently.
func TestSupervisorSinkOpensAndEscalates(t *testing.T) {
	s := newSupervisorSink()
	st, changed := s.observe(supervisor.Operational, "no dispatchable progress on /api/x")
	if !changed || st != supervisor.Investigating {
		t.Fatalf("first stall: state=%v changed=%v, want Investigating", st, changed)
	}
	// Repeat the same stall twice -> Blocked.
	var last supervisor.State
	for i := 0; i < 3; i++ {
		last, _ = s.observe(supervisor.Operational, "no dispatchable progress on /api/x")
	}
	if last != supervisor.Blocked {
		t.Fatalf("repeated stall state=%v, want Blocked", last)
	}
}

// A distinct stall opens its own case.
func TestSupervisorSinkDistinctCases(t *testing.T) {
	s := newSupervisorSink()
	s.observe(supervisor.Operational, "stall A")
	s.observe(supervisor.PolicyRefusal, "stall B")
	if len(s.snapshot()) != 2 {
		t.Fatalf("cases = %d, want 2 distinct", len(s.snapshot()))
	}
}
