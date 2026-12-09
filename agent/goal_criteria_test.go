package agent

import (
	"encoding/json"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// goalCriteria reads a goal node's acceptance criteria from its payload. A goal
// without criteria returns nil (the goal closes on a single proof, as before);
// a goal with criteria returns each trimmed, non-empty entry, so prove_goal can
// require one proof per criterion. Accepts an English ";" or a full-width "；".

func goalNodeWith(t *testing.T, payload map[string]any) *db.Node {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return &db.Node{Kind: db.KindGoal, Payload: raw}
}

func TestGoalCriteriaParsing(t *testing.T) {
	n := goalNodeWith(t, map[string]any{
		"text":     "obtain admin access",
		"criteria": "read the admin panel; extract at least one user; disable a test account",
	})
	got := goalCriteria(n)
	want := []string{"read the admin panel", "extract at least one user", "disable a test account"}
	if len(got) != len(want) {
		t.Fatalf("criteria = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("criteria[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestGoalCriteriaAbsent(t *testing.T) {
	if got := goalCriteria(goalNodeWith(t, map[string]any{"text": "just recon"})); got != nil {
		t.Fatalf("goal without criteria returned %v, want nil", got)
	}
}

func TestGoalCriteriaDropsEmptyAndTrims(t *testing.T) {
	n := goalNodeWith(t, map[string]any{"criteria": "  a ;; b ；c  "})
	got := goalCriteria(n)
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("criteria = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("criteria[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestGoalCriteriaNilNode(t *testing.T) {
	if got := goalCriteria(nil); got != nil {
		t.Fatalf("nil node returned %v, want nil", got)
	}
}
