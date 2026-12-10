package supervisor

import "testing"

// The recovery-case state machine (Nebula Butler model). These pin the rules that
// keep autonomous repair safe: one case per failure, verify only on an observed
// outcome, a policy refusal never recovered by a runtime change, and no infinite
// retry.

func TestOpenAndInvestigate(t *testing.T) {
	c := Open("c1", Operational)
	if c.State() != Investigating {
		t.Fatalf("new case = %v, want Investigating", c.State())
	}
}

func TestOneCasePerIdenticalFailure(t *testing.T) {
	c := Open("c1", Operational)
	c.Apply(Event{Kind: FailureSeen, Evidence: "subagent.start denied"})
	// A second identical failure (same evidence) must not reset the tried count or
	// open a new investigation phase.
	c.Apply(Event{Kind: FailureSeen, Evidence: "subagent.start denied"})
	if c.Tried() != 0 {
		t.Fatalf("identical failure bumped tried to %d", c.Tried())
	}
	if c.State() != Investigating {
		t.Fatalf("state = %v, want Investigating", c.State())
	}
}

func TestRecoveredOnlyOnObservedOutcome(t *testing.T) {
	c := Open("c1", Operational)
	c.Apply(Event{Kind: FailureSeen, Evidence: "e1"})
	c.Apply(Event{Kind: RepairAttempted})
	// Attempting a repair is intermediate — must NOT be Recovered yet.
	if c.State() == Recovered {
		t.Fatal("repair attempted must not read Recovered before an outcome is observed")
	}
	c.Apply(Event{Kind: OutcomeObserved, Success: true, Evidence: "child completed"})
	if c.State() != Recovered {
		t.Fatalf("observed success = %v, want Recovered", c.State())
	}
}

func TestPolicyRefusalCannotBeRecoveredByRuntimeChange(t *testing.T) {
	c := Open("c1", PolicyRefusal)
	c.Apply(Event{Kind: FailureSeen, Evidence: "task refused by safety policy"})
	// A runtime-change "repair" on a policy refusal must be REFUSED (a refusal does
	// not authorize routing to a more permissive model).
	c.Apply(Event{Kind: RepairAttempted})
	if c.State() == Repairing || c.State() == Recovered {
		t.Fatalf("policy refusal must not enter a repair route, got %v", c.State())
	}
	if !c.Refused() {
		t.Fatal("the runtime-change attempt on a policy refusal should be recorded as refused")
	}
}

func TestSecondRepairFailureWithoutNewEvidenceBlocks(t *testing.T) {
	c := Open("c1", Operational)
	c.Apply(Event{Kind: FailureSeen, Evidence: "e1"})
	c.Apply(Event{Kind: RepairAttempted})
	c.Apply(Event{Kind: RepairFailed})
	c.Apply(Event{Kind: RepairAttempted})
	c.Apply(Event{Kind: RepairFailed}) // same failure, no new evidence
	if c.State() != Blocked {
		t.Fatalf("repeated repair failure without new evidence = %v, want Blocked", c.State())
	}
	if c.Blocker() == "" {
		t.Fatal("a blocked case must record a concrete blocker")
	}
}

func TestNewEvidenceUnblocks(t *testing.T) {
	c := Open("c1", Operational)
	c.Apply(Event{Kind: FailureSeen, Evidence: "e1"})
	c.Apply(Event{Kind: RepairAttempted})
	c.Apply(Event{Kind: RepairFailed})
	c.Apply(Event{Kind: RepairAttempted})
	c.Apply(Event{Kind: RepairFailed}) // -> Blocked
	if c.State() != Blocked {
		t.Fatal("expected Blocked")
	}
	// New evidence reopens investigation.
	c.Apply(Event{Kind: FailureSeen, Evidence: "e2-new"})
	if c.State() != Investigating {
		t.Fatalf("new evidence should reopen investigation, got %v", c.State())
	}
	if c.Blocker() != "" {
		t.Fatal("new evidence should clear the blocker")
	}
}
