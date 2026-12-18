package server

// Reporting usage accounting and owner-only operations monitoring (Phase 7 of
// docs/hermes-inspired-self-improvement-plan.md §§ 13, 14).
//
// The recording helper is deliberately best-effort and side-channel only: it
// runs after a generation has produced its deliverable, never fails the job,
// and writes nothing in the default "off" mode or when the audience is missing
// or ambiguous. Missing audience is skipped rather than stored as an unscoped
// row, so one company's task can never leak into a shared reporting record.
//
// The two HTTP routes are owner-only and company-scoped, gated by the explicit
// reporting_owners membership (not RBAC). They expose aggregate counts, the
// pending-proposal backlog and a bounded, read-only maintenance preview. No
// route returns learned guidance, and the preview cannot activate, approve or
// update anything: it only reads and summarizes.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/server/perm"
)

const (
	// defaultReportingUsageWindow is the default monitoring window (30 days).
	defaultReportingUsageWindow = 720 * time.Hour
	// maxReportingUsageWindow keeps a caller from asking for an unbounded
	// aggregate.
	maxReportingUsageWindow = 365 * 24 * time.Hour
	// reportingUsageRecordTimeout bounds the best-effort write so a slow
	// database cannot hold a finished generation open.
	reportingUsageRecordTimeout = 2 * time.Second
	// reportingMaintenanceTimeout bounds the read-only preview.
	reportingMaintenanceTimeout = 3 * time.Second
	// maxReportingMaintenanceBody bounds the request body.
	maxReportingMaintenanceBody = 4 << 10
	// maxReportingUsageTaskLabel bounds the task id used in a log line.
	maxReportingUsageTaskLabel = 128
)

// registerReportingUsageRoutes installs the owner-only usage/monitoring routes.
// perm.Authenticated is only the session check; each handler performs the
// explicit reporting_owners lookup itself.
func (s *Server) registerReportingUsageRoutes(mux *apiMux) {
	s.handle(mux, "GET /api/reporting/usage", perm.Authenticated, s.reportingUsageStats)
	s.handle(mux, "GET /api/reporting/metrics", perm.Authenticated, s.reportingMetrics)
	s.handle(mux, "GET /api/reporting/draft-context", perm.Authenticated, s.reportingDraftContext)
	s.handle(mux, "POST /api/reporting/maintenance", perm.Authenticated, s.reportingMaintenance)
}

// recordReportingUsage appends one company-scoped usage event. It returns
// nothing: the caller is a generation path whose artifact already exists, and
// an accounting failure must never turn that success into a failure.
//
// Contract:
//   - the process mode must not be off. An off/empty/unknown per-generation
//     mode also writes nothing, which is how "learning defaults to off" stays
//     true; an emergency disable wins even when a caller passes a stale mode.
//   - companyID is the resolved audience. A non-positive id means the audience
//     is missing or ambiguous: nothing is written (never an unscoped row) and
//     no identifiers are logged.
//   - outcome is applied | fallback | observed | shadow. The store enforces
//     that the outcome agrees with the mode and that "applied" names the
//     approved proposal it consumed.
//   - digest is the proposal digest bound to proposalID; it must be empty when
//     proposalID is 0 and a 64-character lowercase hex digest otherwise.
//   - taskID and reason are short, operator-facing text. Never pass report
//     content, evidence, model output or credentials.
func (s *Server) recordReportingUsage(ctx context.Context, companyID, proposalID int64, taskID, mode, outcome, reason, digest string) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	// Emergency disable wins even if a caller passes a stale per-generation
	// mode: while the process is configured off, no usage row is written.
	if reportLearningMode() == "off" {
		return
	}
	resolvedMode := reportLearningModeFor(mode)
	if resolvedMode == "off" {
		// Default and emergency disable: report generation leaves no usage
		// rows, so a disabled subsystem cannot appear active in monitoring.
		return
	}
	if companyID <= 0 {
		// Missing/ambiguous audience. Skip without logging identifiers; the
		// shadow-selector log already records "ambiguous_audience" for the
		// generation, and storing it here would create an unscoped record.
		return
	}
	if !db.ValidReportingUsageOutcome(outcome) {
		log.Printf("[report] usage not recorded for task %s: unknown outcome %q",
			reportingUsageTaskLabel(taskID), outcome)
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	writeCtx, cancel := context.WithTimeout(ctx, reportingUsageRecordTimeout)
	defer cancel()
	_, err := s.m.pg.RecordReportingUsage(writeCtx, db.ReportingUsageInput{
		CompanyID:      companyID,
		ProposalID:     proposalID,
		ProposalDigest: digest,
		TaskID:         taskID,
		Mode:           resolvedMode,
		Outcome:        outcome,
		Reason:         reason,
	})
	if err != nil {
		// Best effort. A missing/changed proposal, a validation failure or a
		// database error is logged (without the reason text) and otherwise
		// ignored: the deliverable has already been produced.
		s.noteReportingAccountingError("usage")
		log.Printf("[report] usage not recorded for task %s: %v",
			reportingUsageTaskLabel(taskID), err)
	}
}

