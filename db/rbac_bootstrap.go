package db

import (
	"strings"
	"time"
)

// BootstrapRBAC seeds the permission catalog, the four system roles and their
// grants. Ported from RedDragon (AntiFox, AGPL-3.0) and adapted for the merge:
// it no longer creates an account, because OG's users table is the single
// identity record (db/users.go). The builtin admin is created by
// BootstrapBuiltinAdmin, which this function calls when no break-glass user
// exists yet and a legacy password hash is available.
//
// Idempotent: system roles are rebuilt deterministically on every call.
func (d *DB) BootstrapRBAC(adminHash string) error {
	now := time.Now()
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for key, desc := range RBACPermissions {
		if _, err := tx.Exec(`INSERT INTO rbac_permissions(key, description) VALUES ($1,$2)
			ON CONFLICT (key) DO UPDATE SET description=EXCLUDED.description`, key, desc); err != nil {
			return err
		}
	}
	rows, err := tx.Query(`SELECT key FROM rbac_permissions`)
	if err != nil {
		return err
	}
	var stale []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		if _, ok := RBACPermissions[k]; !ok {
			stale = append(stale, k)
		}
	}
	rows.Close()
	for _, k := range stale {
		tx.Exec(`DELETE FROM rbac_role_permissions WHERE permission_key=$1`, k) //nolint:errcheck
		tx.Exec(`DELETE FROM rbac_permissions WHERE key=$1`, k)                 //nolint:errcheck
	}

	sysRoles := []RBACRole{
		{ID: RBACRoleAdmin, Name: "Administrator", Description: "Full platform management", Scope: RBACScopeAll, IsSystem: true},
		{ID: RBACRoleOperator, Name: "Operator", Description: "Runs day-to-day security workflows; cannot manage accounts or core configuration", Scope: RBACScopeAssigned, IsSystem: true},
		{ID: RBACRoleAuditor, Name: "Auditor", Description: "Read-only view of audit, monitoring and assets", Scope: RBACScopeAll, IsSystem: true},
		{ID: RBACRoleViewer, Name: "Viewer", Description: "Read-only access to authorized resources", Scope: RBACScopeAssigned, IsSystem: true},
	}
	for _, r := range sysRoles {
		if _, err := tx.Exec(`INSERT INTO rbac_roles(id,name,description,scope,is_system,created_at,updated_at)
			VALUES ($1,$2,$3,$4,true,$5,$5)
			ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description,
			scope=EXCLUDED.scope, is_system=true, updated_at=EXCLUDED.updated_at`,
			r.ID, r.Name, r.Description, r.Scope, now); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`DELETE FROM rbac_role_permissions WHERE role_id IN ($1,$2,$3,$4)`,
		RBACRoleAdmin, RBACRoleOperator, RBACRoleAuditor, RBACRoleViewer); err != nil {
		return err
	}
	for key := range RBACPermissions {
		if _, err := tx.Exec(`INSERT INTO rbac_role_permissions(role_id,permission_key) VALUES ($1,$2) ON CONFLICT DO NOTHING`, RBACRoleAdmin, key); err != nil {
			return err
		}
		isRead := strings.HasSuffix(key, ":read")
		switch {
		case key == "auth:self":
			for _, rid := range []string{RBACRoleOperator, RBACRoleAuditor, RBACRoleViewer} {
				tx.Exec(`INSERT INTO rbac_role_permissions(role_id,permission_key) VALUES ($1,$2) ON CONFLICT DO NOTHING`, rid, key) //nolint:errcheck
			}
		case isRead:
			for _, rid := range []string{RBACRoleOperator, RBACRoleAuditor, RBACRoleViewer} {
				tx.Exec(`INSERT INTO rbac_role_permissions(role_id,permission_key) VALUES ($1,$2) ON CONFLICT DO NOTHING`, rid, key) //nolint:errcheck
			}
		case strings.HasPrefix(key, "rbac:"), strings.HasPrefix(key, "config:"), strings.HasPrefix(key, "llm:"):
			// platform-management writes: admin only (already granted above)
		default:
			tx.Exec(`INSERT INTO rbac_role_permissions(role_id,permission_key) VALUES ($1,$2) ON CONFLICT DO NOTHING`, RBACRoleOperator, key) //nolint:errcheck
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	if strings.TrimSpace(adminHash) != "" {
		return d.BootstrapBuiltinAdmin("admin", adminHash)
	}
	return nil
}

// BootstrapBuiltinAdmin ensures exactly one break-glass local user exists and
// holds the Administrator role. Idempotent: a second call is a no-op. The
// account lives in users (OG identity); the grant lives in rbac_user_roles.
func (d *DB) BootstrapBuiltinAdmin(username, passwordHash string) error {
	var existing int64
	err := d.QueryRow(`SELECT id FROM users WHERE is_break_glass = true ORDER BY id LIMIT 1`).Scan(&existing)
	if err == nil {
		// already present — keep it, and make sure the admin grant exists
		_, err := d.Exec(`INSERT INTO rbac_user_roles(user_id, role_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, existing, RBACRoleAdmin)
		return err
	}
	u, err := d.CreateUser(NewUser{
		Username:     username,
		DisplayName:  username,
		PasswordHash: passwordHash,
		Source:       UserSourceLocal,
	})
	if err != nil {
		return err
	}
	if _, err := d.Exec(`UPDATE users SET is_break_glass = true WHERE id = $1`, u.ID); err != nil {
		return err
	}
	_, err = d.Exec(`INSERT INTO rbac_user_roles(user_id, role_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, u.ID, RBACRoleAdmin)
	return err
}
