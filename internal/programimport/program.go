// Package programimport ingests a bug-bounty program's scope into the existing
// companies + company_scope model. This file is the pure half: it classifies a
// program's in-scope lines and rejects over-broad/garbage, so nothing imports as
// "everything". The live platform client is a later increment behind a Fetcher.
package programimport

import (
	"net/netip"
	"net/url"
	"sort"
	"strings"
)

// Program is one bug-bounty program's scope + metadata, as fetched from a platform.
type Program struct {
	Handle    string
	Name      string
	Platform  string
	InScope   []string
	Excluded  []string
	RewardMin float64
	RewardMax float64
	Rules     string
}

// ScopeItem is one normalized in-scope entry.
type ScopeItem struct {
	Kind  string // domain | cidr | url
	Value string
}

// Normalized is the result of classifying a program's scope.
type Normalized struct {
	Scope    []ScopeItem
	Excluded []string
	Report   []string // lines rejected or reconciled, for the operator to see
}

// Normalize classifies each in-scope line (cidr if it parses as a prefix, url if it
// has a scheme, else domain), trims exclusions, and RECONCILES: an excluded host is
// not left in the in-scope set. Over-broad or empty lines are rejected with a report.
func Normalize(p Program) Normalized {
	excluded := map[string]bool{}
	var exOut []string
	for _, e := range p.Excluded {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		exOut = append(exOut, e)
		excluded[strings.TrimPrefix(strings.ToLower(e), "*.")] = true
		excluded[strings.ToLower(e)] = true
	}

	var out Normalized
	out.Excluded = exOut
	seen := map[string]bool{}
	for _, raw := range p.InScope {
		line := strings.TrimSpace(raw)
		if reason := overBroad(line); reason != "" {
			out.Report = append(out.Report, raw+" ("+reason+")")
			continue
		}
		item, ok := classify(line)
		if !ok {
			out.Report = append(out.Report, raw+" (unparseable)")
			continue
		}
		// Reconcile: an excluded host must not appear in-scope.
		host := strings.TrimPrefix(strings.ToLower(item.Value), "*.")
		if excluded[strings.ToLower(item.Value)] || excluded[host] {
			out.Report = append(out.Report, raw+" (excluded)")
			continue
		}
		if seen[item.Kind+"\x00"+item.Value] {
			continue
		}
		seen[item.Kind+"\x00"+item.Value] = true
		out.Scope = append(out.Scope, item)
	}
	// Deterministic order so imports are reproducible.
	sort.Slice(out.Scope, func(i, j int) bool { return out.Scope[i].Value < out.Scope[j].Value })
	return out
}

// ValidExclusion reports whether a pattern is a usable host exclusion: an exact
// host or a `*.suffix` wildcard. Rejects empty, over-broad (`*`, `*.`), and forms
// that exclusionRule would store but never match (URLs, CIDRs, `*.tld`).
func ValidExclusion(pattern string) bool {
	p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(pattern), "."))
	if p == "" || overBroad(p) != "" {
		return false
	}
	if strings.Contains(p, "://") || strings.Contains(p, "/") {
		return false // URL or CIDR — not a host pattern
	}
	if strings.HasPrefix(p, "*.") {
		host := p[2:]
		// `*.tld` (no dot left) would exclude an entire TLD — reject.
		return host != "" && strings.Contains(host, ".")
	}
	return !strings.HasPrefix(p, "*")
}

// overBroad reports a reason when a line is an over-broad wildcard or empty; "" is
// acceptable.
func overBroad(line string) string {
	switch line {
	case "":
		return "empty"
	case "*", "*.", "*.*", "*/*":
		return "over-broad wildcard"
	}
	if strings.Trim(line, "*.") == "" {
		return "over-broad wildcard"
	}
	return ""
}

// classify decides a line's kind, or ok=false when it is unparseable.
func classify(line string) (ScopeItem, bool) {
	if strings.Contains(line, "://") {
		u, err := url.Parse(line)
		if err != nil || u.Host == "" {
			return ScopeItem{}, false
		}
		return ScopeItem{Kind: "url", Value: line}, true
	}
	if strings.Contains(line, "/") {
		if _, err := netip.ParsePrefix(line); err == nil {
			return ScopeItem{Kind: "cidr", Value: line}, true
		}
		return ScopeItem{}, false
	}
	// A domain (optionally a wildcard `*.host`).
	if strings.ContainsAny(line, " \t") {
		return ScopeItem{}, false
	}
	return ScopeItem{Kind: "domain", Value: line}, true
}
