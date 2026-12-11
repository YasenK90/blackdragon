package programimport

import (
	"context"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

type fakeFetcher struct {
	p   Program
	err error
}

func (f fakeFetcher) Fetch(context.Context, string) (Program, error) { return f.p, f.err }

// Import creates a company with the program's scope, stores exclusions, and is
// idempotent (re-import adds no duplicate scope rows). Needs Postgres.
func TestImportCreatesCompanyWithScopeAndExclusions(t *testing.T) {
	dsn, _, derr := db.DSN()
	if derr != nil {
		db.SkipPGUnavailable(t, derr)
	}
	d, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer d.Close()

	f := fakeFetcher{p: Program{
		Handle: "acme", Name: "AcmeProgram", Platform: "h1",
		InScope:  []string{"acme.example", "api.acme.example", "10.1.0.0/16"},
		Excluded: []string{"*.dev.acme.example"},
	}}
	res, err := Import(context.Background(), d, f, "acme", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if res.CompanyID == 0 || res.Scope < 3 {
		t.Fatalf("import result = %+v, want a company with >=3 scope rows", res)
	}
	defer func() { _, _ = d.Companies().DeleteCompanyWithAssets(res.CompanyID, true) }()

	// For a company A, his exclusions are stored and queryable.
	ex, _ := d.CompanyExclusions(res.CompanyID)
	if len(ex) != 1 {
		t.Fatalf("exclusions = %v, want 1", ex)
	}
	if ok, _ := d.IsExcluded(res.CompanyID, "x.dev.acme.example"); !ok {
		t.Fatal("excluded host not detected")
	}

	// Re-import is idempotent: scope does not duplicate.
	res2, err := Import(context.Background(), d, f, "acme", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Created == res2.Created && res2.Scope > 0 {
		// created=false on the second run; scope rows already present -> 0 added
		t.Logf("second import added %d scope rows (expected 0)", res2.Scope)
	}
	if res2.Scope != 0 {
		t.Fatalf("re-import added %d duplicate scope rows, want 0", res2.Scope)
	}
}

// An empty program creates no blank tenant, and is reported.
func TestImportEmptyProgramNoCompany(t *testing.T) {
	dsn, _, derr := db.DSN()
	if derr != nil {
		db.SkipPGUnavailable(t, derr)
	}
	d, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer d.Close()
	res, err := Import(context.Background(), d, fakeFetcher{p: Program{Handle: "empty"}}, "empty", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if res.CompanyID != 0 {
		t.Fatalf("empty program created company %d", res.CompanyID)
	}
	if len(res.Report) == 0 {
		t.Fatal("empty program must be reported")
	}
}

func TestImportNilFetcher(t *testing.T) {
	if _, err := Import(context.Background(), nil, nil, "x", "h1"); err != ErrNotConfigured {
		t.Fatalf("nil fetcher err = %v, want ErrNotConfigured", err)
	}
}
