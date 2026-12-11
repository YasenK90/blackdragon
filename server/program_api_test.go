package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// With no platform client wired, an import request is an honest 501, not a fake 200.
func TestProgramImportNotConfigured(t *testing.T) {
	s := &Server{m: &Manager{}} // no pg, no fetcher
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/programs/import", strings.NewReader(`{"handle":"acme","platform":"h1"}`))
	s.programImport(rec, req)
	if rec.Code == 200 {
		t.Fatalf("import with no client must not 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
