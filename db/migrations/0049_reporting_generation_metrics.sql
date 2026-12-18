-- Reporting generation manifests and metric events (Phase 10B).
--
-- A manifest is one historical record per generated reporting artifact, even
-- when a later generation has identical inputs; the existing report_snapshots
-- table keeps one row per (task, bundle) and is left untouched. The manifest
-- stores the exact canonical frozen bundle bytes, their digest, the SHA-256 of
-- the final artifact bytes, the artifact size and the report row when one was
-- persisted. Manifests are append-only and immutable once written.
--
-- A metric event records one build/generation attempt (delivered or failed),
-- including latency, tokens/cost when measured (NULL means unavailable, never
-- zero), rendering errors, fallback counts, persistence failures, snapshot
-- integrity, unavailable controls and the attempt number within a company and
-- task. Every attempt is a new row: a successful retry never erases the
-- first-run failure that preceded it. Both tables are company-scoped metadata;
-- they store no report text, evidence, prompts, model output or credentials.

-- Up

CREATE TABLE IF NOT EXISTS reporting_generation_manifests (
    id              BIGSERIAL PRIMARY KEY,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    task_id         TEXT NOT NULL CHECK (length(btrim(task_id)) BETWEEN 1 AND 256),
    -- Historical id only (no FK): deleting a report must not UPDATE this immutable row.
    report_id       BIGINT,
    format          TEXT NOT NULL CHECK (format IN ('docx', 'md', 'sarif')),
    locale          TEXT NOT NULL DEFAULT '' CHECK (length(locale) <= 64),
    mode            TEXT NOT NULL CHECK (mode IN ('observe', 'shadow', 'approved')),
    outcome         TEXT NOT NULL DEFAULT '' CHECK (length(outcome) <= 32),
    bundle_digest   TEXT NOT NULL CHECK (bundle_digest ~ '^[a-f0-9]{64}$'),
    -- Exact canonical bundle bytes; TEXT so the stored bytes still hash to
    -- bundle_digest after a round trip through PostgreSQL.
    bundle          TEXT NOT NULL CHECK (
        length(bundle) BETWEEN 2 AND 16777216 AND jsonb_typeof(bundle::jsonb) = 'object'
    ),
    output_digest   TEXT NOT NULL CHECK (output_digest ~ '^[a-f0-9]{64}$'),
    output_size     BIGINT NOT NULL CHECK (output_size >= 0),
    manifest_digest TEXT NOT NULL CHECK (manifest_digest ~ '^[a-f0-9]{64}$'),
    app_revision    TEXT NOT NULL DEFAULT '' CHECK (length(app_revision) <= 256),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_reporting_generation_manifests_company_created
    ON reporting_generation_manifests(company_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_generation_manifests_task
    ON reporting_generation_manifests(company_id, task_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_generation_manifests_report
    ON reporting_generation_manifests(report_id) WHERE report_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS reporting_generation_metrics (
    id                   BIGSERIAL PRIMARY KEY,
    company_id           BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    -- Historical link only (no FK): deletion/retention must not UPDATE this append-only row.
    manifest_id          BIGINT,
    task_id              TEXT NOT NULL CHECK (length(btrim(task_id)) BETWEEN 1 AND 256),
    report_id            BIGINT,
    format               TEXT NOT NULL CHECK (format IN ('docx', 'md', 'sarif')),
    locale               TEXT NOT NULL DEFAULT '' CHECK (length(locale) <= 64),
    mode                 TEXT NOT NULL CHECK (mode IN ('off', 'observe', 'shadow', 'approved')),
    status               TEXT NOT NULL CHECK (status IN ('delivered', 'failed')),
    failure_stage        TEXT NOT NULL DEFAULT '' CHECK (length(failure_stage) <= 64),
    error_code           TEXT NOT NULL DEFAULT '' CHECK (length(error_code) <= 128),
    attempt_no           INT NOT NULL CHECK (attempt_no > 0),
    first_run            BOOLEAN NOT NULL DEFAULT FALSE,
    retry                BOOLEAN NOT NULL DEFAULT FALSE,
    rendering_error      BOOLEAN NOT NULL DEFAULT FALSE,
    -- NULL means the measurement was unavailable, which is distinct from zero.
    latency_ms           BIGINT CHECK (latency_ms IS NULL OR latency_ms >= 0),
    input_tokens         BIGINT CHECK (input_tokens IS NULL OR input_tokens >= 0),
    output_tokens        BIGINT CHECK (output_tokens IS NULL OR output_tokens >= 0),
    cost_micros          BIGINT CHECK (cost_micros IS NULL OR cost_micros >= 0),
    fallback_count       INT NOT NULL DEFAULT 0 CHECK (fallback_count >= 0),
    persistence_failure  BOOLEAN NOT NULL DEFAULT FALSE,
    snapshot_integrity   TEXT NOT NULL DEFAULT 'unavailable'
                         CHECK (snapshot_integrity IN ('ok', 'missing', 'mismatch', 'unavailable')),
    unavailable_controls JSONB NOT NULL DEFAULT '[]'::jsonb
                         CHECK (jsonb_typeof(unavailable_controls) = 'array'),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, task_id, attempt_no)
);

CREATE INDEX IF NOT EXISTS idx_reporting_generation_metrics_company_created
    ON reporting_generation_metrics(company_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_generation_metrics_company_status
    ON reporting_generation_metrics(company_id, status, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_generation_metrics_manifest
    ON reporting_generation_metrics(manifest_id) WHERE manifest_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_reporting_generation_metrics_report
    ON reporting_generation_metrics(report_id) WHERE report_id IS NOT NULL;

-- Manifests and metric events are append-only history. UPDATE is always
-- refused; DELETE remains available for company cascade and bounded operator
-- retention.
CREATE OR REPLACE FUNCTION reporting_generation_manifests_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_generation_manifests is immutable (manifest %)', OLD.id;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_reporting_generation_manifests_immutable ON reporting_generation_manifests;
CREATE TRIGGER trg_reporting_generation_manifests_immutable BEFORE UPDATE ON reporting_generation_manifests
    FOR EACH ROW EXECUTE FUNCTION reporting_generation_manifests_immutable();

CREATE OR REPLACE FUNCTION reporting_generation_metrics_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_generation_metrics is append-only (metric %)', OLD.id;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_reporting_generation_metrics_append_only ON reporting_generation_metrics;
CREATE TRIGGER trg_reporting_generation_metrics_append_only BEFORE UPDATE ON reporting_generation_metrics
    FOR EACH ROW EXECUTE FUNCTION reporting_generation_metrics_append_only();

-- Down
--
-- db/migrate.go is forward-only; the reversal is recorded here for the
-- scratch-database migration test, dependants before the tables they reference.
-- DROP TRIGGER IF EXISTS trg_reporting_generation_metrics_append_only ON reporting_generation_metrics;
-- DROP FUNCTION IF EXISTS reporting_generation_metrics_append_only();
-- DROP TABLE IF EXISTS reporting_generation_metrics;
-- DROP TRIGGER IF EXISTS trg_reporting_generation_manifests_immutable ON reporting_generation_manifests;
-- DROP FUNCTION IF EXISTS reporting_generation_manifests_immutable();
-- DROP TABLE IF EXISTS reporting_generation_manifests;
