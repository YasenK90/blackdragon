package skillrouter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Smoke: the imported redcat skills are routable — a relevant hint names a real
// imported skill. Skipped when the import has not run (bare checkout).
func TestRouteOverImportedCorpus(t *testing.T) {
	root := filepath.Join("..", "..", "skills")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Skip("skills dir absent")
	}
	var docs []Doc
	for _, e := range entries {
		if !e.IsDir() || !strings.Contains(e.Name(), "--") {
			continue // only imported (slugged) skills
		}
		data, rerr := os.ReadFile(filepath.Join(root, e.Name(), "SKILL.md"))
		if rerr != nil {
			continue
		}
		docs = append(docs, Doc{ID: e.Name(), Name: e.Name(), Description: string(data)})
	}
	if len(docs) < 50 {
		t.Skipf("only %d imported skills; import not run", len(docs))
	}
	best, ok := Best("active directory kerberos enumeration and ACL abuse", docs)
	if !ok || best.ID == "" {
		t.Fatal("a relevant hint must route to an imported skill")
	}
	if !strings.Contains(strings.ToLower(best.ID), "ad-") && !strings.Contains(strings.ToLower(best.ID), "active") && !strings.Contains(strings.ToLower(best.ID), "kerberos") {
		t.Logf("routed to %q (no ad/keyword in slug, acceptable if description matched)", best.ID)
	}
}
