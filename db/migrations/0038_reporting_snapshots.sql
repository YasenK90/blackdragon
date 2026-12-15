-- Reporting snapshots: the durable record of WHICH inputs produced one
-- generated report, so a report can be traced back to the exact resolved
-- content it was built from (Phase 1 of the reporting-learning plan).
--
-- A snapshot is one generation's resolved bundle: the locale, the skill files
-- that were read (and which fell back to a built-in default), their digests and
-- — later — the memory revisions selected for the generation. It is written
-- only after the artifact is generated successfully and its report row exists.
-- Persistence is best effort: a snapshot failure never fails a generation.
--
-- The bundle JSON is the Bundle struct as marshalled (report/bundle.go);
-- bundle_digest is the SHA-256 of that content and is what a later
-- reproduction compares. One row per (task, digest): regenerating with the same
-- inputs updates the report link instead of accumulating rows.
CREATE TABLE IF NOT EXISTS report_snapshots (
    id            BIGSERIAL PRIMARY KEY,
    task_id       TEXT NOT NULL DEFAULT '',
    -- the generated-report row this snapshot describes. NULL when the report
    -- row was deleted or could not be written; the snapshot is still the record
    -- of the inputs.
    report_id     BIGINT REFERENCES reports(id) ON DELETE SET NULL,
    bundle_digest TEXT NOT NULL CHECK (length(btrim(bundle_digest)) > 0),
    bundle        JSONB NOT NULL DEFAULT '{}'::jsonb,
    locale        TEXT NOT NULL DEFAULT '',
    app_revision  TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_report_snapshots_task_digest
    ON report_snapshots(task_id, bundle_digest);
CREATE INDEX IF NOT EXISTS idx_report_snapshots_created
    ON report_snapshots(created_at DESC);

-- Append-only decision history for reporting-learning actions (a snapshot
-- recorded now; revision approval and rollback in later phases). subject_kind
-- names what the decision is about so one table serves every subject without
-- the deciding actor being able to rewrite prior decisions.
CREATE TABLE IF NOT EXISTS report_decisions (
    id            BIGSERIAL PRIMARY KEY,
    subject_kind  TEXT NOT NULL CHECK (length(btrim(subject_kind)) > 0),
    subject_id    BIGINT NOT NULL,
    actor         TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL CHECK (length(btrim(action)) > 0),
    reason        TEXT NOT NULL DEFAULT '',
    before_digest TEXT NOT NULL DEFAULT '',
    after_digest  TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_report_decisions_subject
    ON report_decisions(subject_kind, subject_id, created_at DESC);
