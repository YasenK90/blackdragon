package db

import "fmt"

// Egress modes: how target traffic leaves the host.
const (
	EgressDirect = "direct"
	EgressProxy  = "proxy"
	EgressVPN    = "vpn"
)

// ValidateEgressMode accepts exactly direct|proxy|vpn. Any other value is rejected
// so a typo cannot silently fall back to direct egress.
func ValidateEgressMode(mode string) error {
	switch mode {
	case EgressDirect, EgressProxy, EgressVPN:
		return nil
	}
	return fmt.Errorf("invalid egress_mode %q: want direct|proxy|vpn", mode)
}
