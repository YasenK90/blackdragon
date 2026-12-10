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
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/blackdragon/blackdragon/db"
	actool "github.com/Autumn-27/norma/tool"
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

// capabilityGoalTerms are the phrases that mean a goal demands a real
// high-impact outcome, not a yes/no existence check. Multi-character phrases are
// matched as substrings; the short token "rce" is matched on a word boundary
// (capabilityGoalWordRe) so "resource"/"source"/"commerce" do not trip it.
var capabilityGoalTerms = []string{
	"remote code execution", "command execution", "code execution",
	"getshell", "get a shell", "webshell", "reverse shell", "bounce shell",
	"control of", "take over", "domain admin", "domain administrator",
	"root权限", "root access", "root on", "administrator privileges",
	"privilege escalation", "privesc", "escalate to",
	"foothold", "sensitive data", "data exfiltration", "exfiltrate",
	"high-risk data", "unauthorized access", "unauthorized disclosure",
	"敏感信息泄露", "提权", "控制权",
}

// capabilityGoalWordRe matches short capability tokens as whole words only.
var capabilityGoalWordRe = regexp.MustCompile(`\brce\b`)

// capabilityGoalNegativePhrases mark a goal as "confirm whether X exists" rather
// than "obtain X". Such goals may be proved by a negative fact; they are exempt
// from the severity floor.
var capabilityGoalNegativePhrases = []string{
	"whether", "check if", "check whether", "test if", "probe for",
	"confirm if", "confirm whether", "exists", "is present", "is reachable",
	"是否存在", "是否可", "排查", "探测",
}

// goalRequiresCapabilityEvidence reports whether a goal's text demands a real
// capability outcome rather than a yes/no existence check.
func goalRequiresCapabilityEvidence(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" {
		return false
	}
	for _, neg := range capabilityGoalNegativePhrases {
		if strings.Contains(t, neg) {
			return false
		}
	}
	for _, term := range capabilityGoalTerms {
		if strings.Contains(t, term) {
			return true
		}
	}
	// Short tokens matched on a word boundary, so "resource"/"source" don't count.
	return capabilityGoalWordRe.MatchString(t)
}

// goalText extracts the human-readable text from a goal node payload.
func goalText(n *db.Node) string {
	if n == nil {
		return ""
	}
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(n.Payload, &p)
	return p.Text
}

// findingSeverity extracts a finding node's severity from its payload.
func findingSeverity(n *db.Node) string {
	if n == nil || n.Kind != db.KindFinding {
		return ""
	}
	var p struct {
		Severity string `json:"severity"`
	}
	_ = json.Unmarshal(n.Payload, &p)
	return strings.ToLower(strings.TrimSpace(p.Severity))
}

// capabilityEvidenceError returns a non-empty message when a capability goal is
// being proved by evidence that cannot demonstrate the claimed capability, or ""
// when the evidence is acceptable (including for exempt existence goals).
func capabilityEvidenceError(goal, evidence *db.Node) string {
	if !goalRequiresCapabilityEvidence(goalText(goal)) {
		return ""
	}
	if evidence == nil || evidence.Kind != db.KindFinding {
		return "this goal requires a real capability/high-impact outcome (RCE, shell, control, sensitive data); " +
			"the evidence must be a high/critical finding node. A plain fact — including a negative result like " +
			"\"no entry found\" — cannot prove such a goal. Record a verifiable high/critical finding first, then " +
			"link it with prove_goal."
	}
	sev := findingSeverity(evidence)
	if sev != db.SeverityHigh && sev != db.SeverityCritical {
		return "this goal requires a real capability/high-impact outcome, but the linked finding's severity is " +
			"\"" + sev + "\"; capability goals must be proved by a high/critical finding. A low/medium informational " +
			"finding is not enough."
	}
	return ""
}

// proofItem is one criterion→evidence pair supplied to prove_goal.
type proofItem struct {
	Criterion  string          `json:"criterion"`
	EvidenceID json.RawMessage `json:"evidence_id"`
}

