package config

import (
	"os"
	"testing"
)

// MirrorEnvAliases seeds BLACKDRAGON_<x> from the legacy ARTEX_<x> so an old deploy
// that only sets ARTEX_<x> keeps working now that the code reads BLACKDRAGON_<x>.
func TestMirrorEnvAliases(t *testing.T) {
	t.Setenv("ARTEX_FOO", "legacy")
	os.Unsetenv("BLACKDRAGON_FOO")
	MirrorEnvAliases()
	if got := E("FOO"); got != "legacy" {
		t.Fatalf("E(FOO) = %q, want legacy (seeded from ARTEX_FOO)", got)
	}
	if v, ok := LookupE("FOO"); !ok || v != "legacy" {
		t.Fatalf("LookupE(FOO) = %q,%v", v, ok)
	}
}

// An explicitly-set BLACKDRAGON_<x> wins over the legacy ARTEX_<x> and is never
// overwritten by the mirror.
func TestMirrorEnvAliasesNewNameWins(t *testing.T) {
	t.Setenv("BLACKDRAGON_BAZ", "new")
	t.Setenv("ARTEX_BAZ", "legacy")
	MirrorEnvAliases()
	if got := os.Getenv("BLACKDRAGON_BAZ"); got != "new" {
		t.Fatalf("explicit new name must win, got %q", got)
	}
	if got := E("BAZ"); got != "new" {
		t.Fatalf("E(BAZ) = %q, want new", got)
	}
}
