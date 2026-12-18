-- Reporting usage accounting and operations monitoring (Phase 7 of the
-- reporting-learning plan, docs/hermes-inspired-self-improvement-plan.md
-- §§ 13, 14).
--
-- One row per generation-time reporting-learning decision: which mode was
-- configured, what actually happened to the deliverable, and which
-- owner-approved proposal (if any) was bound. This is deliberately the minimum
-- metadata needed to monitor quality, reliability and fallback:
--
--   * company_id is NOT NULL and every read is filtered by it. A missing or
--     ambiguous audience is never written as a NULL/"shared" row;
--   * proposal_id 0 means baseline (no approved revision was bound). A positive
--     id must name an approved proposal in the same company whose digest
--     matches, so a usage row cannot claim a cross-company or unverifiable
--     revision;
--   * mode is observe | shadow | approved. "off" is absent because the default
--     mode records nothing at all — learning falling back to baseline must not
--     leave usage rows that could later look like activity;
--   * outcome distinguishes successful use from fallback:
--       applied   an approved revision was consumed by the deliverable
--       fallback  approved mode was configured but baseline/defaults were used
--       observed  observe mode recorded a measurement; deliverable unchanged
--       shadow    shadow mode evaluated separately; deliverable unchanged
--   * reason and task_id are bounded, sanitized, operator-facing text. No
--     report content, evidence, model output or feedback text is stored here.
--
-- Rows are append-only (an UPDATE trigger refuses changes). DELETE is allowed
-- for company deletion (ON DELETE CASCADE) and for bounded retention pruning;
-- no code path in this phase deletes usage on its own.
--
-- Nothing here can activate, approve or promote guidance: writing a usage row
-- never changes a proposal status or the current pointer.

-- Up

CREATE TABLE IF NOT EXISTS reporting_usage (
    id              BIGSERIAL PRIMARY KEY,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    -- 0 = baseline. Positive values are checked against reporting_proposals by
    -- db.RecordReportingUsage before the insert.
    proposal_id     BIGINT NOT NULL DEFAULT 0 CHECK (proposal_id >= 0),
    proposal_digest TEXT NOT NULL DEFAULT '' CHECK (
        (proposal_id = 0 AND proposal_digest = '') OR
        (proposal_id > 0 AND proposal_digest ~ '^[a-f0-9]{64}$')
    ),
    task_id         TEXT NOT NULL DEFAULT '' CHECK (length(task_id) <= 256),
    mode            TEXT NOT NULL CHECK (mode IN ('observe', 'shadow', 'approved')),
    outcome         TEXT NOT NULL CHECK (outcome IN ('applied', 'fallback', 'observed', 'shadow')),
    reason          TEXT NOT NULL DEFAULT '' CHECK (length(reason) <= 512),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Mode and outcome cannot contradict each other: an "applied" row is
    -- always approved mode with a bound revision; "observed" is observe mode;
    -- "shadow" is shadow mode. Only approved mode can fall back.
    CHECK (
        (outcome = 'applied'  AND mode = 'approved' AND proposal_id > 0) OR
        (outcome = 'fallback' AND mode = 'approved') OR
        (outcome = 'observed' AND mode = 'observe') OR
        (outcome = 'shadow'   AND mode = 'shadow')
    )
);

-- Monitoring reads by company and time; the descending order matches the
-- stats/backlog queries.
CREATE INDEX IF NOT EXISTS idx_reporting_usage_company_created
    ON reporting_usage(company_id, created_at DESC, id DESC);
-- Fallback review and "how reliable is approved mode?" reads.
CREATE INDEX IF NOT EXISTS idx_reporting_usage_company_outcome
    ON reporting_usage(company_id, outcome, created_at DESC, id DESC);
-- Retention pruning (DELETE ... WHERE created_at < cutoff) without a scan.
CREATE INDEX IF NOT EXISTS idx_reporting_usage_created
    ON reporting_usage(created_at);

-- Usage accounting is an append-only audit trail. A direct UPDATE that would
-- rewrite history is refused; DELETE stays available for company deletion and
-- an operator-run retention policy.
CREATE OR REPLACE FUNCTION reporting_usage_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_usage is append-only (usage %)', OLD.id;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_reporting_usage_append_only ON reporting_usage;
CREATE TRIGGER trg_reporting_usage_append_only BEFORE UPDATE ON reporting_usage
    FOR EACH ROW EXECUTE FUNCTION reporting_usage_append_only();

-- Down
--
-- db/migrate.go is forward-only, so the reversal is recorded here as commented
-- statements. db/reporting_usage_test.go executes them in this order to prove
-- 0046 reverses cleanly.
-- DROP TRIGGER IF EXISTS trg_reporting_usage_append_only ON reporting_usage;
-- DROP FUNCTION IF EXISTS reporting_usage_append_only();
-- DROP TABLE IF EXISTS reporting_usage;
