package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/skill"
)

// route_skill names the one best visible skill for a text hint, the way redcat's
// router picks a technique. Deterministic, no model call, honest fallback.

func newTestRegistry() *skill.Registry {
	r := skill.NewRegistry()
	r.Add(skill.Skill{Name: "sql-injection-testing", Description: "Detect and exploit SQL injection in web parameters and forms."})
	r.Add(skill.Skill{Name: "xss-testing", Description: "Find reflected, stored and DOM cross-site scripting."})
	r.Add(skill.Skill{Name: "cloud-security", Description: "Review AWS, GCP and Azure misconfigurations."})
	return r
}

func TestRouteSkillToolPicksRelevant(t *testing.T) {
	reg := newTestRegistry()
	tool := routeSkillTool(reg)
	raw, _ := json.Marshal(map[string]string{"hint": "the parameter is injectable, test SQL injection"})
	res, err := tool.Call(context.Background(), raw, nil)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	out := res.Flatten()
	if res.IsError {
		t.Fatalf("route_skill errored: %q", out)
	}
	if !strings.Contains(out, "sql-injection-testing") {
		t.Fatalf("expected sql-injection-testing, got %q", out)
	}
}

func TestRouteSkillToolFallsBack(t *testing.T) {
	reg := newTestRegistry()
	tool := routeSkillTool(reg)
	raw, _ := json.Marshal(map[string]string{"hint": "compose a haiku about autumn"})
	res, err := tool.Call(context.Background(), raw, nil)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	// No match must be an explicit "no skill matched", not a forced pick and not an error.
	if res.IsError {
		t.Fatalf("no-match should not be an error: %q", res.Flatten())
	}
	if !strings.Contains(strings.ToLower(res.Flatten()), "no skill") {
		t.Fatalf("expected a no-match notice, got %q", res.Flatten())
	}
}
