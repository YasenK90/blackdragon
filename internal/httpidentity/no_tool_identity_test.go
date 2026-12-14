package httpidentity

// Ported from RuoJi6/ARTEX (AGPL-3.0) in the three-way merge.
// Source: https://github.com/RuoJi6/ARTEX

import (
	"strings"
	"testing"
)

// Target-facing requests must never advertise the tool. This pins the reason
// the package exists: OG's previous default was "ARTEX-Assessment/1.0".
func TestUserAgentHidesToolIdentity(t *testing.T) {
	t.Setenv("BLACKDRAGON_HTTP_USER_AGENT", "")
	for i := 0; i < 200; i++ {
		ua := UserAgent()
		if ua == "" {
			t.Fatal("empty User-Agent")
		}
		for _, bad := range []string{"Go-http-client", "curl", "python", "artex", "Artex", "ARTEX"} {
			if strings.Contains(ua, bad) {
				t.Fatalf("UA %q leaks %q", ua, bad)
			}
		}
		if !strings.HasPrefix(ua, "Mozilla/5.0 ") {
			t.Fatalf("UA %q is not a browser identity", ua)
		}
	}
}

func TestExplicitOverrideWins(t *testing.T) {
	t.Setenv("BLACKDRAGON_HTTP_USER_AGENT", "  Custom/1.0  ")
	if got := UserAgent(); got != "Custom/1.0" {
		t.Fatalf("UserAgent() = %q, want the trimmed override", got)
	}
}
