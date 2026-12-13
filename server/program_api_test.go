package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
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

// Detail returns the program + its scope + exclusions; PUT replaces exclusions and
// rejects an over-broad pattern. Needs Postgres.
func TestProgramDetailAndSetExclusions(t *testing.T) {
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

	imp := `{"program":{"Handle":"detail-acme","Name":"DetailAcme","Platform":"manual",` +
		`"InScope":["detail.example","10.7.0.0/16"],"Excluded":["*.dev.detail.example"]}}`
	rec := httptest.NewRecorder()
	s.programImport(rec, httptest.NewRequest(http.MethodPost, "/api/programs/import", strings.NewReader(imp)))
	if rec.Code != 200 {
		t.Fatalf("import = %d: %s", rec.Code, rec.Body.String())
	}
	ps, _ := d.ListPrograms()
	var id int64
	for _, p := range ps {
		if p.Handle == "detail-acme" {
			id = p.CompanyID
		}
	}
	if id == 0 {
		t.Fatal("imported program not found")
	}
	defer func() { _, _ = d.Companies().DeleteCompanyWithAssets(id, true) }()

	// GET detail.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/programs/1", nil)
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	s.programDetail(rec, req)
	if rec.Code != 200 {
		t.Fatalf("detail = %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Program    db.ProgramMeta                 `json:"program"`
		Scope      []struct{ Kind, Value string } `json:"scope"`
		Exclusions []string                       `json:"exclusions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Program.Handle != "detail-acme" || len(got.Scope) < 2 || len(got.Exclusions) != 1 {
		t.Fatalf("detail = %+v", got)
	}

	// PUT a new exclusion set.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/programs/1/exclusions", strings.NewReader(`{"exclusions":["*.new.detail.example"]}`))
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	s.programSetExclusions(rec, req)
	if rec.Code != 200 {
		t.Fatalf("set exclusions = %d: %s", rec.Code, rec.Body.String())
	}
	if ex, _ := d.CompanyExclusions(id); len(ex) != 1 || ex[0] != "*.new.detail.example" {
		t.Fatalf("exclusions after PUT = %v", ex)
	}

	// PUT an over-broad pattern -> 400.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/programs/1/exclusions", strings.NewReader(`{"exclusions":["*"]}`))
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	s.programSetExclusions(rec, req)
	if rec.Code != 400 {
		t.Fatalf("over-broad exclusion must 400, got %d", rec.Code)
	}
}
