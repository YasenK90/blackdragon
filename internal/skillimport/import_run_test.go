package skillimport

import (
	"os"
	"path/filepath"
	"testing"
)

// This is a gated data-import test: it copies the curated, licence-clean subset
// of the redcat library into the module's skills/ tree. It is skipped unless the
// library is present (so it never runs in a bare checkout) and unless explicitly
// enabled, and it is idempotent. It is the import step, expressed as a test so it
// runs under `go test` (the sanctioned way to run repo code here).
func TestImportCuratedLibrary(t *testing.T) {
	lib := filepath.Join("..", "..", "..", "redcat", "library")
	if _, err := os.Stat(filepath.Join(lib, "MANIFEST.tsv")); err != nil {
		t.Skip("redcat library not present")
	}
	if os.Getenv("BLACKDRAGON_IMPORT") == "" {
		t.Skip("set BLACKDRAGON_IMPORT=1 to run the curated import")
	}
	man, err := ReadManifest(filepath.Join(lib, "MANIFEST.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	lic, err := ReadLicences(filepath.Join(lib, "LICENSES.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	allow := Allowlist{"MIT": true, "Apache-2.0": true, "Unlicense": true, "AGPL-3.0": true}
	capped := map[string]int{"elite": 60, "usable": 60, "strong": 60, "thin": 0}
	sel := Select(man, lic, allow, capped)
	dst := filepath.Join("..", "..", "skills")
	n, skip, err := Copy(lib, dst, sel)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("selected=%d copied=%d skipped=%d", len(sel), n, len(skip))
}
