-- Explicit company-scoped reporting owners (Phase 6).
--
-- A reporting owner is a named human account that may approve, reject or roll
-- back reporting guidance for one company. Membership is an explicit row: it
-- is never derived from an RBAC role, the administrator flag, a task creator or
-- any other identity, and this migration seeds no rows. A company with no rows
-- has no owners, so an owner decision is denied until an operator grants one
-- deliberately.
--
-- Scoping is the pair (company_id, user_id): the same account can own one
-- company without owning another. Deleting either side removes the membership;
-- a disabled account keeps its row but is denied at decision time by the live
-- user check in db/reporting_owners.go, so re-enabling it restores the rights
-- the operator granted rather than silently reassigning them.
--
-- Deliberately absent:
--   * no created_by/audit columns — the proposal decision history records the
--     decision and actor; this table only says who is eligible;
--   * no "role", "admin" or "auto" flag — admin-shaped accounts are not owners
--     unless the row exists;
--   * no trigger that adds an owner — assignment is a store call, never seeding.
CREATE TABLE IF NOT EXISTS reporting_owners (
    company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (company_id, user_id)
);

-- The primary key already indexes the company side. Index the user side so a
-- user deletion (ON DELETE CASCADE) and "which companies does this account
-- own?" do not scan the whole table.
CREATE INDEX IF NOT EXISTS idx_reporting_owners_user
    ON reporting_owners(user_id);

-- Down
--
-- db/migrate.go is forward-only, so the reversal is recorded here as a
-- commented statement. db/reporting_owners_test.go executes it to prove 0045
-- reverses cleanly.
-- DROP TABLE IF EXISTS reporting_owners;
