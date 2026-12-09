package server

import (
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/server/perm"
)

// The RedDragon ports (reports, enrichment, evidence) must be registered with
// an explicit permission. A route added with a plain mux.HandleFunc records no
// permission and answers 403 — a failure that is invisible until someone
// clicks the page, so it is pinned here.
func TestRedDragonRoutesAreRegisteredWithPermission(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()

	want := []string{
		"POST /api/tasks/{id}/report/generate",
		"GET /api/tasks/{id}/report/status",
		"GET /api/tasks/{id}/report/download",
		"GET /api/reports",
		"GET /api/reports/{id}/download",
		"DELETE /api/reports/{id}",
		"GET /api/report-settings",
		"PUT /api/report-settings",
		"POST /api/report-assets/logo",
		"GET /api/report-assets/{file}",
		"GET /api/report-templates",
		"POST /api/report-templates",
		"PUT /api/report-templates/{id}",
		"DELETE /api/report-templates/{id}",
		"GET /api/exploration/findings/{id}/enrichment",
		"PATCH /api/exploration/findings/{id}/enrichment",
		"POST /api/exploration/findings/{id}/enrich",
		"GET /api/exploration/findings/{id}/enrich/status",
		"POST /api/exploration/findings/{id}/evidence",
		"GET /api/exploration/findings/{id}/evidence",
		"PATCH /api/exploration/findings/{id}/evidence/{eid}",
		"DELETE /api/exploration/findings/{id}/evidence/{eid}",
		"GET /api/exploration/findings/{id}/evidence/{file}",
	}
	for _, pattern := range want {
		p, ok := mux.perms[pattern]
		if !ok {
			t.Errorf("%s: not registered (a plain HandleFunc would answer 403 silently)", pattern)
			continue
		}
		if p != perm.Authenticated {
			t.Errorf("%s: permission = %v, want Authenticated", pattern, p)
		}
	}
}

// The merged repo must not have inherited a route that shadows OG's own
// per-task report quick-view at GET /api/report.
func TestPortedReportsDoNotShadowQuickView(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()
	if _, ok := mux.perms["GET /api/report"]; !ok {
		t.Fatal("GET /api/report (OG quick-view) was removed by the port")
	}
	for pattern := range mux.perms {
		if strings.HasPrefix(pattern, "GET /api/report/") {
			t.Errorf("ported route %q collides with the quick-view namespace", pattern)
		}
	}
}
