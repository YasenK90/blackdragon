package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// With no platform client wired, a bare handle import is an honest 501, not a fake 200.
func TestProgramImportNotConfigured(t *testing.T) {
	s := &Server{m: &Manager{}} // no pg, no fetcher
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/programs/import", strings.NewReader(`{"handle":"acme","platform":"h1"}`))
	s.programImport(rec, req)
	if rec.Code == 200 {
		t.Fatalf("import with no client must not 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

// An INLINE program payload imports WITHOUT a platform client, so it is testable
// today — curl it with real data. The company + scope + exclusions + payout land.
func TestProgramImportInlinePayload(t *testing.T) {
	dsn, _, derr := db.DSN()
	if derr != nil {
		db.SkipPGUnavailable(t, derr)
	}
	d, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer d.Close()
	s := &Server{m: &Manager{pg: d}}

	body := `{"program":{"Handle":"inline-acme","Name":"InlineAcme","Platform":"manual",` +
		`"InScope":["inline.example","10.9.0.0/16"],"Excluded":["*.dev.inline.example"],` +
		`"RewardMin":50,"RewardMax":1000,"Rules":"no DoS"}}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/programs/import", strings.NewReader(body))
	s.programImport(rec, req)
	if rec.Code != 200 {
		t.Fatalf("inline import status = %d: %s", rec.Code, rec.Body.String())
	}

	ps, _ := d.ListPrograms()
	found := false
	for _, p := range ps {
		if p.Handle == "inline-acme" {
			found = true
			if p.RewardMax != 1000 || p.Rules != "no DoS" {
				t.Fatalf("meta = %+v", p)
			}
			defer func(id int64) { _, _ = d.Companies().DeleteCompanyWithAssets(id, true) }(p.CompanyID)
		}
	}
	if !found {
		t.Fatal("inline program not imported")
	}
}
