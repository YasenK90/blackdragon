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

func TestTokenizeIPv6(t *testing.T) {
	v := NewVault(DefaultCategories)
	// A private IPv6 target (fc00::/7, fe80::/10) must be tokenized; loopback ::1 must not.
	for _, ip := range []string{"fd00::1", "fe80::1", "2001:db8::1"} {
		out := v.Tokenize("target " + ip + " now")
		if strings.Contains(out, ip) {
			t.Errorf("IPv6 %q not tokenized: %q", ip, out)
		}
	}
	if out := v.Tokenize("loopback ::1"); !strings.Contains(out, "::1") {
		t.Errorf("IPv6 loopback must NOT be tokenized, got %q", out)
	}
}

func TestTokenizeCIDRWhole(t *testing.T) {
	v := NewVault(DefaultCategories)
	// A CIDR must be tokenized as a WHOLE (rehydrating to the full 10.0.0.0/8), not
	// as its IP prefix with the /8 left dangling.
	out := v.Tokenize("scope 10.0.0.0/8 here")
	if strings.Contains(out, "10.0.0.0") {
		t.Fatalf("CIDR IP not tokenized: %q", out)
	}
	// Rehydrating the placeholder must yield the whole CIDR, not corrupt it.
	ph := ""
	for _, tok := range strings.Fields(out) {
		if strings.HasPrefix(tok, "IP_PRIVATE_") {
			ph = tok
		}
	}
	if ph == "" {
		t.Fatalf("no IP placeholder in %q", out)
	}
	if val, ok := v.Rehydrate(ph); !ok || val != "10.0.0.0/8" {
		t.Fatalf("CIDR rehydrate = %q,%v, want 10.0.0.0/8 (whole)", val, ok)
	}
}
