package intercept

import "testing"

// Scope-bypass discipline (Decepticon's test_command_targets_scope_bypass.py):
// prove the target normaliser cannot be fooled by how a command constructs a
// destination. Every evasion must resolve to the *real* host the gate would then
// check — userinfo, encoding, IDN, trailing dot, octal/hex/int IPv4 forms, IPv6
// brackets, and a scheme-default port can't smuggle a different target past the
// approval that pins the canonical one.

func TestNormalizeTargetStripsUserinfo(t *testing.T) {
	// https://evil.com@good.com/ — the authority is good.com, not evil.com.
	tg, ok := NormalizeTarget("https://evil.com@good.com/path")
	if !ok || tg.Host != "good.com" {
		t.Fatalf("userinfo not stripped: %+v ok=%v", tg, ok)
	}
}

func TestNormalizeTargetDecodesPercentEncodedHost(t *testing.T) {
	// A client percent-decodes before resolving; the gate must too, or an encoded
	// host would slip past a pin on the decoded one.
	tg, ok := NormalizeTarget("https://%67ood.com/") // %67 = 'g'
	if !ok || tg.Host != "good.com" {
		t.Fatalf("percent-encoded host not decoded: %+v ok=%v", tg, ok)
	}
}

func TestNormalizeTargetLowercaseAndTrailingDot(t *testing.T) {
	tg, ok := NormalizeTarget("https://GOOD.com./")
	if !ok || tg.Host != "good.com" {
		t.Fatalf("case/trailing-dot not normalised: %+v", tg)
	}
}

func TestNormalizeTargetIDNToASCII(t *testing.T) {
	// A Unicode name must map to the same punycode the resolver uses.
	tg, ok := NormalizeTarget("https://bücher.example/")
	if !ok || tg.Kind != TargetDomain || tg.Host == "bücher.example" || tg.Host == "" {
		t.Fatalf("IDN not converted to ASCII: %+v ok=%v", tg, ok)
	}
}

func TestNormalizeTargetIPv4AlternateForms(t *testing.T) {
	// Every one of these is 127.0.0.1 to inet_aton; the gate must canonicalise them
	// to the same IP, or a scan of "2130706433" would target loopback unpinned.
	for _, raw := range []string{"http://2130706433/", "http://0x7f000001/", "http://0177.0.0.1/", "http://127.1/"} {
		tg, ok := NormalizeTarget(raw)
		if !ok || tg.Kind != TargetIP || tg.Host != "127.0.0.1" {
			t.Errorf("%q -> %+v ok=%v, want IP 127.0.0.1", raw, tg, ok)
		}
	}
}

func TestNormalizeTargetIPv6Brackets(t *testing.T) {
	tg, ok := NormalizeTarget("http://[::1]:8080/")
	if !ok || tg.Kind != TargetIP || tg.Port != 8080 {
		t.Fatalf("ipv6 bracket form: %+v ok=%v", tg, ok)
	}
}

func TestNormalizeTargetSchemeDefaultPort(t *testing.T) {
	tg, ok := NormalizeTarget("https://good.com/x")
	if !ok || tg.Port != 443 {
		t.Fatalf("https default port: %+v", tg)
	}
}

func TestNormalizeTargetCIDRMasked(t *testing.T) {
	// A CIDR must be masked so 10.0.0.5/8 is the same scope as 10.0.0.0/8.
	tg, ok := NormalizeTarget("10.0.0.5/8")
	if !ok || tg.Kind != TargetCIDR || tg.Host != "10.0.0.0/8" {
		t.Fatalf("cidr not masked: %+v ok=%v", tg, ok)
	}
}
