-- Reporting evaluation runs and explicit baseline/candidate pairing (Phase 8B).
--
-- A run is one owner-started evaluation of a frozen reporting draft. It records
-- the exact canonical draft bytes and digest, the frozen rubric/corpus/reviewer
-- and comparison controls, the improvement target and acceptable variation
-- declared before scoring, and the two resulting evaluations (baseline and
-- candidate). The run id is stable for retries: (company_id, idempotency_key)
-- is unique, and the same key with a different frozen draft is refused rather
-- than silently returning a stale result.
--
-- The draft starts with no evaluation reference; editing any draft field changes
-- its digest and therefore cannot be matched by a previous run. Neither the run
-- nor its evaluations can activate a proposal: a proposal still needs an owner
-- decision and its own eligibility checks.

CREATE TABLE IF NOT EXISTS reporting_evaluation_runs (
    id                      BIGSERIAL PRIMARY KEY,
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    idempotency_key         TEXT NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 256),
    draft_json              TEXT NOT NULL CHECK (length(draft_json) BETWEEN 2 AND 4194304),
    draft_digest            TEXT NOT NULL CHECK (draft_digest ~ '^[a-f0-9]{64}$'),
    content_digest          TEXT NOT NULL CHECK (content_digest ~ '^[a-f0-9]{64}$'),
    evaluation_input_id     TEXT NOT NULL CHECK (evaluation_input_id ~ '^[a-f0-9]{64}$'),
    baseline_output_digest  TEXT NOT NULL CHECK (baseline_output_digest ~ '^[a-f0-9]{64}$'),
    candidate_output_digest TEXT NOT NULL CHECK (candidate_output_digest ~ '^[a-f0-9]{64}$'),
    rubric_revision         TEXT NOT NULL CHECK (length(btrim(rubric_revision)) > 0),
    rubric_hash             TEXT NOT NULL CHECK (rubric_hash ~ '^[a-f0-9]{64}$'),
    corpus_id               TEXT NOT NULL CHECK (length(btrim(corpus_id)) > 0),
    corpus_digest           TEXT NOT NULL CHECK (corpus_digest ~ '^[a-f0-9]{64}$'),
    corpus_cases            INT NOT NULL CHECK (corpus_cases > 0),
    reviewer_identity       TEXT NOT NULL CHECK (length(btrim(reviewer_identity)) > 0),
    subject_identity        TEXT NOT NULL CHECK (length(btrim(subject_identity)) > 0),
    controls                JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(controls) = 'object'),
    improvement_target      TEXT NOT NULL CHECK (length(btrim(improvement_target)) > 0),
    acceptable_variation    TEXT NOT NULL CHECK (length(btrim(acceptable_variation)) > 0),
    calibration             TEXT NOT NULL DEFAULT 'unknown'
                            CHECK (calibration IN ('unknown', 'passed', 'failed')),
    status                  TEXT NOT NULL DEFAULT 'running'
                            CHECK (status IN ('running', 'scored', 'blocked', 'failed', 'unavailable')),
    reason_code             TEXT NOT NULL DEFAULT '',
    error_detail            TEXT NOT NULL DEFAULT '',
    baseline_evaluation_id  BIGINT REFERENCES reporting_evaluations(id) ON DELETE SET NULL,
    candidate_evaluation_id BIGINT REFERENCES reporting_evaluations(id) ON DELETE SET NULL,
    created_by              TEXT NOT NULL CHECK (length(btrim(created_by)) > 0),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at            TIMESTAMPTZ,
    CHECK (subject_identity <> reviewer_identity),
    UNIQUE (company_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS idx_reporting_evaluation_runs_company_created
    ON reporting_evaluation_runs(company_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_evaluation_runs_candidate
    ON reporting_evaluation_runs(candidate_evaluation_id)
    WHERE candidate_evaluation_id IS NOT NULL;

-- Explicit pairing metadata for new baseline/candidate comparisons. Legacy
-- comparison rows (same content_digest/rubric) keep empty strings and continue
-- to be validated by the original digest+rubric rule.
ALTER TABLE reporting_evaluation_comparisons
    ADD COLUMN IF NOT EXISTS evaluation_input_id TEXT NOT NULL DEFAULT '';
ALTER TABLE reporting_evaluation_comparisons
    ADD COLUMN IF NOT EXISTS baseline_output_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE reporting_evaluation_comparisons
    ADD COLUMN IF NOT EXISTS candidate_output_digest TEXT NOT NULL DEFAULT '';

-- Down
--
-- db/migrate.go is forward-only; the reversal is recorded here for the
-- scratch-database migration test, dependants before the table they reference.
-- ALTER TABLE reporting_evaluation_comparisons DROP COLUMN IF EXISTS candidate_output_digest;
-- ALTER TABLE reporting_evaluation_comparisons DROP COLUMN IF EXISTS baseline_output_digest;
-- ALTER TABLE reporting_evaluation_comparisons DROP COLUMN IF EXISTS evaluation_input_id;
-- DROP TABLE IF EXISTS reporting_evaluation_runs;
