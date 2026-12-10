package skillimport

import "testing"

// The importer must select only licence-allowlisted skills and skip anything with
// unknown or noncommercial provenance. These are the safety-critical tests.

var fixtureManifest = []ManifestRow{
	{Category: "web-exploit", Skill: "sqli", Repo: "good/mit-repo", Tier: "elite", CollectionDir: "web-exploit/sqli"},
	{Category: "web-exploit", Skill: "xss", Repo: "good/apache-repo", Tier: "elite", CollectionDir: "web-exploit/xss"},
	{Category: "ad-attacks", Skill: "kerb", Repo: "unknown/repo", Tier: "elite", CollectionDir: "ad-attacks/kerb"},
	{Category: "c2", Skill: "c2x", Repo: "nc/noncommercial", Tier: "elite", CollectionDir: "c2/c2x"},
	{Category: "recon", Skill: "r1", Repo: "good/mit-repo", Tier: "thin", CollectionDir: "recon/r1"},
}
var fixtureLic = map[string]string{
	"good/mit-repo":     "MIT",
	"good/apache-repo":  "Apache-2.0",
	"unknown/repo":      "", // unknown -> excluded
	"nc/noncommercial":  "PolyForm-Noncommercial-1.0",
}

func TestSelectExcludesUnknownAndNoncommercial(t *testing.T) {
	got := Select(fixtureManifest, fixtureLic, Allowlist{"MIT": true, "Apache-2.0": true}, nil)
	repos := map[string]bool{}
	for _, im := range got {
		repos[im.Repo] = true
	}
	if repos["unknown/repo"] {
		t.Error("an unknown-licence repo must be excluded")
	}
	if repos["nc/noncommercial"] {
		t.Error("a noncommercial-licence repo must be excluded")
	}
	if !repos["good/mit-repo"] || !repos["good/apache-repo"] {
		t.Errorf("allowlisted repos must be selected, got %+v", got)
	}
}

func TestSelectTierCap(t *testing.T) {
	// thin:0 cap drops the thin-tier skill even though its licence is fine.
	got := Select(fixtureManifest, fixtureLic, Allowlist{"MIT": true, "Apache-2.0": true}, map[string]int{"thin": 0})
	for _, im := range got {
		if im.Skill == "r1" {
			t.Fatal("thin tier capped at 0 must drop r1")
		}
	}
}

func TestSelectDeterministic(t *testing.T) {
	a := Select(fixtureManifest, fixtureLic, Allowlist{"MIT": true}, nil)
	b := Select(fixtureManifest, fixtureLic, Allowlist{"MIT": true}, nil)
	if len(a) != len(b) {
		t.Fatal("non-deterministic length")
	}
	for i := range a {
		if a[i].Skill != b[i].Skill {
			t.Fatalf("non-deterministic order at %d: %s vs %s", i, a[i].Skill, b[i].Skill)
		}
	}
}
