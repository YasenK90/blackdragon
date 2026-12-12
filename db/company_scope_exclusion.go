package db

// Company scope EXCLUSIONS: host patterns a program explicitly excludes. An excluded
// host is refused by the target gate even when the company's scope would allow it.
// A pattern is an exact host or a `*.suffix` wildcard.

import (
	"strings"
	"time"
)

// SetCompanyExclusions replaces a company's exclusion set with patterns (trimmed,
// de-duplicated, empties dropped) in one atomic transaction.
func (d *DB) SetCompanyExclusions(companyID int64, patterns []string) error {
	seen := map[string]bool{}
	var clean []string
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		clean = append(clean, p)
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM company_scope_exclusion WHERE company_id=$1`, companyID); err != nil {
		return err
	}
	for _, p := range clean {
		if _, err := tx.Exec(`INSERT INTO company_scope_exclusion(company_id,pattern) VALUES($1,$2)`, companyID, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CompanyExclusions lists a company's exclusion patterns.
func (d *DB) CompanyExclusions(companyID int64) ([]string, error) {
	rows, err := d.Query(`SELECT pattern FROM company_scope_exclusion WHERE company_id=$1 ORDER BY pattern`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// IsExcluded reports whether host matches any exclusion pattern for the company:
// an exact match, or a `*.suffix` wildcard matching host or any subdomain of it.
func (d *DB) IsExcluded(companyID int64, host string) (bool, error) {
	patterns, err := d.CompanyExclusions(companyID)
	if err != nil {
		return false, err
	}
	return matchExclusion(patterns, host), nil
}

// matchExclusion is the pure matcher (so it is unit-tested without a DB).
func matchExclusion(patterns []string, host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, p := range patterns {
		p = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(p), "."))
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "*.") {
			suffix := p[1:] // ".dev.example"
			if strings.HasSuffix(h, suffix) || h == p[2:] {
				return true
			}
			continue
		}
		if h == p {
			return true
		}
	}
	return false
}

var _ = time.Now

// ExclusionBlockRules returns block rules built from the exclusions of every company
// attached to a task, so the target gate refuses an excluded host even if the
// company scope would allow it. A `*.x` exclusion becomes a domain_suffix rule; an
// exact host becomes an exact_domain rule. Empty when the task has no company or
// no exclusions (the gate then runs on its normal rules).
func (d *DB) ExclusionBlockRules(taskID int64) ([]AssetInterceptRule, error) {
	rows, err := d.Query(`
SELECT e.pattern
FROM task_scope ts
JOIN company_scope_exclusion e ON e.company_id = ts.company_id
WHERE ts.task_id = $1 AND ts.kind = 'company'`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AssetInterceptRule
	seen := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		r, ok := exclusionRule(p)
		if !ok || seen[r.Kind+"\x00"+r.Pattern] {
			continue
		}
		seen[r.Kind+"\x00"+r.Pattern] = true
		out = append(out, r)
	}
	return out, rows.Err()
}

// exclusionRule converts one exclusion pattern to a block rule (pure, tested).
func exclusionRule(pattern string) (AssetInterceptRule, bool) {
	p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(pattern), "."))
	switch {
	case p == "":
		return AssetInterceptRule{}, false
	case strings.HasPrefix(p, "*."):
		return AssetInterceptRule{Enabled: true, Kind: "domain_suffix", Pattern: p[2:], Note: "program exclusion", Action: "block"}, true
	default:
		return AssetInterceptRule{Enabled: true, Kind: "exact_domain", Pattern: p, Note: "program exclusion", Action: "block"}, true
	}
}
