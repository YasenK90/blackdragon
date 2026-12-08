package agent

// Completion-honesty gates, ported from Pojun's goal_gate.go under AGPL-3.0 and
// translated to English (original was Chinese-first).
//
// Two independent guards protect "the task is done":
//
//   - Severity floor: a goal whose text demands a real capability (RCE, getshell,
//     root, domain admin, …) cannot be closed by a negative fact or a low/medium
//     finding. This is additive to OG's provenance gate (prove_goal), which
//     proves the evidence is *real*; this proves it is *strong enough*.
//   - Per-criterion proofs: a goal that carries acceptance criteria must be
//     proved one criterion at a time, each by its own high/critical finding.
//
// goalCriteria lives here because it is the data half of the proofs gate.

import (
	"encoding/json"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// goalCriteria returns a goal's acceptance criteria from its payload, or nil when
// it has none. Accepts an English ";" or a full-width "；" as the separator.
// Empty entries are dropped and each entry is trimmed.
func goalCriteria(n *db.Node) []string {
	if n == nil {
		return nil
	}
	var p struct {
		Criteria string `json:"criteria"`
	}
	if err := json.Unmarshal(n.Payload, &p); err != nil {
		return nil
	}
	raw := strings.TrimSpace(p.Criteria)
	if raw == "" {
		return nil
	}
	// Normalise the full-width separator, then split.
	raw = strings.ReplaceAll(raw, "；", ";")
	var out []string
	for _, c := range strings.Split(raw, ";") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
