package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// report_finding must hand the recorded finding to ObserveFinding when a wedge is
// wired (nil = no-op). This pins the live seam the server attaches.
func TestReportFindingCallsObserveFinding(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	task, err := d.CreateTaskWithOptions("obs", "exercise observe-finding", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	s := d.Exploration(task.ExplorationID)
	tsx := NewToolSet(s, "worker")
	tsx.SetTaskID(task.ID)

	old := ObserveFinding
	defer func() { ObserveFinding = old }()
	var got *FindingObservation
	ObserveFinding = func(o FindingObservation) { got = &o }

	raw, _ := json.Marshal(map[string]any{
		"vulnclass": "sqli", "severity": "high", "summary": "injectable login parameter",
	})
	res := callGuardTool(t, tsx.addFinding(), string(raw))
	if res.IsError {
		t.Fatalf("report_finding errored: %q", res.Flatten())
	}
	if got == nil {
		t.Fatal("ObserveFinding was not called for a recorded finding")
	}
	if got.Severity != "high" || got.Claim == "" {
		t.Fatalf("observation = %+v", got)
	}
}

var _ = context.Background
