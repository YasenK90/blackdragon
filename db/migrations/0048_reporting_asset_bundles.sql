-- Immutable reporting asset bundles and explicit restore state (Phase 9).
--
-- A bundle is one frozen, content-addressed snapshot of the reviewed reporting
-- assets for a company: either the initial baseline or an approved revision's
-- resulting asset bytes. The exact canonical manifest (JSON text) binds the
-- company, kind, proposal, parent bundle/proposal, Git revision and trusted
-- review digest, evaluation id/content/evidence digest, rubric revision/hash,
-- corpus/controls digests, locales, formats and every retained asset hash.
--
-- Asset bytes live in reporting_asset_files and are immutable once written.
-- Bundle manifests are immutable; only retention cleanup of unreferenced bundles
-- is possible through the store API. Referenced bundles (proposal links,
-- restore state, or a parent of another bundle) are never pruned.

CREATE TABLE IF NOT EXISTS reporting_asset_bundles (
    id                BIGSERIAL PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    kind              TEXT NOT NULL CHECK (kind IN ('baseline', 'revision')),
    proposal_id       BIGINT REFERENCES reporting_proposals(id) ON DELETE CASCADE,
    parent_bundle_id  BIGINT REFERENCES reporting_asset_bundles(id) ON DELETE SET NULL,
    manifest_digest   TEXT NOT NULL CHECK (manifest_digest ~ '^[a-f0-9]{64}$'),
    manifest_text     TEXT NOT NULL CHECK (length(manifest_text) BETWEEN 2 AND 16777216),
    created_by        TEXT NOT NULL CHECK (length(btrim(created_by)) > 0),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (jsonb_typeof(manifest_text::jsonb) = 'object'),
    CHECK ((kind = 'baseline' AND proposal_id IS NULL)
        OR (kind = 'revision' AND proposal_id IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_reporting_asset_bundles_baseline
    ON reporting_asset_bundles(company_id) WHERE kind = 'baseline';
CREATE UNIQUE INDEX IF NOT EXISTS uq_reporting_asset_bundles_proposal
    ON reporting_asset_bundles(company_id, proposal_id) WHERE proposal_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_reporting_asset_bundles_company_created
    ON reporting_asset_bundles(company_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_asset_bundles_parent
    ON reporting_asset_bundles(parent_bundle_id) WHERE parent_bundle_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS reporting_asset_files (
    bundle_id  BIGINT NOT NULL REFERENCES reporting_asset_bundles(id) ON DELETE CASCADE,
    path       TEXT NOT NULL CHECK (length(btrim(path)) > 0),
    digest     TEXT NOT NULL CHECK (digest ~ '^[a-f0-9]{64}$'),
    content    BYTEA NOT NULL,
    PRIMARY KEY (bundle_id, path)
);

-- One bundle per approved proposal. A proposal can receive its bundle only
-- while it is still pending (the decision transaction attaches it atomically);
-- this table is the durable link used by rollback and generation.
CREATE TABLE IF NOT EXISTS reporting_proposal_bundles (
    proposal_id BIGINT PRIMARY KEY REFERENCES reporting_proposals(id) ON DELETE CASCADE,
    bundle_id   BIGINT NOT NULL UNIQUE REFERENCES reporting_asset_bundles(id) ON DELETE CASCADE,
    attached_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Explicit restore state: set atomically by a rollback decision and cleared by
-- a later approval. target_proposal_id = 0 means the retained initial baseline.
-- While present, generation uses the retained bundle even when local skill
-- files have drifted. Direct bundle deletion is prevented by the store's
-- cleanup path; this table is one of its protected references.
CREATE TABLE IF NOT EXISTS reporting_restore_state (
    company_id        BIGINT PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    bundle_id         BIGINT NOT NULL REFERENCES reporting_asset_bundles(id) ON DELETE CASCADE,
    target_proposal_id BIGINT NOT NULL DEFAULT 0 CHECK (target_proposal_id >= 0),
    updated_by        TEXT NOT NULL CHECK (length(btrim(updated_by)) > 0),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Append-only audit for an explicit restore to the retained initial baseline.
-- Kept separate from reporting_proposal_decisions because there is no target
-- proposal row (proposal_id there is constrained > 0).
CREATE TABLE IF NOT EXISTS reporting_baseline_restore_decisions (
    id                      BIGSERIAL PRIMARY KEY,
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    previous_proposal_id    BIGINT NOT NULL CHECK (previous_proposal_id > 0),
    previous_proposal_digest TEXT NOT NULL CHECK (previous_proposal_digest ~ '^[a-f0-9]{64}$'),
    baseline_bundle_id      BIGINT NOT NULL REFERENCES reporting_asset_bundles(id) ON DELETE CASCADE,
    decided_by              TEXT NOT NULL CHECK (length(btrim(decided_by)) > 0),
    reason                  TEXT NOT NULL DEFAULT '',
    expected_current_id     BIGINT NOT NULL CHECK (expected_current_id > 0),
    expected_current_digest TEXT NOT NULL CHECK (expected_current_digest ~ '^[a-f0-9]{64}$'),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_reporting_baseline_restore_company
    ON reporting_baseline_restore_decisions(company_id, id DESC);
CREATE OR REPLACE FUNCTION reporting_baseline_restore_decisions_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_baseline_restore_decisions is append-only (decision %)', OLD.id;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_reporting_baseline_restore_decisions_append_only ON reporting_baseline_restore_decisions;
CREATE TRIGGER trg_reporting_baseline_restore_decisions_append_only BEFORE UPDATE ON reporting_baseline_restore_decisions
    FOR EACH ROW EXECUTE FUNCTION reporting_baseline_restore_decisions_append_only();

-- Append-only integrity events (missing/corrupted retained content, drift).
CREATE TABLE IF NOT EXISTS reporting_integrity_events (
    id          BIGSERIAL PRIMARY KEY,
    company_id  BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    bundle_id   BIGINT NOT NULL DEFAULT 0 CHECK (bundle_id >= 0),
    proposal_id BIGINT NOT NULL DEFAULT 0 CHECK (proposal_id >= 0),
    reason_code TEXT NOT NULL CHECK (reason_code ~ '^[a-z0-9_.-]{1,64}$'),
    detail      TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_reporting_integrity_events_company
    ON reporting_integrity_events(company_id, id DESC);

-- Manifests and file bytes are immutable. DELETE is reserved for company
-- cascade and the protected cleanup method; UPDATE is always refused.
CREATE OR REPLACE FUNCTION reporting_asset_bundles_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_asset_bundles content is immutable (bundle %)', OLD.id;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_reporting_asset_bundles_immutable ON reporting_asset_bundles;
CREATE TRIGGER trg_reporting_asset_bundles_immutable BEFORE UPDATE ON reporting_asset_bundles
    FOR EACH ROW EXECUTE FUNCTION reporting_asset_bundles_immutable();

CREATE OR REPLACE FUNCTION reporting_asset_files_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_asset_files content is immutable (bundle %, path %)', OLD.bundle_id, OLD.path;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_reporting_asset_files_immutable ON reporting_asset_files;
CREATE TRIGGER trg_reporting_asset_files_immutable BEFORE UPDATE ON reporting_asset_files
    FOR EACH ROW EXECUTE FUNCTION reporting_asset_files_immutable();

CREATE OR REPLACE FUNCTION reporting_integrity_events_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_integrity_events is append-only (event %)', OLD.id;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_reporting_integrity_events_append_only ON reporting_integrity_events;
CREATE TRIGGER trg_reporting_integrity_events_append_only BEFORE UPDATE ON reporting_integrity_events
    FOR EACH ROW EXECUTE FUNCTION reporting_integrity_events_append_only();

-- Down
--
-- db/migrate.go is forward-only; the reversal is recorded here for the
-- scratch-database migration test, dependants before the tables they reference.
-- DROP TRIGGER IF EXISTS trg_reporting_baseline_restore_decisions_append_only ON reporting_baseline_restore_decisions;
-- DROP FUNCTION IF EXISTS reporting_baseline_restore_decisions_append_only();
-- DROP TABLE IF EXISTS reporting_baseline_restore_decisions;
-- DROP TRIGGER IF EXISTS trg_reporting_integrity_events_append_only ON reporting_integrity_events;
-- DROP FUNCTION IF EXISTS reporting_integrity_events_append_only();
-- DROP TABLE IF EXISTS reporting_integrity_events;
-- DROP TABLE IF EXISTS reporting_restore_state;
-- DROP TABLE IF EXISTS reporting_proposal_bundles;
-- DROP TRIGGER IF EXISTS trg_reporting_asset_files_immutable ON reporting_asset_files;
-- DROP FUNCTION IF EXISTS reporting_asset_files_immutable();
-- DROP TRIGGER IF EXISTS trg_reporting_asset_bundles_immutable ON reporting_asset_bundles;
-- DROP FUNCTION IF EXISTS reporting_asset_bundles_immutable();
-- DROP TABLE IF EXISTS reporting_asset_files;
-- DROP TABLE IF EXISTS reporting_asset_bundles;
