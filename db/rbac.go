package db

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Multi-user RBAC data layer (RedDragon Phase 2G, ported from AntiFox under
// AGPL-3.0; PostgreSQL, module:action permission catalog + roles with resource
// scope + users with token_version revocation). BlackDragon's legacy single-admin
// login is preserved separately — these tables only serve named accounts.

const (
	RBACRoleAdmin    = "admin"
	RBACRoleOperator = "operator"
	RBACRoleAuditor  = "auditor"
	RBACRoleViewer   = "viewer"

	RBACScopeAll      = "all"
	RBACScopeAssigned = "assigned"
	RBACScopeOwn      = "own"
)

// RBACPermissions —— 平台权限目录（module:action），按 AntiFox 实际模块定义。
var RBACPermissions = map[string]string{
	"auth:self":        "manage own sessions and password",
	"dashboard:read":   "view the dashboard overview",
	"task:read":        "view tasks / exploration graphs / sessions",
	"task:write":       "create / control tasks, send chat steering",
	"task:delete":      "delete tasks",
	"finding:read":     "view findings",
	"finding:write":    "create / update findings",
	"finding:delete":   "delete findings",
	"traffic:read":     "view recorded traffic",
	"asset:read":       "view assets / companies",
	"asset:write":      "create / import / sync assets",
	"asset:delete":     "delete assets",
	"llm:read":         "view LLM configuration",
	"llm:write":        "manage LLM configuration and models",
	"agent:read":       "view agent configuration",
	"agent:write":      "manage agents / prompts / triggers",
	"mcp:read":         "view MCP servers",
	"mcp:write":        "manage MCP servers",
	"skill:read":       "view skills",
	"skill:write":      "create / update skills",
	"skill:delete":     "delete skills",
	"tool:read":        "view tools",
	"tool:write":       "manage tools / custom tools",
	"intercept:read":   "view intercept rules / approvals",
	"intercept:write":  "manage intercept rules / decide approvals",
	"log:read":         "view backend logs / audit trail",
	"config:read":      "view system settings",
	"config:write":     "change system settings",
	"knowledge:read":   "view the knowledge base / search it",
	"knowledge:write":  "create / update knowledge documents, configure the embedder",
	"knowledge:delete": "delete knowledge documents",
	"report:read":      "view / download reports, templates and report settings",
	"report:write":     "generate reports, manage templates and report settings",
	"report:delete":    "delete reports / templates",
	"rbac:read":        "view users / roles / permissions",
	"rbac:write":       "manage users / roles / permissions",
}

// RBACUser is the authorization view of an OG identity row (db/users.go).
// Id is the users.id as text so the role tables, which predate the merge, keep
// their TEXT keys; identity itself lives in one place only.
type RBACUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Enabled     bool   `json:"enabled"`
	IsBuiltin   bool   `json:"is_builtin"`
}

