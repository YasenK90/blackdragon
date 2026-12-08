package db

import (
	"encoding/json"
	"testing"
)

// MergeGoalPayload merges fields into a goal's payload (jsonb ||) so a write that
// records proofs cannot drop the criteria or text already there, and a later
// merge cannot drop the proofs. Needs Postgres; skips otherwise.

func TestMergeGoalPayloadPreservesExistingKeys(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	expID, err := d.CreateExploration("merge test", "merge goal payload")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, expID) })
	es := d.Exploration(expID)

	goal, err := es.AddGoal(map[string]any{"text": "get admin", "criteria": "read; extract"}, "human")
	if err != nil {
		t.Fatal(err)
	}

	// First merge records proofs.
	if err := es.MergeGoalPayload(goal, map[string]any{"proofs": []any{map[string]any{"criterion": "read", "severity": "high"}}}); err != nil {
		t.Fatal(err)
	}
	// Second merge adds a different field; the proofs and criteria must survive.
	if err := es.MergeGoalPayload(goal, map[string]any{"verdict": "met"}); err != nil {
		t.Fatal(err)
	}

	n, err := es.GetNode(goal)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(n.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p["text"] != "get admin" {
		t.Errorf("text lost after merge: %v", p["text"])
	}
	if p["criteria"] != "read; extract" {
		t.Errorf("criteria lost after merge: %v", p["criteria"])
	}
	if _, ok := p["proofs"]; !ok {
		t.Errorf("proofs dropped by a later merge: %v", p)
	}
	if p["verdict"] != "met" {
		t.Errorf("second merge key missing: %v", p["verdict"])
	}
}

func TestMergeGoalPayloadOnlyTouchesGoals(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	expID, err := d.CreateExploration("merge guard", "merge must not touch non-goals")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, expID) })
	es := d.Exploration(expID)

	intent, err := es.AddIntent(map[string]any{"summary": "x"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	if err := es.MergeGoalPayload(intent, map[string]any{"proofs": []any{}}); err == nil {
		t.Fatal("MergeGoalPayload must refuse a non-goal node")
	}
}