// proveGoalByCriteria enforces the per-criterion proofs gate: the goal carries
// criteria, so prove_goal must supply one proof per criterion, each backed by a
// high/critical finding node of this task, and only then may the goal be marked
// met. The proofs are appended to the goal payload (jsonb merge). Ported from
// Pojun's proveGoal criteria branch; messages translated to English.
func (t *ToolSet) proveGoalByCriteria(ctx context.Context, goal int64, criteria []string, proofs []proofItem) (actool.Result, error) {
	if len(proofs) < len(criteria) {
		return actool.Errorf(fmt.Sprintf("goal %d has %d criteria but only %d proof(s) were supplied. Supply one proof per criterion, each with a high/critical finding node as evidence: %s", goal, len(criteria), len(proofs), strings.Join(criteria, "; "))), nil
	}
	byCriterion := make(map[string]int64, len(proofs))
	for _, p := range proofs {
		byCriterion[strings.TrimSpace(p.Criterion)] = pid(p.EvidenceID)
	}
	type goalProof struct {
		Criterion  string `json:"criterion"`
		EvidenceID int64  `json:"evidence_id"`
		Severity   string `json:"severity"`
	}
	list := make([]goalProof, 0, len(criteria))
	for i, c := range criteria {
		evID, ok := byCriterion[c]
		if !ok || evID == 0 {
			return actool.Errorf(fmt.Sprintf("goal %d: criterion %d (%q) has no proof; every criterion needs its own high/critical finding node as evidence.", goal, i+1, c)), nil
		}
		evNode, err := t.ts.GetNode(evID)
		if err != nil || evNode == nil || evNode.Kind != db.KindFinding {
			return actool.Errorf(fmt.Sprintf("goal %d: proof for criterion %d (%q) must be a finding node of this task.", goal, i+1, c)), nil
		}
		sev := findingSeverity(evNode)
		if sev != db.SeverityHigh && sev != db.SeverityCritical {
			return actool.Errorf(fmt.Sprintf("goal %d: proof for criterion %d (%q) has severity %q; each proof must be a high/critical finding.", goal, i+1, c, sev)), nil
		}
		// The same server-side provenance check the single-evidence path applies.
		check, err := t.ts.VerifyFindingProofForNode(ctx, evNode.ID, t.trafficProofChecker)
		if err != nil {
			return actool.Errorf(fmt.Sprintf("prove_goal refused (fail-closed): proof for criterion %d (%q) verification unavailable (%v). Goal %d stays open.", i+1, c, err, goal)), nil
		}
		if !check.Proven {
			return actool.Errorf(fmt.Sprintf("prove_goal refused: proof for criterion %d (%q) cannot close goal %d (%s). Bind verified traffic to that finding first. Goal %d stays open.", i+1, c, goal, check.Reason, goal)), nil
		}
		if triage := findingPayloadStatus(evNode); findingTriageBlocksGoal(triage) {
			return actool.Errorf(fmt.Sprintf("prove_goal refused: proof for criterion %d (%q) is a %q finding, which never proves a goal. Goal %d stays open.", i+1, c, triage, goal)), nil
		}
		list = append(list, goalProof{Criterion: c, EvidenceID: evID, Severity: sev})
	}
	// Persist proofs first, then mark met: if the write fails the goal stays open
	// rather than reading met with no recorded proof.
	if err := t.ts.MergeGoalPayload(goal, map[string]any{"proofs": list}); err != nil {
		return actool.Errorf(fmt.Sprintf("prove_goal refused: recording proofs for goal %d failed (%v); the goal stays open.", goal, err)), nil
	}
	_ = t.ts.SetNodeState(goal, "met")
	return t.finishGoalCompletion(goal)
}

// finishGoalCompletion runs the "are all goals met?" check that both prove_goal
// paths share, so the task completes automatically on the last goal.
func (t *ToolSet) finishGoalCompletion(goal int64) (actool.Result, error) {
	if goals, err := t.ts.ListByKind(db.KindGoal, 1000); err == nil && len(goals) > 0 {
		allMet := true
		for _, g := range goals {
			if g.State != "met" {
				allMet = false
				break
			}
		}
		if allMet {
			t.GoalMet = true
			t.Reason = fmt.Sprintf("all %d goals are met (last triggered by goal %d)", len(goals), goal)
			return actool.Text(fmt.Sprintf("goal %d marked met; all goals of this task are met — the task is automatically judged complete", goal)), nil
		}
	}
	return actool.Text(fmt.Sprintf("goal %d marked met", goal)), nil
}
