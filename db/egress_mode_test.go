package db

import "testing"

// egress_mode is one of direct|proxy|vpn; anything else is rejected so a typo
// cannot silently fall back to direct.
func TestEgressModeValidation(t *testing.T) {
	for _, ok := range []string{"direct", "proxy", "vpn"} {
		if err := ValidateEgressMode(ok); err != nil {
			t.Errorf("%q must be valid: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "DIRECT", "vpnx", "wireguard", " "} {
		if err := ValidateEgressMode(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}