// reportingUsageTaskLabel keeps a log line bounded and free of control
// characters. It is not used for storage.
func reportingUsageTaskLabel(taskID string) string {
	label := strings.TrimSpace(taskID)
	label = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, label)
	if label == "" {
		return "(none)"
	}
	if runes := []rune(label); len(runes) > maxReportingUsageTaskLabel {
		return string(runes[:maxReportingUsageTaskLabel])
	}
	return label
}

// reportingUsageStats returns owner-only quality, reliability, fallback and
// backlog aggregates for one company and window.
func (s *Server) reportingUsageStats(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireReportingOwner(w, r, companyID); !ok {
		return
	}
	since, ok := reportingUsageSince(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	payload, err := s.reportingMonitoringPayload(ctx, companyID, since)
	if err != nil {
		writeErr(w, 500, "cannot load reporting usage stats")
		return
	}
	writeJSON(w, 200, payload)
}

// reportingUsageSince parses the optional ?window= duration. The default is 30
// days; the maximum is one year.
func reportingUsageSince(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("window"))
	if raw == "" {
		return time.Now().Add(-defaultReportingUsageWindow).UTC(), true
	}
	window, err := time.ParseDuration(raw)
	if err != nil || window <= 0 || window > maxReportingUsageWindow {
		writeErr(w, 400, "window must be a positive duration no longer than 8760h")
		return time.Time{}, false
	}
	return time.Now().Add(-window).UTC(), true
}

// reportingMaintenance runs the bounded, read-only maintenance preview. The
// owner supplies only a limit; the server applies a short deadline and the
// store performs only SELECTs. Nothing here can approve, activate or roll back
// reporting guidance.
func (s *Server) reportingMaintenance(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireReportingOwner(w, r, companyID); !ok {
		return
	}
	limit, err := decodeReportingMaintenanceRequest(w, r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), reportingMaintenanceTimeout)
	defer cancel()
	report, err := s.m.pg.RunReportingMaintenance(ctx, companyID, limit)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			writeErr(w, 504, "maintenance preview timed out; retry with a smaller limit")
		default:
			writeErr(w, 500, "cannot run maintenance preview")
		}
		return
	}
	writeJSON(w, 200, report)
}

type reportingMaintenanceRequest struct {
	Limit int `json:"limit"`
}

// decodeReportingMaintenanceRequest accepts an empty body (default limit) or
// exactly one JSON object. Negative limits are refused; large ones are clamped
// to the store's maximum, so the preview stays bounded either way.
func decodeReportingMaintenanceRequest(w http.ResponseWriter, r *http.Request) (int, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportingMaintenanceBody))
	if err != nil {
		return 0, errors.New("invalid maintenance request body")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return db.DefaultReportingMaintenanceLimit, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var req reportingMaintenanceRequest
	if err := dec.Decode(&req); err != nil {
		return 0, errors.New("invalid maintenance request body")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return 0, errors.New("trailing data after maintenance request")
	}
	if req.Limit < 0 {
		return 0, errors.New("limit must not be negative")
	}
	return db.NormalizeReportingMaintenanceLimit(req.Limit), nil
}
