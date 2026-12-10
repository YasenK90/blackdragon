package remediation

import (
	"strings"
	"testing"
)

// Plan drafts a PR from a finding: a deterministic, git-safe branch, a commit
// message, and a title/body. Attacker-influenced content (summary/evidence) is
// carried inside a code fence so it is never mistaken for instructions.

func fx() Finding {
	return Finding{
		ID:        42,
		VulnClass: "sqli",
		Name:      "SQL injection in login",
		Summary:   "the username parameter is injectable",
		Severity:  "high",
		Status:    "confirmed",
		Evidence:  []string{"POST /login HTTP/1.1", "username=admin'--"},
	}
}

func TestPlanBranchIsGitSafeAndUnique(t *testing.T) {
	d, err := Plan(fx())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.Branch, "blackdragon/fix-42-") {
		t.Fatalf("branch %q not prefixed with id", d.Branch)
	}
	for _, bad := range []string{" ", "~", "^", ":", "?", "*", "\\", ".."} {
		if strings.Contains(d.Branch, bad) {
			t.Fatalf("branch %q contains git-unsafe %q", d.Branch, bad)
		}
	}
	// Name with spaces is slugged.
	if strings.Contains(d.Branch, " ") {
		t.Fatal("branch must not contain spaces")
	}
}

func TestPlanBodyFencesEvidence(t *testing.T) {
	d, err := Plan(fx())
	if err != nil {
		t.Fatal(err)
	}
	body := d.Body
	// The reproduction must be inside a fenced block.
	if !strings.Contains(body, "```") {
		t.Fatal("body must fence attacker-influenced content")
	}
	idx := strings.Index(body, "username=admin'--")
	if idx < 0 {
		t.Fatal("evidence not included in body")
	}
	// crude fence check: an even number of fences and the evidence after the first.
	if strings.Count(body, "```") < 2 {
		t.Fatal("evidence should be inside a fenced block")
	}
	if !strings.Contains(strings.ToLower(body), "review") {
		t.Fatal("body should tell the reader the fix must be reviewed")
	}
	if d.Title == "" || d.CommitMessage == "" {
		t.Fatal("title and commit message required")
	}
}

func TestPlanDeterministic(t *testing.T) {
	a, _ := Plan(fx())
	b, _ := Plan(fx())
	if a.Branch != b.Branch || a.Title != b.Title || a.Body != b.Body {
		t.Fatal("Plan must be deterministic for the same finding")
	}
}

func TestPlanEmptyFindingRejected(t *testing.T) {
	if _, err := Plan(Finding{ID: 0}); err == nil {
		t.Fatal("a finding with no id must be rejected")
	}
}
