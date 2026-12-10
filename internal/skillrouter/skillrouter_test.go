package skillrouter

import "testing"

// The router names the ONE best skill for a task hint from free text, with an
// honest fallback (never force-fit). Deterministic: same input → same choice.

var docs = []Doc{
	{ID: "sql-injection-testing", Name: "SQL injection testing", Description: "Detect and exploit SQL injection in web parameters, forms and APIs."},
	{ID: "xss-testing", Name: "XSS testing", Description: "Find reflected, stored and DOM cross-site scripting in web applications."},
	{ID: "ad-privesc", Name: "Active Directory privilege escalation", Description: "Kerberoasting, ACL abuse and lateral movement in AD."},
	{ID: "cloud-security", Name: "Cloud security audit", Description: "Review AWS, GCP and Azure misconfigurations."},
}

func TestRoutePicksRelevantSkill(t *testing.T) {
	best, ok := Best("the login form looks injectable, test SQL injection in the parameter", docs)
	if !ok || best.ID != "sql-injection-testing" {
		t.Fatalf("best = %+v ok=%v, want sql-injection-testing", best, ok)
	}
}

func TestRouteNameOutranksDescription(t *testing.T) {
	// Hint matches the NAME of xss-testing strongly.
	best, ok := Best("xss testing on the comment field", docs)
	if !ok || best.ID != "xss-testing" {
		t.Fatalf("best = %+v ok=%v, want xss-testing", best, ok)
	}
}

func TestRouteAD(t *testing.T) {
	best, ok := Best("kerberoast the service accounts and move laterally in active directory", docs)
	if !ok || best.ID != "ad-privesc" {
		t.Fatalf("best = %+v ok=%v, want ad-privesc", best, ok)
	}
}

func TestRouteNoMatchFallsBack(t *testing.T) {
	// Nothing in the docs relates to "write a haiku".
	_, ok := Best("compose a haiku about autumn leaves", docs)
	if ok {
		t.Fatal("an unrelated hint must return ok=false, not force-fit")
	}
}

func TestRouteEmptyHintNoMatch(t *testing.T) {
	if _, ok := Best("", docs); ok {
		t.Fatal("empty hint must not match")
	}
	if _, ok := Best("the a an of to", docs); ok {
		t.Fatal("stopword-only hint must not match")
	}
}

func TestRouteDeterministic(t *testing.T) {
	hint := "test SQL injection"
	a, _ := Best(hint, docs)
	b, _ := Best(hint, docs)
	if a.ID != b.ID || a.Score != b.Score {
		t.Fatalf("non-deterministic: %+v vs %+v", a, b)
	}
}

func TestRouteTopN(t *testing.T) {
	m := Route("web application injection xss sql parameter", docs, 2)
	if len(m) != 2 {
		t.Fatalf("top 2 = %d matches", len(m))
	}
	if m[0].Score < m[1].Score {
		t.Fatal("matches must be sorted by score desc")
	}
}

func TestRequireFieldsFlagsUndescribed(t *testing.T) {
	if err := RequireFields(Doc{ID: "x", Name: "x"}); err == nil {
		t.Fatal("an undescribed skill must be flagged (not safely routable)")
	}
	if err := RequireFields(Doc{ID: "y", Name: "y", Description: "d"}); err != nil {
		t.Fatalf("a described skill must pass: %v", err)
	}
}

// A hyphenated hint word (a common vuln-name form: "SQL-Injection",
// "command-injection") must still route — the hyphen is a token boundary, not part
// of the token.
func TestRouteHyphenatedHint(t *testing.T) {
	if b, ok := Best("SQL-Injection in the parameter", docs); !ok || b.ID != "sql-injection-testing" {
		t.Fatalf("hyphenated hint did not route: %+v ok=%v", b, ok)
	}
}
