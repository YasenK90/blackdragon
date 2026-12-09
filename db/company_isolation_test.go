package db

import "testing"

// Tenant isolation: an asset belongs to exactly one company, and QueryByCompany
// returns only that company's assets. This pins the graph-layer filter so tenant
// A can never read tenant B's assets. Needs Postgres.

func TestAssetsIsolatedPerCompany(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	cs := d.Companies()

	aID, _, err := cs.UpsertCompany("IsolationCorpA", "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupCompany(d, aID)
	bID, _, err := cs.UpsertCompany("IsolationCorpB", "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupCompany(d, bID)

	// Two assets, one per company, distinguished by URL.
	if _, err := d.Exec(`INSERT INTO assets(type, app_name, company_id, company_source) VALUES ('service','a.isolation.test',$1,'explicit')`, aID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO assets(type, app_name, company_id, company_source) VALUES ('service', 'b.isolation.test',$1,'explicit')`, bID); err != nil {
		t.Fatal(err)
	}

	as := d.Assets()
	rowsA, err := as.QueryByCompany(aID, "service", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rowsA) != 1 || rowsA[0].CompanyID == nil || *rowsA[0].CompanyID != aID {
		t.Fatalf("company A query returned %d rows (want 1, all A)", len(rowsA))
	}
	for _, r := range rowsA {
		if r.AppName == "b.isolation.test" {
			t.Fatal("tenant A can read tenant B's asset — isolation broken")
		}
	}

	nA, err := as.CountByCompany(aID, "service")
	if err != nil || nA != 1 {
		t.Fatalf("count A = %d err=%v, want 1", nA, err)
	}
}
