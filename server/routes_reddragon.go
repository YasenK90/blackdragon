package server

import "github.com/blackdragon/blackdragon/server/perm"

// registerRedDragonRoutes installs the routes ported from RedDragon (AntiFox,
// AGPL-3.0): deliverable reports, finding enrichment, and finding evidence.
//
// Every route goes through s.handle so it carries an explicit permission; a
// plain HandleFunc would be recorded with no permission and answer 403.
//
// Naming note: OG already owns "GET /api/report" (the per-task markdown
// quick-view, resolved by ?task= in server.go). RedDragon's deliverable-report
// pipeline is therefore mounted under /api/reports/... and the per-task report
// actions under /api/tasks/{id}/report/..., so the two never collide.
func (s *Server) registerRedDragonRoutes(mux *apiMux) {
	// --- Finding enrichment (Phase 2C) ---
	s.handle(mux, "GET /api/exploration/findings/{id}/enrichment", perm.Authenticated, s.findingEnrichmentGet)
	s.handle(mux, "PATCH /api/exploration/findings/{id}/enrichment", perm.Authenticated, s.findingEnrichmentPatch)
	s.handle(mux, "POST /api/exploration/findings/{id}/enrich", perm.Authenticated, s.findingEnrich)
	// Remediation draft (deferred-B): a proven finding → a PR draft, gated by Remediable.
	s.handle(mux, "POST /api/exploration/findings/{id}/remediation", perm.Authenticated, s.remediationDraftHandler)
	s.handle(mux, "GET /api/exploration/findings/{id}/enrich/status", perm.Authenticated, s.findingEnrichStatus)

	// --- Finding evidence screenshots (Phase 2B) ---
	s.handle(mux, "POST /api/exploration/findings/{id}/evidence", perm.Authenticated, s.uploadFindingEvidence)
	s.handle(mux, "GET /api/exploration/findings/{id}/evidence", perm.Authenticated, s.listFindingEvidence)
	s.handle(mux, "PATCH /api/exploration/findings/{id}/evidence/{eid}", perm.Authenticated, s.updateFindingEvidence)
	s.handle(mux, "DELETE /api/exploration/findings/{id}/evidence/{eid}", perm.Authenticated, s.deleteFindingEvidence)
	s.handle(mux, "GET /api/exploration/findings/{id}/evidence/{file}", perm.Authenticated, s.serveFindingEvidence)

	// --- Deliverable reports (Phase 2A) ---
	s.handle(mux, "POST /api/tasks/{id}/report/generate", perm.Authenticated, s.generateReport)
	s.handle(mux, "GET /api/tasks/{id}/report/status", perm.Authenticated, s.reportStatus)
	s.handle(mux, "GET /api/tasks/{id}/report/download", perm.Authenticated, s.downloadReport)
	// Structured reviewer feedback about one generated report (Phase 2 of the
	// reporting-learning plan). Session-gated; the reviewer identity is the
	// session subject, never a body field.
	s.handle(mux, "POST /api/tasks/{id}/report/feedback", perm.Authenticated, s.reportFeedbackPost)
	s.handle(mux, "GET /api/tasks/{id}/report/feedback", perm.Authenticated, s.reportFeedbackList)
	// Feedback and submission outcomes side by side, in separate fields.
	s.handle(mux, "GET /api/tasks/{id}/report/review", perm.Authenticated, s.reportReview)
	s.handle(mux, "GET /api/report-settings", perm.Authenticated, s.getReportSettings)
	s.handle(mux, "PUT /api/report-settings", perm.Authenticated, s.putReportSettings)
	s.handle(mux, "POST /api/report-assets/logo", perm.Authenticated, s.uploadReportLogo)
	s.handle(mux, "GET /api/report-assets/{file}", perm.Authenticated, s.serveReportAsset)
	s.handle(mux, "GET /api/reports", perm.Authenticated, s.listReports)
	s.handle(mux, "GET /api/reports/{id}/download", perm.Authenticated, s.downloadReportByID)
	s.handle(mux, "DELETE /api/reports/{id}", perm.Authenticated, s.deleteReportByID)
	s.handle(mux, "GET /api/report-templates", perm.Authenticated, s.listReportTemplates)
	s.handle(mux, "POST /api/report-templates", perm.Authenticated, s.createReportTemplate)
	s.handle(mux, "PUT /api/report-templates/{id}", perm.Authenticated, s.updateReportTemplate)
	s.handle(mux, "DELETE /api/report-templates/{id}", perm.Authenticated, s.deleteReportTemplate)
}
