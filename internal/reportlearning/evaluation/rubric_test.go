package evaluation

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

func cloneRubric(r Rubric) Rubric {
	out := r
	out.Criteria = make([]Criterion, len(r.Criteria))
	for i, c := range r.Criteria {
		out.Criteria[i] = c
		out.Criteria[i].Values = append([]string(nil), c.Values...)
	}
	return out
}

func TestRubricDigestIsStable(t *testing.T) {
	base := fixtureRubric()
	digest := base.Digest()

	if digest != base.Digest() {
		t.Fatalf("digest changed between calls on the same rubric")
	}
	if digest != cloneRubric(base).Digest() {
		t.Fatalf("digest changed for a structurally equal rubric")
	}
	if len(digest) != 64 {
		t.Fatalf("digest %q is %d chars, want 64 hex chars", digest, len(digest))
	}

	mutations := []struct {
		name   string
		mutate func(*Rubric)
	}{
		{"revision", func(r *Rubric) { r.Revision = "test-rubric-2" }},
		{"criterion ID", func(r *Rubric) { r.Criteria[1].ID = "unsupported-claims-v2" }},
		{"criterion title", func(r *Rubric) { r.Criteria[1].Title = "Unsupported claims (revised)" }},
		{"criterion type", func(r *Rubric) { r.Criteria[1].Type = CriterionText }},
		{"criterion values", func(r *Rubric) { r.Criteria[2].Values[0] = "solid" }},
		{"criterion required", func(r *Rubric) { r.Criteria[3].Required = true }},
		{"added criterion", func(r *Rubric) {
			r.Criteria = append(r.Criteria, Criterion{
				ID: "severity-consistent", Title: "Severity matches evidence", Type: CriterionBoolean, Required: true,
			})
		}},
		{"reordered criteria", func(r *Rubric) {
			r.Criteria[0], r.Criteria[1] = r.Criteria[1], r.Criteria[0]
		}},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			mutated := cloneRubric(base)
			tc.mutate(&mutated)
			if got := mutated.Digest(); got == digest {
				t.Errorf("digest unchanged after mutating %s; digest must bind every field", tc.name)
			}
		})
	}
}

func TestRubricCriterionLookup(t *testing.T) {
	r := fixtureRubric()
	c, ok := r.Criterion("summary-present")
	if !ok || c.ID != "summary-present" || c.Type != CriterionBoolean {
		t.Fatalf("Criterion returned (%+v, %v), want the boolean criterion", c, ok)
	}
	if _, ok := r.Criterion("not-in-rubric"); ok {
		t.Fatalf("Criterion claimed an undeclared criterion exists")
	}
}

// reviewDowngradeRuleIDs are the stable IDs from review/rubric.go. They are
// copied, not imported: this test asserts the report rubric stays a separate
// vocabulary rather than reusing the finding downgrade vocabulary.
var reviewDowngradeRuleIDs = []string{
	"spa-200",
	"differential",
	"stored-not-executed",
	"served-not-run",
	"public-key",
	"sentry-dsn",
	"next-public",
	"demo-disclaimer",
	"example-disclaimer",
}

// forbiddenImports are packages the reporting evaluation must stay independent
// of: the finding reviewer, execution/rendering layers, and the network.
var forbiddenImports = []string{
	"github.com/blackdragon/blackdragon/review",
	"github.com/blackdragon/blackdragon/agent",
	"github.com/blackdragon/blackdragon/tools",
	"github.com/blackdragon/blackdragon/report",
	"github.com/blackdragon/blackdragon/server",
	"net/http",
}

func TestRubricIsSeparateFromFindingRubric(t *testing.T) {
	// Parse this package's own non-test sources and assert none imports review or
	// the other execution/rendering layers.
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package directory: %v", err)
	}
	parsed := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		parsed++
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import %s in %s: %v", imp.Path.Value, name, err)
			}
			for _, forbidden := range forbiddenImports {
				if path == forbidden || strings.HasPrefix(path, forbidden+"/") {
					t.Errorf("%s imports %q; the report evaluator must not depend on it", name, path)
				}
			}
		}
	}
	if parsed == 0 {
		t.Fatal("parsed no source files; the separation assertion would pass vacuously")
	}

	// The report rubric's criterion IDs must be disjoint from the finding
	// downgrade rule IDs, so a report verdict can never be confused with a
	// finding review rule.
	reviewIDs := make(map[string]bool, len(reviewDowngradeRuleIDs))
	for _, id := range reviewDowngradeRuleIDs {
		reviewIDs[id] = true
	}
	seen := make(map[string]bool, len(DefaultRubric.Criteria))
	for _, c := range DefaultRubric.Criteria {
		if reviewIDs[c.ID] {
			t.Errorf("criterion ID %q is also a review downgrade rule ID", c.ID)
		}
		if seen[c.ID] {
			t.Errorf("criterion ID %q appears twice in the report rubric", c.ID)
		}
		seen[c.ID] = true
	}
	if len(DefaultRubric.Criteria) == 0 {
		t.Fatal("DefaultRubric has no criteria; the disjointness check is vacuous")
	}
}
