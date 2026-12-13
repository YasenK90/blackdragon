package programimport

import "testing"

// Normalize classifies a program's scope lines and REJECTS over-broad/garbage input
// (reporting each), never importing it as "everything". Exclusions pass through.

func TestNormalizeClassifiesScope(t *testing.T) {
	n := Normalize(Program{InScope: []string{
		"example.com", "10.0.0.0/8", "https://api.example.com/x", "*.example.com",
	}})
	want := map[string]string{
		"example.com":               "domain",
		"10.0.0.0/8":                "cidr",
		"https://api.example.com/x": "url",
		"*.example.com":             "domain",
	}
	if len(n.Scope) != 4 {
		t.Fatalf("scope = %d items, want 4: %+v", len(n.Scope), n.Scope)
	}
	for _, s := range n.Scope {
		if want[s.Value] != s.Kind {
			t.Errorf("%q kind=%q, want %q", s.Value, s.Kind, want[s.Value])
		}
	}
}

func TestNormalizeRejectsOverbroad(t *testing.T) {
	n := Normalize(Program{InScope: []string{"*", "*.", "*.*", "", "   "}})
	if len(n.Scope) != 0 {
		t.Fatalf("over-broad imported: %+v", n.Scope)
	}
	if len(n.Report) != 5 {
		t.Fatalf("each rejected line must be reported, got %v", n.Report)
	}
}

func TestNormalizePassesExclusions(t *testing.T) {
	n := Normalize(Program{Excluded: []string{" dev.example ", "", "*.skip.example"}})
	if len(n.Excluded) != 2 || n.Excluded[0] != "dev.example" {
		t.Fatalf("exclusions = %+v", n.Excluded)
	}
}

// An excluded host must not also appear in the in-scope set (reconciled).
func TestNormalizeReconcilesExclusionOutOfScope(t *testing.T) {
	n := Normalize(Program{InScope: []string{"dev.example", "prod.example"}, Excluded: []string{"dev.example"}})
	for _, s := range n.Scope {
		if s.Value == "dev.example" {
			t.Fatal("an excluded host is still in-scope")
		}
	}
	if len(n.Scope) != 1 || n.Scope[0].Value != "prod.example" {
		t.Fatalf("scope = %+v, want just prod.example", n.Scope)
	}
}

// ValidExclusion accepts exact hosts and *.suffix, rejects over-broad and
// non-host forms (URL, CIDR, bare *), so a pattern that would never match is
// refused at the API boundary.
func TestValidExclusion(t *testing.T) {
	good := []string{"example.com", "*.dev.example", "internal.example"}
	for _, g := range good {
		if !ValidExclusion(g) {
			t.Errorf("ValidExclusion(%q) = false, want true", g)
		}
	}
	bad := []string{"", "*", "*.", "*.*", "http://x", "10.0.0.0/8", "*.com"}
	for _, b := range bad {
		if ValidExclusion(b) {
			t.Errorf("ValidExclusion(%q) = true, want false", b)
		}
	}
}
