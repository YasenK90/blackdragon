package server

// Server-side RBAC enforcement (RedDragon Phase 2G, ported from AntiFox under
// AGPL-3.0 and adapted to BlackDragon's route table). Design:
//   - legacy tokens (username "BlackDragon", settings password) are admin-shaped and
//     never blocked — existing single-admin deployments behave identically;
//   - admin role bypasses every check;
//   - UNMAPPED routes pass (fail-open valve): an unmapped route must never lock
//     an operator out of a working system; the map below covers the main route
//     families and new routes default to open until mapped;
//   - enforcement can be toggled with the `rbac.enforce` setting (default on);
//   - host-execution surfaces (custom tool exec, MCP writes) are extra-gated to
//     the admin role — they are RCE-equivalent.

import (
	"fmt"
	"github.com/golang-jwt/jwt/v5"
	"net/http"
	"strconv"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

const settingRBACEnforce = "rbac.enforce"

// permissionForRequest maps a method+path to its module:action permission.
// "" = unmapped (fail-open). Patterns use literal prefixes + {…} placeholders.
func permissionForRequest(method, path string) string {
	p := strings.TrimPrefix(path, "/api")
	m := method

	// exact / high-affinity matches first
	switch {
	case p == "/rbac/me":
		return "auth:self"
	case p == "/audit" || p == "/audit/logs" || strings.HasPrefix(p, "/logs"):
		return "log:read"
	}

	// task family: read vs write vs delete
	if strings.HasPrefix(p, "/tasks") {
		if m == http.MethodDelete {
			return "task:delete"
		}
		if m == http.MethodGet {
			return "task:read"
		}
		return "task:write"
	}

	// findings family
	if strings.HasPrefix(p, "/exploration/findings") {
		if m == http.MethodDelete {
			return "finding:delete"
		}
		if m == http.MethodGet {
			return "finding:read"
		}
		return "finding:write"
	}
	// other exploration reads (graph, activities, frontier, tokens)
	if strings.HasPrefix(p, "/exploration/") && m == http.MethodGet {
		return "task:read"
	}

	if strings.HasPrefix(p, "/traffic") {
		return "traffic:read"
	}

	// assets + companies
	// programs = bug-bounty scope ingestion: asset-config class.
	if strings.HasPrefix(p, "/programs") {
		if m == http.MethodGet {
			return "asset:read"
		}
		return "asset:write"
	}

	if strings.HasPrefix(p, "/assets") || strings.HasPrefix(p, "/companies") || strings.HasPrefix(p, "/company") {
		switch m {
		case http.MethodGet:
			return "asset:read"
		case http.MethodDelete:
			return "asset:delete"
		default:
			return "asset:write"
		}
	}

	// LLM profiles / pool / models / records
	if strings.HasPrefix(p, "/llm") {
		if m == http.MethodGet {
			return "llm:read"
		}
		return "llm:write"
	}

	if strings.HasPrefix(p, "/agents") {
		if m == http.MethodGet {
			return "agent:read"
		}
		return "agent:write"
	}

	if strings.HasPrefix(p, "/mcp") {
		if m == http.MethodGet {
			return "mcp:read"
		}
		return "mcp:write" // includes the admin-gated stdio/exec surfaces (see hostExecRequest)
	}

	if strings.HasPrefix(p, "/skills") {
		switch m {
		case http.MethodGet:
			return "skill:read"
		case http.MethodDelete:
			return "skill:delete"
		default:
			return "skill:write"
		}
	}

	if strings.HasPrefix(p, "/customtools") || strings.HasPrefix(p, "/tools") || strings.HasPrefix(p, "/tool-catalog") {
		if m == http.MethodGet {
			return "tool:read"
		}
		return "tool:write"
	}

	if strings.HasPrefix(p, "/intercept") {
		if m == http.MethodGet {
			return "intercept:read"
		}
		return "intercept:write"
	}

	if strings.HasPrefix(p, "/settings") {
		if m == http.MethodGet {
			return "config:read"
		}
		return "config:write"
	}

	if strings.HasPrefix(p, "/knowledge") {
		switch m {
		case http.MethodGet:
			return "knowledge:read"
		case http.MethodDelete:
			return "knowledge:delete"
		default:
			return "knowledge:write"
		}
	}

	// Reporting proposals, owner decisions and usage monitoring. RBAC here is
	// only the coarse module gate; each handler's explicit reporting_owners
	// check is the real authority and is independent of rbac.enforce.
	if strings.HasPrefix(p, "/reporting/") {
		if m == http.MethodGet {
			return "report:read"
		}
		return "report:write"
	}

	if strings.HasPrefix(p, "/report") || strings.HasPrefix(p, "/reports") || strings.HasPrefix(p, "/report-settings") ||
		strings.HasPrefix(p, "/report-templates") || strings.HasPrefix(p, "/report-assets") {
		switch m {
		case http.MethodGet:
			return "report:read"
		case http.MethodDelete:
			return "report:delete"
		default:
			return "report:write"
		}
	}

	if strings.HasPrefix(p, "/rbac") {
		if m == http.MethodGet {
			return "rbac:read"
		}
		return "rbac:write"
	}

	// dashboard overview: its own permission (catalog "dashboard:read").
	if p == "/dashboard" || p == "/stats" {
		return "dashboard:read"
	}

	// task-archives / task-templates / task-categories are task-family resources.
	if strings.HasPrefix(p, "/task-archives") || strings.HasPrefix(p, "/task-templates") ||
		strings.HasPrefix(p, "/task-categories") {
		switch m {
		case http.MethodGet:
			return "task:read"
		case http.MethodDelete:
			return "task:delete"
		default:
			return "task:write"
		}
	}

	// triggers live under agent management.
	if strings.HasPrefix(p, "/triggers") {
		if m == http.MethodGet {
			return "agent:read"
		}
		return "agent:write"
	}

	// chat-bridges and raw chat/upload are task steering (send chat, drive a task).
	if strings.HasPrefix(p, "/chat-bridges") || strings.HasPrefix(p, "/chat") {
		return "task:write"
	}

	// target-gate exemptions weaken scope enforcement, so they are config.
	if strings.HasPrefix(p, "/target-gate") {
		if m == http.MethodGet {
			return "config:read"
		}
		return "config:write"
	}

	// asset-intercept rules gate which hosts the browser/proxy may touch: scope config.
	if strings.HasPrefix(p, "/asset-intercept") {
		if m == http.MethodGet {
			return "intercept:read"
		}
		return "intercept:write"
	}

	// browser control (start/stream/input/control) drives a live host surface: tool.
	if strings.HasPrefix(p, "/browser") {
		if m == http.MethodGet {
			return "tool:read"
		}
		return "tool:write"
	}

	// proxy-pool config routes through llm/network configuration.
	if strings.HasPrefix(p, "/proxy-pool") {
		if m == http.MethodGet {
			return "config:read"
		}
		return "config:write"
	}
	// egress mode: same network-config class as the proxy pool.
	if strings.HasPrefix(p, "/egress") {
		if m == http.MethodGet {
			return "config:read"
		}
		return "config:write"
	}

	// tokens / token-usage views belong to the dashboard.
	if strings.HasPrefix(p, "/tokens") {
		return "dashboard:read"
	}

	// audit-logs is the audit trail.
	if strings.HasPrefix(p, "/audit") || strings.HasPrefix(p, "/audit-logs") {
		return "log:read"
	}

	// notification channels/deliveries are operator config.
	if strings.HasPrefix(p, "/notify") {
		if m == http.MethodGet {
			return "config:read"
		}
		return "config:write"
	}

	// scopesentry sync mutates the asset scope set.
	if strings.HasPrefix(p, "/sync") {
		if m == http.MethodGet {
			return "asset:read"
		}
		return "asset:write"
	}

	// skill-gaps / visibility are skill-surface views.
	if strings.HasPrefix(p, "/skill-gaps") || strings.HasPrefix(p, "/visibility") {
		if m == http.MethodGet {
			return "skill:read"
		}
		return "skill:write"
	}

	// gc is a system maintenance action.
	if p == "/gc" {
		return "config:write"
	}

	// command catalogue views are tool reference data.
	if strings.HasPrefix(p, "/commands") {
		return "tool:read"
	}

	// side questions are steering prompts attached to a task.
	if strings.HasPrefix(p, "/side-questions") {
		if m == http.MethodGet {
			return "task:read"
		}
		return "task:write"
	}

	// opening a main chat session starts/steers a task.
	if strings.HasPrefix(p, "/exploration/main-session") {
		return "task:write"
	}

	// conversations are chat sessions attached to tasks: read to view, write to steer.
	if strings.HasPrefix(p, "/conversations") {
		switch m {
		case http.MethodGet:
			return "task:read"
		case http.MethodDelete:
			return "task:delete"
		default:
			return "task:write"
		}
	}

	// workspace is the operator's file surface on the host: a tool-class capability.
	if strings.HasPrefix(p, "/workspace") {
		if m == http.MethodGet {
			return "tool:read"
		}
		return "tool:write"
	}

	// dashboard / stats / commands / conversations / workspace / sync / notify /
	// sidequestion … are unmapped on purpose: fail-open keeps them usable and
	// they carry no cross-user data beyond what the modules above already gate.
	return ""
}

// hostExecRequest reports whether this request reaches a host-execution
// surface (custom tool exec/test, MCP server management): RCE-equivalent, so
// it is admin-only even for operators with tool:write / mcp:write.
func hostExecRequest(method, path string) bool {
	p := strings.TrimPrefix(path, "/api")
	if !strings.Contains(p, "customtools") && !strings.Contains(p, "mcp") {
		return false
	}
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete || method == http.MethodPatch
}

// rbacEnforce wraps the handler chain with per-request permission checks.
// Legacy tokens and admin-role users pass; named users need the mapped
// permission; unmapped routes pass (fail-open); `rbac.enforce=false` disables.
func (s *Server) rbacEnforce(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ver := rbacClaims(extractToken(r), s.jwtKey)
		if uid == "" { // legacy session: single-admin, never blocked
			next.ServeHTTP(w, r)
			return
		}
		_ = ver // users table has no token_version; the signature+expiry gate stands
		if enforce := s.m.pg.GetBool(settingRBACEnforce, true); !enforce {
			next.ServeHTTP(w, r)
			return
		}
		userID, _ := strconv.ParseInt(uid, 10, 64)
		acc, err := s.m.pg.ResolveRBACAccess(userID)
		if err != nil || acc == nil || !acc.User.Enabled {
			s.auditReportingDenial(r, "session_invalid")
			writeErr(w, 401, "session is no longer valid — sign in again")
			return
		}
		if hasRole(acc, db.RBACRoleAdmin) {
			next.ServeHTTP(w, r)
			return
		}
		if hostExecRequest(r.Method, r.URL.Path) {
			s.auditReportingDenial(r, "admin_role_required")
			writeErr(w, 403, "host-execution surfaces are restricted to the administrator")
			return
		}
		perm := permissionForRequest(r.Method, r.URL.Path)
		if perm == "" || acc.Permissions[perm] {
			next.ServeHTTP(w, r)
			return
		}
		s.auditReportingDenial(r, "missing_permission")
		writeErr(w, 403, "missing permission: "+perm)
	})
}

func hasRole(acc *db.RBACAccess, roleID string) bool {
	for _, r := range acc.Roles {
		if r.ID == roleID {
			return true
		}
	}
	return false
}

// rbacTokenClaims carries the named-account identity inside the JWT. UID is
// OG's users.id rendered as text; legacy single-admin tokens carry no UID and
// resolve to full access.
type rbacTokenClaims struct {
	jwt.RegisteredClaims
	UID string `json:"uid,omitempty"`
	Ver int    `json:"ver,omitempty"`
}

// rbacClaims parses tokenStr and returns (uid, ver) when it is a valid
// named-account token; ("", 0) for legacy tokens or invalid input.
func rbacClaims(tokenStr string, key []byte) (string, int) {
	var claims rbacTokenClaims
	t, err := jwt.ParseWithClaims(tokenStr, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return key, nil
	})
	if err != nil || !t.Valid {
		return "", 0
	}
	return claims.UID, claims.Ver
}
