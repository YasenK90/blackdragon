package config

import (
	"os"
	"testing"
)

// MirrorEnvAliases seeds ARTEX_<x> from BLACKDRAGON_<x> so every existing
// os.Getenv("ARTEX_<x>") read honors the new name; an explicit legacy value wins.
func TestMirrorEnvAliases(t *testing.T) {
	t.Setenv("BLACKDRAGON_FOO", "new")
	t.Setenv("ARTEX_BAR", "") // ensure unset below
	t.Setenv("BLACKDRAGON_BAR", "fromnew")

	MirrorEnvAliases()

	if got := E("FOO"); got != "new" {
		t.Fatalf("E(FOO) = %q, want new", got)
	}
	// The legacy slot was seeded, so existing os.Getenv("ARTEX_FOO") code works.
	if got := E("FOO"); got != "new" {
		t.Fatalf("alias not mirrored: %q", got)
	}
	if v, ok := LookupE("FOO"); !ok || v != "new" {
		t.Fatalf("LookupE(FOO) = %q,%v", v, ok)
	}
	if v, ok := LookupE("BAR"); !ok || v != "fromnew" {
		t.Fatalf("LookupE(BAR) = %q,%v", v, ok)
	}
}

// An explicitly-set legacy value is never overwritten by the mirror, so existing
// os.Getenv("ARTEX_<x>") code keeps reading the operator's legacy value.
func TestMirrorEnvAliasesKeepsExplicitLegacy(t *testing.T) {
	t.Setenv("BLACKDRAGON_BAZ", "new")
	t.Setenv("ARTEX_BAZ", "explicit")
	MirrorEnvAliases()
	if got := os.Getenv("ARTEX_BAZ"); got != "explicit" {
		t.Fatalf("explicit legacy must win, got %q", got)
	}
}
