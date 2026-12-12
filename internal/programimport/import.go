// Program import: fetch a program, normalize its scope, and write it into the
// existing companies + company_scope model (plus exclusions). The Fetcher is an
// interface — a real HackerOne/Bugcrowd client is a later increment; this path
// works from any supplied Program (including tests) and produces real scope rows.
package programimport

import (
	"context"
	"errors"

	"github.com/blackdragon/blackdragon/db"
)

// Fetcher retrieves a program from a platform. A live client (auth, pagination,
// rate limits) is a later increment; ErrNotConfigured means "no client wired".
type Fetcher interface {
	Fetch(ctx context.Context, handle string) (Program, error)
}

// ErrNotConfigured is returned when no Fetcher is available (no live client).
var ErrNotConfigured = errors.New("program import: no platform client configured")

// Result reports what an import did.
type Result struct {
	CompanyID int64
	Created   bool
	Scope     int
	Excluded  int
	Report    []string
}

// Import fetches a program, normalizes it, and writes scope + exclusions into a
// company named after the program. An empty program (no in-scope assets after
// normalization) is reported and does NOT create a blank tenant.
func Import(ctx context.Context, d *db.DB, f Fetcher, handle, platform string) (Result, error) {
	if f == nil {
		return Result{}, ErrNotConfigured
	}
	p, err := f.Fetch(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	if p.Handle == "" {
		p.Handle = handle
	}
	if p.Platform == "" {
		p.Platform = platform
	}
	return ImportInline(ctx, d, p)
}

// ImportInline imports a program supplied directly (no platform client) — the
// testable path, and how an operator pastes real program data today.
func ImportInline(ctx context.Context, d *db.DB, p Program) (Result, error) {
	n := Normalize(p)
	res := Result{Report: n.Report}
	if len(n.Scope) == 0 {
		res.Report = append(res.Report, "program has no in-scope assets after normalization; no company created")
		return res, nil
	}
	cs := d.Companies()
	name := p.Name
	if name == "" {
		name = p.Handle
	}
	id, created, err := cs.UpsertCompany(name, "")
	if err != nil {
		return res, err
	}
	res.CompanyID = id
	res.Created = created
	// Persist the program metadata so the company is recognizable as a program and
	// carries the payout/rules the operator decides on.
	if err := d.SetCompanyProgramMeta(id, db.ProgramMeta{
		Handle: p.Handle, Platform: p.Platform,
		RewardMin: p.RewardMin, RewardMax: p.RewardMax, Rules: p.Rules,
	}); err != nil {
		return res, err
	}
	lines := make([]string, 0, len(n.Scope))
	for _, s := range n.Scope {
		lines = append(lines, s.Value)
	}
	added, _, _, verrs := cs.AddScope(id, lines, "imported from "+p.Platform, false)
	res.Scope = added
	res.Report = append(res.Report, verrs...)
	if err := d.SetCompanyExclusions(id, n.Excluded); err != nil {
		return res, err
	}
	res.Excluded = len(n.Excluded)
	return res, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
