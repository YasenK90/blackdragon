-- Ported from RedDragon (AntiFox, AGPL-3.0) — Phase 2G RBAC + platform audit.
-- Adapted: OG's users table is the identity record, so rbac_users is not created.
-- rbac_user_roles.user_id references users(id); a deleted user takes only its
-- role grants with it. audit_logs.user_id is ON DELETE SET NULL so history survives.

CREATE TABLE IF NOT EXISTS rbac_roles (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    scope       TEXT NOT NULL DEFAULT 'assigned',   -- all | assigned | own
    is_system   BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS rbac_permissions (
    key         TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS rbac_role_permissions (
    role_id        TEXT NOT NULL REFERENCES rbac_roles(id) ON DELETE CASCADE,
    permission_key TEXT NOT NULL,
    PRIMARY KEY (role_id, permission_key)
);

CREATE TABLE IF NOT EXISTS rbac_user_roles (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id TEXT NOT NULL REFERENCES rbac_roles(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, role_id)
);
CREATE INDEX IF NOT EXISTS idx_rbac_user_roles_user ON rbac_user_roles(user_id);
CREATE INDEX IF NOT EXISTS idx_rbac_role_perms_role ON rbac_role_permissions(role_id);

-- Platform operation/login audit. best-effort writes; never blocks the action.
CREATE TABLE IF NOT EXISTS audit_logs (
    id         BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    user_id    BIGINT REFERENCES users(id) ON DELETE SET NULL, -- NULL survives user deletion
    actor      TEXT NOT NULL DEFAULT '',   -- acting username at the time of the event
    category   TEXT NOT NULL DEFAULT '',   -- auth / rbac / task / ...
    action     TEXT NOT NULL DEFAULT '',   -- login / login_failed / create_user / ...
    result     TEXT NOT NULL DEFAULT 'success', -- success / fail
    ip         TEXT NOT NULL DEFAULT '',
    message    TEXT NOT NULL DEFAULT '',
    detail     JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_id ON audit_logs(id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor);
CREATE INDEX IF NOT EXISTS idx_audit_logs_cat ON audit_logs(category, action);
