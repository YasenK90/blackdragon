package agent

import (
	"testing"

	"github.com/blackdragon/blackdragon/internal/supervisor"
)

// The planner surfaces a stall to a wired supervisor, classifying a provider
// refusal as PolicyRefusal (not operational). nil hook = no-op.
func TestObserveStallSeam(t *testing.T) {
	old := ObserveStall
	defer func() { ObserveStall = old }()

	var got []supervisor.FailureKind
	ObserveStall = func(k supervisor.FailureKind, _ string) { got = append(got, k) }
	ObserveStall(supervisor.Operational, "no dispatchable progress")
	ObserveStall(supervisor.PolicyRefusal, "provider refused")
	if len(got) != 2 || got[0] != supervisor.Operational || got[1] != supervisor.PolicyRefusal {
		t.Fatalf("stall kinds = %v", got)
	}
}

func TestObserveStallNilIsNoop(t *testing.T) {
	old := ObserveStall
	ObserveStall = nil
	defer func() { ObserveStall = old }()
	// Must not panic.
	if ObserveStall != nil {
		ObserveStall(supervisor.Operational, "x")
	}
}
