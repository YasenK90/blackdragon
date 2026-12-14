package config

import (
	"os"
	"strings"
)

// The product was renamed BlackDragon -> BlackDragon. The code now reads BLACKDRAGON_<x>.
// MirrorEnvAliases seeds BLACKDRAGON_<x> from the legacy BLACKDRAGON_<x> at process start
// when the new name is unset, so an existing deployment that still sets BLACKDRAGON_<x>
// keeps working without editing its compose/.env.
//
// Precedence: an explicitly-set BLACKDRAGON_<x> wins (never overwritten); otherwise
// the legacy BLACKDRAGON_<x> seeds it.
const (
	envPrefix       = "BLACKDRAGON_"
	legacyEnvPrefix = "ARTEX_"
)

// MirrorEnvAliases seeds BLACKDRAGON_<x> from BLACKDRAGON_<x> for every legacy BLACKDRAGON_ var
// with no BLACKDRAGON_ counterpart set. Safe to call once at startup; idempotent.
func MirrorEnvAliases() {
	for _, kv := range os.Environ() {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, legacyEnvPrefix) {
			continue
		}
		suffix := strings.TrimPrefix(name, legacyEnvPrefix)
		if suffix == "" {
			continue
		}
		newName := envPrefix + suffix
		if _, set := os.LookupEnv(newName); set {
			continue // an explicit new-name value wins
		}
		_ = os.Setenv(newName, val)
	}
}

// E returns the environment value for <name>, preferring BLACKDRAGON_<name> and
// falling back to BLACKDRAGON_<name>. Empty when neither is set.
func E(name string) string {
	if v, ok := os.LookupEnv(envPrefix + name); ok && v != "" {
		return v
	}
	return os.Getenv(legacyEnvPrefix + name)
}

// LookupE is E with presence: ok reports whether either name was set to a non-empty
// value (BLACKDRAGON_<name> wins).
func LookupE(name string) (string, bool) {
	if v, ok := os.LookupEnv(envPrefix + name); ok && v != "" {
		return v, true
	}
	if v, ok := os.LookupEnv(legacyEnvPrefix + name); ok && v != "" {
		return v, true
	}
	return "", false
}
