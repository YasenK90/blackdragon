package config

import (
	"os"
	"strings"
)

// The product was renamed ARTEX -> BlackDragon. Rather than rewrite ~130 env reads
// across ~20 packages (import churn + cycle risk), MirrorEnvAliases copies every
// BLACKDRAGON_<name> into its legacy ARTEX_<name> slot at process start when the
// legacy name is unset. Every existing os.Getenv("ARTEX_<name>") then transparently
// honors the new BLACKDRAGON_<name>, and old deployments keep working unchanged.
//
// Precedence: an explicitly-set ARTEX_<name> still wins (never overwritten); otherwise
// BLACKDRAGON_<name> seeds it.
const (
	envPrefix       = "BLACKDRAGON_"
	legacyEnvPrefix = "ARTEX_"
)

// MirrorEnvAliases seeds ARTEX_<x> from BLACKDRAGON_<x> for every BLACKDRAGON_ var that
// has no ARTEX_ counterpart set. Safe to call once at startup; idempotent.
func MirrorEnvAliases() {
	for _, kv := range os.Environ() {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, envPrefix) {
			continue
		}
		suffix := strings.TrimPrefix(name, envPrefix)
		if suffix == "" {
			continue
		}
		legacy := legacyEnvPrefix + suffix
		if _, set := os.LookupEnv(legacy); set {
			continue // an explicit legacy value wins
		}
		_ = os.Setenv(legacy, val)
	}
}

// E returns the environment value for <name>, preferring BLACKDRAGON_<name> and
// falling back to ARTEX_<name>. Empty when neither is set.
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
