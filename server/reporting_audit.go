package server

// Denied reporting-request audit (Phase 8A).
//
// Every authorization denial on a /api/reporting/ route is recorded once per
// request, whether it happened in the HTTP middleware (missing/invalid
// session, missing RBAC permission, disabled account) or in a handler
// (owner/admin membership, eligibility/pointer refusal on a decision). The
// audit row stores the route action, the scoped ids parsed from the request
// path/query, the outcome and a bounded reason code. It never stores the
// bearer token, request body, report text, credentials or model output.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode"
)

type reportingDenialAuditKey struct{}

// reportingDenialAuditState is shared by every layer of one request so a
// denial can be recorded at most once even when several checks are consulted.
type reportingDenialAuditState struct{ recorded bool }

func isReportingAPIPath(path string) bool {
	return strings.HasPrefix(path, "/api/reporting/") || path == "/api/reporting"
}

func (s *Server) withReportingAuditContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isReportingAPIPath(r.URL.Path) {
			r = r.WithContext(context.WithValue(r.Context(), reportingDenialAuditKey{}, &reportingDenialAuditState{}))
		}
		next.ServeHTTP(w, r)
	})
}

// reportingAuditAction maps a reporting request to a stable audit action name.
func reportingAuditAction(r *http.Request) string {
	if r == nil || r.URL == nil {
		return "access_reporting"
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/reporting/")
	seg := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case len(seg) == 0 || seg[0] == "":
		return "access_reporting"
	case seg[0] == "proposals":
		if len(seg) == 1 {
			if r.Method == http.MethodPost {
				return "create_proposal"
			}
			return "list_proposals"
		}
		if len(seg) == 2 {
			return "get_proposal"
		}
		if len(seg) == 3 {
			switch seg[2] {
			case "approve":
				return "approve_proposal"
			case "reject":
				return "reject_proposal"
			case "rollback":
				return "rollback_proposal"
			}
		}
		return "access_proposals"
	case seg[0] == "evaluations":
		if len(seg) == 1 && r.Method == http.MethodPost {
			return "start_evaluation"
		}
		return "read_evaluation"
	case seg[0] == "owners":
		switch r.Method {
		case http.MethodGet:
			return "list_reporting_owners"
		case http.MethodPost:
			return "grant_reporting_owner"
		case http.MethodDelete:
			return "revoke_reporting_owner"
		default:
			return "manage_reporting_owners"
		}
	case seg[0] == "rollback" && len(seg) >= 2 && seg[1] == "baseline":
		return "rollback_baseline_proposal"
	case seg[0] == "usage":
		return "read_reporting_usage"
	case seg[0] == "metrics":
		return "read_reporting_metrics"
	case seg[0] == "draft-context":
		return "read_reporting_draft_context"
	case seg[0] == "maintenance":
		return "run_reporting_maintenance"
	default:
		return "access_reporting"
	}
}

func reportingAuditReasonCode(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "denied"
	}
	var b strings.Builder
	for _, r := range reason {
		if b.Len() >= 64 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
			continue
		}
		if unicode.IsUpper(r) {
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		if r == ' ' {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "denied"
	}
	return b.String()
}

func reportingPositivePathID(r *http.Request, prefix string) int64 {
	if r == nil || r.URL == nil {
		return 0
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	first := strings.Split(strings.Trim(rest, "/"), "/")[0]
	id, err := strconv.ParseInt(first, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// auditReportingDenial appends one denial audit row for a reporting request.
// Failures are ignored (RecordAudit is best-effort) and identifiers/tokens
// never enter the message or detail.
func (s *Server) auditReportingDenial(r *http.Request, reason string) {
	if s == nil || s.m == nil || s.m.pg == nil || r == nil || r.URL == nil || !isReportingAPIPath(r.URL.Path) {
		return
	}
	if state, _ := r.Context().Value(reportingDenialAuditKey{}).(*reportingDenialAuditState); state != nil {
		if state.recorded {
			return
		}
		state.recorded = true
	}
	action := reportingAuditAction(r)
	detail := map[string]any{
		"outcome":     "denied",
		"reason_code": reportingAuditReasonCode(reason),
		"method":      r.Method,
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("company_id")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			detail["company_id"] = id
		}
	}
	if id := reportingPositivePathID(r, "/api/reporting/proposals/"); id > 0 {
		detail["proposal_id"] = id
	}
	if id := reportingPositivePathID(r, "/api/reporting/evaluations/"); id > 0 {
		detail["evaluation_id"] = id
	}
	if id := reportingPositivePathID(r, "/api/reporting/owners/"); id > 0 {
		detail["target_user_id"] = id
	}
	actor := s.approver(r)
	s.m.pg.RecordAudit(actor, "reporting", action, "denied", clientIP(r, s.trustedProxies),
		"reporting request denied", detail)
}