// RBACRole 角色（权限集合 + 资源范围）。
type RBACRole struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Scope       string    `json:"scope"`
	IsSystem    bool      `json:"is_system"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// RBACAccess 某用户解析后的授权画像。
type RBACAccess struct {
	User        RBACUser        `json:"user"`
	Roles       []RBACRole      `json:"roles"`
	Permissions map[string]bool `json:"permissions"`
	Scope       string          `json:"scope"`
}

func newRBACID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func mergeScope(a, b string) string {
	if a == RBACScopeAll || b == RBACScopeAll {
		return RBACScopeAll
	}
	if a == RBACScopeAssigned || b == RBACScopeAssigned {
		return RBACScopeAssigned
	}
	return RBACScopeOwn
}

// RBACNeedsBootstrap 报告是否还没有任何平台用户（首启需迁移/建 admin）。
// [merge] RBACNeedsBootstrap omitted: identity is OG's users table (db/users.go).

// BootstrapRBAC 幂等地播种权限目录 + 4 个系统角色 + 授权；
// 若无用户且传入 adminHash，则用它建内置 admin 账号（从旧单用户密码迁移）。
// [merge] BootstrapRBAC omitted: identity is OG's users table (db/users.go).

// [merge] scanRBACUser omitted: identity is OG's users table (db/users.go).

const rbacUserCols = `id,username,display_name,password_hash,enabled,is_builtin,token_version,created_at,updated_at`

// [merge] GetRBACUserByUsername omitted: identity is OG's users table (db/users.go).

// [merge] GetRBACUserByID omitted: identity is OG's users table (db/users.go).

// ResolveRBACAccess 解析某用户的角色 + 权限 + 综合 scope。
func (d *DB) ResolveRBACAccess(userID int64) (*RBACAccess, error) {
	u, err := d.GetUserByID(userID)
	if err != nil || u == nil {
		return nil, err
	}
	uid := strconv.FormatInt(u.ID, 10)
	acc := &RBACAccess{User: RBACUser{ID: uid, Username: u.Username,
		DisplayName: u.DisplayName, Enabled: u.DisabledAt == nil,
		IsBuiltin: u.IsBreakGlass}, Permissions: map[string]bool{}, Scope: RBACScopeOwn}
	rows, err := d.Query(`SELECT r.id,r.name,r.description,r.scope,r.is_system,r.created_at,r.updated_at
		FROM rbac_roles r JOIN rbac_user_roles ur ON ur.role_id=r.id WHERE ur.user_id=$1 ORDER BY r.is_system DESC, r.name`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r RBACRole
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Scope, &r.IsSystem, &r.CreatedAt, &r.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		acc.Roles = append(acc.Roles, r)
		acc.Scope = mergeScope(acc.Scope, r.Scope)
	}
	rows.Close()
	prows, err := d.Query(`SELECT DISTINCT rp.permission_key FROM rbac_role_permissions rp
		JOIN rbac_user_roles ur ON ur.role_id=rp.role_id WHERE ur.user_id=$1`, userID)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var k string
		if err := prows.Scan(&k); err != nil {
			return nil, err
		}
		acc.Permissions[k] = true
	}
	return acc, prows.Err()
}

// [merge] ListRBACUsers omitted: identity is OG's users table (db/users.go).

// [merge] ListRBACUserRoleIDs omitted: identity is OG's users table (db/users.go).

// [merge] CreateRBACUser omitted: identity is OG's users table (db/users.go).

// [merge] UpdateRBACUser omitted: identity is OG's users table (db/users.go).

// [merge] UpdateRBACUserPassword omitted: identity is OG's users table (db/users.go).

// [merge] DeleteRBACUser omitted: identity is OG's users table (db/users.go).

// ----- 角色 -----

func (d *DB) ListRBACRoles() ([]RBACRole, error) {
	rows, err := d.Query(`SELECT id,name,description,scope,is_system,created_at,updated_at FROM rbac_roles ORDER BY is_system DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RBACRole
	for rows.Next() {
		var r RBACRole
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Scope, &r.IsSystem, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) GetRBACRoleByID(id string) (*RBACRole, error) {
	var r RBACRole
	err := d.QueryRow(`SELECT id,name,description,scope,is_system,created_at,updated_at FROM rbac_roles WHERE id=$1`, strings.TrimSpace(id)).
		Scan(&r.ID, &r.Name, &r.Description, &r.Scope, &r.IsSystem, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) ListRBACRolePermissionKeys(roleID string) ([]string, error) {
	rows, err := d.Query(`SELECT permission_key FROM rbac_role_permissions WHERE role_id=$1 ORDER BY permission_key`, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// UpsertRBACRole 新建/更新自定义角色（系统角色不可改）。
func (d *DB) UpsertRBACRole(id, name, description, scope string, permKeys []string) (*RBACRole, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("role name is required")
	}
	if scope != RBACScopeAll && scope != RBACScopeAssigned && scope != RBACScopeOwn {
		scope = RBACScopeAssigned
	}
	if id == RBACRoleAdmin || id == RBACRoleOperator || id == RBACRoleAuditor || id == RBACRoleViewer {
		return nil, errors.New("system roles cannot be edited")
	}
	if strings.TrimSpace(id) == "" {
		id = newRBACID()
	}
	now := time.Now()
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO rbac_roles(id,name,description,scope,is_system,created_at,updated_at)
		VALUES ($1,$2,$3,$4,false,$5,$5)
		ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description, scope=EXCLUDED.scope, updated_at=EXCLUDED.updated_at`,
		id, name, strings.TrimSpace(description), scope, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM rbac_role_permissions WHERE role_id=$1`, id); err != nil {
		return nil, err
	}
	for _, k := range permKeys {
		if k = strings.TrimSpace(k); k == "" {
			continue
		}
		if _, ok := RBACPermissions[k]; !ok {
			return nil, errors.New("unknown permission: " + k)
		}
		if _, err := tx.Exec(`INSERT INTO rbac_role_permissions(role_id,permission_key) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, k); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetRBACRoleByID(id)
}

func (d *DB) DeleteRBACRole(id string) error {
	id = strings.TrimSpace(id)
	if id == RBACRoleAdmin || id == RBACRoleOperator || id == RBACRoleAuditor || id == RBACRoleViewer {
		return errors.New("system roles cannot be deleted")
	}
	_, err := d.Exec(`DELETE FROM rbac_roles WHERE id=$1 AND is_system=false`, id)
	return err
}
