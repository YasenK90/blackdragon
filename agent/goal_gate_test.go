package agent

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

func findingNodeWith(t *testing.T, payload map[string]any) *db.Node {
	t.Helper()
	n := goalNodeWith(t, payload) // helper marshals payload
	n.Kind = db.KindFinding
	return n
}

func TestGoalRequiresCapabilityEvidence(t *testing.T) {
	capable := []string{
		"obtain RCE on the app server",
		"get a shell on the host",
		"escalate to domain admin",
		"achieve root on db01",
		"get Domain Admin credentials",
		"establish a foothold in the internal network",
	}
	for _, s := range capable {
		if !goalRequiresCapabilityEvidence(s) {
			t.Errorf("%q should require capability evidence", s)
		}
	}
	existence := []string{
		"check if SSRF exists on the upload endpoint",
		"probe for an exposed admin panel",
		"whether the API leaks version info",
		"test if IDOR is reachable",
		"enumerate endpoints",
	}
	for _, s := range existence {
		if goalRequiresCapabilityEvidence(s) {
			t.Errorf("%q is an existence check and must be exempt from the floor", s)
		}
	}
}

func TestCapabilityEvidenceErrorRejectsNonFinding(t *testing.T) {
	goal := goalNodeWith(t, map[string]any{"text": "obtain RCE"})
	fact := goalNodeWith(t, map[string]any{"text": "no entry found"}) // KindFact
	fact.Kind = db.KindFact
	if got := capabilityEvidenceError(goal, fact); got == "" {
		t.Fatal("a fact must not prove a capability goal")
	}
}

func TestCapabilityEvidenceErrorRequiresHighOrCritical(t *testing.T) {
	goal := goalNodeWith(t, map[string]any{"text": "obtain RCE"})
	for _, sev := range []string{"low", "medium"} {
		ev := findingNodeWith(t, map[string]any{"severity": sev})
		if got := capabilityEvidenceError(goal, ev); got == "" {
			t.Errorf("severity %q must be refused for a capability goal", sev)
		}
	}
	for _, sev := range []string{"high", "critical"} {
		ev := findingNodeWith(t, map[string]any{"severity": sev})
		if got := capabilityEvidenceError(goal, ev); got != "" {
			t.Errorf("severity %q must be accepted for a capability goal, got %q", sev, got)
		}
	}
}

func TestCapabilityEvidenceErrorExemptForExistenceGoal(t *testing.T) {
	goal := goalNodeWith(t, map[string]any{"text": "check if SSRF exists"})
	ev := findingNodeWith(t, map[string]any{"severity": "low"})
	if got := capabilityEvidenceError(goal, ev); got != "" {
		t.Fatalf("an existence goal must not be gated, got %q", got)
	}
}

func TestFindingSeverityReadsPayload(t *testing.T) {
	n := findingNodeWith(t, map[string]any{"severity": " Critical "})
	if got := findingSeverity(n); got != "critical" {
		t.Fatalf("findingSeverity = %q, want critical (trimmed+lowered)", got)
	}
	if got := findingSeverity(&db.Node{Kind: db.KindGoal}); !strings.EqualFold(got, "") {
		t.Fatalf("findingSeverity of a non-finding = %q, want empty", got)
	}
}

