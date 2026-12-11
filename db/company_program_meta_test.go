package db

import "testing"

// Program metadata round-trips on the company; ListPrograms returns only imported
// programs (non-empty handle). Needs Postgres.
func TestCompanyProgramMetaRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	cs := d.Companies()
	id, _, err := cs.UpsertCompany("ProgMetaCorp", "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupCompany(d, id)
	if err := d.SetCompanyProgramMeta(id, ProgramMeta{Handle: "acme", Platform: "h1", RewardMin: 100, RewardMax: 5000, Rules: "no DoS"}); err != nil {
		t.Fatal(err)
	}
	ps, err := d.ListPrograms()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ps {
		if p.CompanyID == id {
			found = true
			if p.Handle != "acme" || p.RewardMax != 5000 || p.Rules != "no DoS" {
				t.Fatalf("meta = %+v", p)
			}
		}
		if p.Handle == "" {
			t.Fatalf("ListPrograms returned a company with empty handle: %+v", p)
		}
	}
	if !found {
		t.Fatal("imported program missing from ListPrograms")
	}
}
