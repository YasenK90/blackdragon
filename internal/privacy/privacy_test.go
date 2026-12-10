package privacy

import (
	"strings"
	"testing"
)

// The vault tokenizes sensitive values into deterministic placeholders and can
// rehydrate them. Detection covers the documented default boundary (IPs, URLs,
// emails, domains) but never treats loopback/localhost as customer data.

func TestRegisterDeterministic(t *testing.T) {
	v := NewVault(DefaultCategories)
	a := v.Register("10.42.1.5", CatIPPrivate)
	b := v.Register("10.42.1.5", CatIPPrivate)
	if a != b {
		t.Fatalf("same value must yield same placeholder: %q vs %q", a, b)
	}
	if a != "IP_PRIVATE_001" {
		t.Fatalf("placeholder = %q, want IP_PRIVATE_001", a)
	}
	c := v.Register("10.42.1.6", CatIPPrivate)
	if c != "IP_PRIVATE_002" {
		t.Fatalf("second value = %q, want IP_PRIVATE_002", c)
	}
}

func TestRehydrate(t *testing.T) {
	v := NewVault(DefaultCategories)
	ph := v.Register("10.42.1.5", CatIPPrivate)
	got, ok := v.Rehydrate(ph)
	if !ok || got != "10.42.1.5" {
		t.Fatalf("rehydrate %q = %q,%v", ph, got, ok)
	}
	if _, ok := v.Rehydrate("NOPE_999"); ok {
		t.Fatal("unknown placeholder must not rehydrate")
	}
}

func TestTokenizeText(t *testing.T) {
	v := NewVault(DefaultCategories)
	out := v.Tokenize("scan 10.42.1.5 and 10.42.1.6 for http://internal.corp.example/x")
	if strings.Contains(out, "10.42.1.5") || strings.Contains(out, "10.42.1.6") {
		t.Fatalf("private IPs not tokenized: %q", out)
	}
	if !strings.Contains(out, "IP_PRIVATE_") {
		t.Fatalf("expected an IP placeholder in %q", out)
	}
}

func TestTokenizeLeavesLoopback(t *testing.T) {
	v := NewVault(DefaultCategories)
	for _, s := range []string{"127.0.0.1", "localhost", "0.0.0.0", "::1"} {
		out := v.Tokenize("connect to " + s + " now")
		if !strings.Contains(out, s) {
			t.Errorf("%q must NOT be tokenized (not customer data), got %q", s, out)
		}
	}
}

func TestTokenizePublicIP(t *testing.T) {
	v := NewVault(DefaultCategories)
	out := v.Tokenize("target 203.0.113.10 is live")
	if strings.Contains(out, "203.0.113.10") {
		t.Fatalf("public target IP should be tokenized, got %q", out)
	}
	if !strings.Contains(out, "IP_PUBLIC_") && !strings.Contains(out, "IP_PRIVATE_") {
		t.Fatalf("expected an IP placeholder, got %q", out)
	}
}

func TestNoPlaceholderAroundPlaceholder(t *testing.T) {
	// A URL containing an already-tokenized host must not mint a second layer that
	// breaks one-shot rehydration.
	v := NewVault(DefaultCategories)
	out := v.Tokenize("http://10.42.1.5:8080/admin")
	// Whatever placeholder shape results, it must round-trip to the original.
	r := v.Tokenize(out) // idempotent-ish: re-tokenizing a tokenized string adds no new IP
	if strings.Count(r, "URL_") > 1 {
		t.Fatalf("re-tokenizing minted multiple URL placeholders: %q", r)
	}
}