// End-to-end: prove_goal refuses a capability goal proved by a low-severity
// finding and accepts it with a high/critical one, and leaves existence goals
// ungated. Reuses the guards test helpers (needs Postgres).
func TestProveGoalEnforcesSeverityFloor(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	task, err := d.CreateTaskWithOptions("severity floor", "exercise the capability floor", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	s := d.Exploration(task.ExplorationID)

	rawURL := "https://floor.example.test/api/x"
	asset := seedFindingAsset(t, d, task, rawURL)
	// seedWithSeverity records a proven finding at a chosen severity by seeding it
	// with "high" and then rewriting the row + node payload severity.
	seedWithSeverity := func(sev string) *db.RecordedFinding {
		rec := seedProvenFinding(t, d, task, "sf-"+sev, rawURL, []int64{asset})
		if sev != "high" {
			if _, err := d.Exec(`UPDATE findings SET severity=$1 WHERE id=$2`, sev, rec.FindingID); err != nil {
				t.Fatalf("update finding severity: %v", err)
			}
			payload, _ := json.Marshal(map[string]any{"vulnclass": "sqli", "name": "Users dump", "severity": sev, "summary": "x"})
			if _, err := d.Exec(`UPDATE exploration_nodes SET payload=$1 WHERE id=$2`, string(payload), rec.NodeID); err != nil {
				t.Fatalf("update finding node payload: %v", err)
			}
		}
		return rec
	}

	low := seedWithSeverity("low")
	high := seedWithSeverity("high")

	capGoal := addGuardNode(t, s, db.KindGoal, map[string]any{"text": "obtain RCE on the app"}, "open")
	existGoal := addGuardNode(t, s, db.KindGoal, map[string]any{"text": "check if SQL injection exists in api/x"}, "open")

	tsx := NewToolSet(s, "planner")
	tsx.SetTrafficProofChecker(func(_ context.Context, id string) (bool, error) { return strings.HasPrefix(id, "sf-"), nil })
	prove := func(goal, ev int64) (bool, string) {
		raw := `{"goal_id":` + strconv.FormatInt(goal, 10) + `,"evidence_id":` + strconv.FormatInt(ev, 10) + `,"reason":"x"}`
		r := callGuardTool(t, tsx.proveGoal(), raw)
		return r.IsError, r.Flatten()
	}

	if isErr, msg := prove(capGoal, low.NodeID); !isErr || !strings.Contains(msg, "high/critical") {
		t.Fatalf("low-severity proof of a capability goal must be refused, got isErr=%v %q", isErr, msg)
	}
	if st := nodeState(t, s, capGoal); st != "open" {
		t.Fatalf("capability goal state %q after refused proof, want open", st)
	}
	if isErr, msg := prove(capGoal, high.NodeID); isErr {
		t.Fatalf("high-severity proof must be accepted, got %q", msg)
	}
	if isErr, msg := prove(existGoal, low.NodeID); isErr {
		t.Fatalf("existence goal must accept a low finding, got %q", msg)
	}
}

// End-to-end: a goal carrying criteria cannot be marked met until every criterion
// has its own high/critical finding proof; missing or weak proofs are refused and
// the goal stays open. The proofs round-trip into the goal payload.
func TestProveGoalRequiresPerCriterionProofs(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	task, err := d.CreateTaskWithOptions("criteria proofs", "exercise per-criterion proofs", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	s := d.Exploration(task.ExplorationID)

	rawURL := "https://crit.example.test/api/x"
	asset := seedFindingAsset(t, d, task, rawURL)
	mk := func(id, sev string) *db.RecordedFinding {
		rec := seedProvenFinding(t, d, task, id, rawURL, []int64{asset})
		if sev != "high" {
			_, _ = d.Exec(`UPDATE findings SET severity=$1 WHERE id=$2`, sev, rec.FindingID)
			payload, _ := json.Marshal(map[string]any{"vulnclass": "sqli", "name": "F", "severity": sev, "summary": "x"})
			_, _ = d.Exec(`UPDATE exploration_nodes SET payload=$1 WHERE id=$2`, string(payload), rec.NodeID)
		}
		return rec
	}
	lowF := mk("cp-low", "low")
	highA := mk("cp-a", "high")
	highB := mk("cp-b", "critical")

	goal := addGuardNode(t, s, db.KindGoal, map[string]any{
		"text":     "extract sensitive data from the admin console",
		"criteria": "log into the admin panel; dump the users table",
	}, "open")

	tsx := NewToolSet(s, "planner")
	tsx.SetTrafficProofChecker(func(_ context.Context, id string) (bool, error) { return strings.HasPrefix(id, "cp-"), nil })
	call := func(raw string) (bool, string) { r := callGuardTool(t, tsx.proveGoal(), raw); return r.IsError, r.Flatten() }

	// Only one proof for two criteria: refused, names the missing criterion.
	if isErr, msg := call(`{"goal_id":` + strconv.FormatInt(goal, 10) + `,"proofs":[{"criterion":"log into the admin panel","evidence_id":` + strconv.FormatInt(highA.NodeID, 10) + `}]}`); !isErr || !strings.Contains(msg, "dump the users table") {
		t.Fatalf("missing proof must be refused naming the gap, got isErr=%v %q", isErr, msg)
	}
	if st := nodeState(t, s, goal); st != "open" {
		t.Fatalf("goal state %q after missing proof, want open", st)
	}
	// Two proofs but one low severity: refused.
	if isErr, msg := call(`{"goal_id":` + strconv.FormatInt(goal, 10) + `,"proofs":[` +
		`{"criterion":"log into the admin panel","evidence_id":` + strconv.FormatInt(lowF.NodeID, 10) + `},` +
		`{"criterion":"dump the users table","evidence_id":` + strconv.FormatInt(highB.NodeID, 10) + `}]}`); !isErr || !strings.Contains(msg, "high/critical") {
		t.Fatalf("low-severity proof must be refused, got isErr=%v %q", isErr, msg)
	}
	// Two high/critical proofs: met, and proofs persisted.
	if isErr, msg := call(`{"goal_id":` + strconv.FormatInt(goal, 10) + `,"proofs":[` +
		`{"criterion":"log into the admin panel","evidence_id":` + strconv.FormatInt(highA.NodeID, 10) + `},` +
		`{"criterion":"dump the users table","evidence_id":` + strconv.FormatInt(highB.NodeID, 10) + `}]}`); isErr {
		t.Fatalf("complete high/critical proofs must be accepted, got %q", msg)
	}
	if st := nodeState(t, s, goal); st != "met" {
		t.Fatalf("goal state %q after complete proofs, want met", st)
	}
	n, _ := s.GetNode(goal)
	var p map[string]any
	_ = json.Unmarshal(n.Payload, &p)
	if _, ok := p["proofs"]; !ok {
		t.Fatalf("proofs not persisted on the goal: %v", p)
	}
}

// Regression: a bare "rce" substring matched in ordinary words (resource, source,
// commerce) must NOT make a recon goal a capability goal — that would falsely
// require high/critical evidence and could block legitimate tasks.
func TestCapabilityMatcherNoSubstringFalsePositive(t *testing.T) {
	recon := []string{
		"review the resource inventory of the target",
		"enumerate the source code repositories",
		"assess commerce endpoints",
	}
	for _, s := range recon {
		if goalRequiresCapabilityEvidence(s) {
			t.Errorf("%q is recon but matched a capability term (substring false positive)", s)
		}
	}
}
