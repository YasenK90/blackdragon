package server

// Multi-user RBAC + audit endpoints (RedDragon Phase 2G, ported from AntiFox
// under AGPL-3.0). BlackDragon's legacy single-admin login (username "BlackDragon",
// settings-stored password) is preserved verbatim: it keeps issuing
// admin-equivalent tokens and the bootstrap migrates that same hash into the
// builtin admin account, so existing deployments behave identically. Named
// accounts gain server-side permission enforcement (see rbac_enforce.go).

import (
	"log"
	"net/http"
	"strconv"

	"github.com/blackdragon/blackdragon/db"
)

// bootstrapRBAC seeds the permission catalog + system roles and, when the
// platform has no users yet, creates the builtin admin from BlackDragon's legacy
// settings password hash (so "admin" logs in with the same password). Idempotent.
func (s *Server) bootstrapRBAC() {
	if hash, ok, _ := s.m.pg.GetSetting(authPassKey); ok && hash != "" {
		if err := s.m.pg.BootstrapRBAC(hash); err != nil {
			log.Printf("[rbac] bootstrap: %v", err)
		}
	}
}

// sAudit records a best-effort audit entry (never blocks the action, and
// tolerates partially-constructed servers — minimal test fixtures build a
// Server without a data source).
func (s *Server) sAudit(r *http.Request, actor, category, action, result, message string, detail map[string]any) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	s.m.pg.RecordAudit(actor, category, action, result, clientIP(r, s.trustedProxies), message, detail)
}

// legacyAccess is the admin-shaped access a legacy (settings-password) token
// resolves to: every permission, scope all.
func legacyAccess() *db.RBACAccess {
	perms := map[string]bool{}
	for k := range db.RBACPermissions {
		perms[k] = true
	}
	return &db.RBACAccess{
		User:        db.RBACUser{ID: "admin", Username: "BlackDragon", DisplayName: "Administrator", Enabled: true, IsBuiltin: true},
		Permissions: perms,
		Scope:       db.RBACScopeAll,
	}
}

// accessFromRequest resolves the RBAC access for the request's token:
// a user-token → the resolved access; a legacy token → admin-shaped access.
func (s *Server) accessFromRequest(r *http.Request) *db.RBACAccess {
	uid, _ := rbacClaims(extractToken(r), s.jwtKey)
	if uid == "" {
		return legacyAccess()
	}
	userID, _ := strconv.ParseInt(uid, 10, 64)
	acc, err := s.m.pg.ResolveRBACAccess(userID)
	if err != nil {
		return legacyAccess() // resolver failure must not brick the session; enforcement separately re-verifies user state
	}
	return acc
}

// GET /api/rbac/me — the caller's access profile (for the UI to hide/disable).
func (s *Server) rbacMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.accessFromRequest(r))
}

// GET /api/rbac/metadata — permission catalog + roles + each role's keys.
func (s *Server) rbacMetadata(w http.ResponseWriter, r *http.Request) {
	roles, err := s.m.pg.ListRBACRoles()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	type roleWithKeys struct {
		db.RBACRole
		Permissions []string `json:"permissions"`
	}
	out := make([]roleWithKeys, 0, len(roles))
	for _, r := range roles {
		keys, _ := s.m.pg.ListRBACRolePermissionKeys(r.ID)
		out = append(out, roleWithKeys{RBACRole: r, Permissions: keys})
	}
	writeJSON(w, 200, map[string]any{"permissions": db.RBACPermissions, "roles": out})
}

// GET /api/rbac/users
// [merge] rbacUsersList omitted: OG's account management (db/users.go) owns identity.

// POST /api/rbac/users — create a named account. The password arrives in
// plaintext over the authenticated connection and is bcrypt-hashed here.
// [merge] rbacUserCreate omitted: OG's account management (db/users.go) owns identity.

// PUT /api/rbac/users/{id} — update display name / enabled / roles.
// [merge] rbacUserUpdate omitted: OG's account management (db/users.go) owns identity.

// PUT /api/rbac/users/{id}/password — admin reset. Bumps token_version: every
// previously issued token for the user dies immediately.
// [merge] rbacUserPassword omitted: OG's account management (db/users.go) owns identity.

// DELETE /api/rbac/users/{id}
// [merge] rbacUserDelete omitted: OG's account management (db/users.go) owns identity.

// GET /api/rbac/roles
func (s *Server) rbacRolesList(w http.ResponseWriter, r *http.Request) {
	roles, err := s.m.pg.ListRBACRoles()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, roles)
}

// POST/PUT /api/rbac/roles — create/update a custom role (system roles immutable).
func (s *Server) rbacRoleSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Scope       string   `json:"scope"`
		Permissions []string `json:"permissions"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	role, err := s.m.pg.UpsertRBACRole(body.ID, body.Name, body.Description, body.Scope, body.Permissions)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.sAudit(r, s.approver(r), "rbac", "save_role", "success", "saved role "+role.Name, nil)
	writeJSON(w, 200, role)
}

// DELETE /api/rbac/roles/{id}
func (s *Server) rbacRoleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.m.pg.DeleteRBACRole(id); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.sAudit(r, s.approver(r), "rbac", "delete_role", "success", "deleted role "+id, nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/audit/logs?category=&actor=&action=&result=&limit=&offset=
func (s *Server) auditLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	logs, total, err := s.m.pg.ListAuditLogs(q.Get("category"), q.Get("actor"), q.Get("action"), q.Get("result"), limit, offset)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": logs, "total": total})
}
