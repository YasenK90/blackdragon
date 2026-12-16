-- Report evaluations (Phase 5 of the reporting-learning plan).
--
-- One row per independent evaluation of a report: a candidate's content digest,
-- the rubric revision it was scored with, who was evaluated and who reviewed,
-- and what calibration said about the judge. Results are per criterion, so a
-- report is never reduced to one opaque score, and comparisons pair a baseline
-- evaluation with a candidate evaluation on the same criterion.
--
-- Nothing here can activate, approve or promote guidance. There is deliberately
-- no promotable/approved/active/enabled column and no "current revision"
-- pointer: eligibility is derived from calibration, gate results and criteria
-- completeness at read time, never copied into a mutable flag that can drift.
--
-- Digest identity: content_digest is the SHA-256 of the exact report content.
-- Two evaluations are comparable only when their digest and rubric revision
-- match; storing both on every row is what makes that checkable after the fact.
--
-- Self-review is refused by the storage layer, not only by Go:
-- CHECK (subject_identity <> reviewer_identity). A row that records an
-- evaluator grading their own work cannot be written at all.

-- Up

CREATE TABLE IF NOT EXISTS reporting_evaluations (
    id                BIGSERIAL PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    content_digest    TEXT NOT NULL CHECK (content_digest ~ '^[a-f0-9]{64}$'),
    rubric_revision   TEXT NOT NULL CHECK (length(btrim(rubric_revision)) > 0),
    subject_identity  TEXT NOT NULL CHECK (length(btrim(subject_identity)) > 0),
    reviewer_identity TEXT NOT NULL CHECK (length(btrim(reviewer_identity)) > 0),
    -- Judged calibration of the evaluator itself: unknown until it has been
    -- measured against known-good and known-bad fixtures.
    calibration       TEXT NOT NULL CHECK (calibration IN ('unknown', 'passed', 'failed')),
    -- What the evaluation itself could report. "blocked" means it refused to
    -- score; it never means "promoted".
    status            TEXT NOT NULL CHECK (status IN ('scored', 'blocked', 'failed', 'unavailable')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (subject_identity <> reviewer_identity)
);
CREATE INDEX IF NOT EXISTS idx_reporting_evaluations_company_created
    ON reporting_evaluations(company_id, created_at DESC, id DESC);

-- Per-criterion outcome of one evaluation. UNIQUE (evaluation_id, criterion_id)
-- is what makes "every required criterion returned exactly once" checkable after
-- the fact: a duplicate is a write error, never a silent overwrite.
CREATE TABLE IF NOT EXISTS reporting_evaluation_results (
    id                 BIGSERIAL PRIMARY KEY,
    evaluation_id      BIGINT NOT NULL REFERENCES reporting_evaluations(id) ON DELETE CASCADE,
    criterion_id       TEXT NOT NULL CHECK (length(btrim(criterion_id)) > 0),
    cases_total        INT NOT NULL CHECK (cases_total >= 0),
    cases_passed       INT NOT NULL CHECK (cases_passed >= 0),
    cases_failed       INT NOT NULL CHECK (cases_failed >= 0),
    -- First-run failures are kept alongside retries: a retry that succeeds does
    -- not erase the failure that preceded it.
    first_run_failures INT NOT NULL CHECK (first_run_failures >= 0),
    -- NULL means the cost or latency was NOT measured, which is not zero.
    cost_micros        BIGINT CHECK (cost_micros IS NULL OR cost_micros >= 0),
    latency_ms         BIGINT CHECK (latency_ms IS NULL OR latency_ms >= 0),
    failure_detail     TEXT NOT NULL DEFAULT '',
    UNIQUE (evaluation_id, criterion_id)
);

-- Paired comparison of a baseline evaluation and a candidate evaluation, one
-- row per criterion. Operational counters live beside the pass counts so a
-- quality change is never read without the cost of producing it.
CREATE TABLE IF NOT EXISTS reporting_evaluation_comparisons (
    id                      BIGSERIAL PRIMARY KEY,
    baseline_evaluation_id  BIGINT NOT NULL REFERENCES reporting_evaluations(id) ON DELETE CASCADE,
    candidate_evaluation_id BIGINT NOT NULL REFERENCES reporting_evaluations(id) ON DELETE CASCADE,
    criterion_id            TEXT NOT NULL CHECK (length(btrim(criterion_id)) > 0),
    baseline_passed         INT NOT NULL CHECK (baseline_passed >= 0),
    candidate_passed        INT NOT NULL CHECK (candidate_passed >= 0),
    cases_total             INT NOT NULL CHECK (cases_total >= 0),
    rendering_errors        INT NOT NULL DEFAULT 0 CHECK (rendering_errors >= 0),
    fallback_count          INT NOT NULL DEFAULT 0 CHECK (fallback_count >= 0),
    persistence_failures    INT NOT NULL DEFAULT 0 CHECK (persistence_failures >= 0),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (baseline_evaluation_id, candidate_evaluation_id, criterion_id)
);
-- The unique key already indexes the baseline side; index the candidate side so
-- ON DELETE CASCADE does not scan the whole table.
CREATE INDEX IF NOT EXISTS idx_reporting_evaluation_comparisons_candidate
    ON reporting_evaluation_comparisons(candidate_evaluation_id);

-- Down
--
-- db/migrate.go is forward-only, so the reversal is recorded here as commented
-- statements. db/reporting_evaluations_test.go executes them in this order to
-- prove 0042 reverses cleanly, children before parents (foreign-key order).
-- DROP TABLE IF EXISTS reporting_evaluation_comparisons;
-- DROP TABLE IF EXISTS reporting_evaluation_results;
-- DROP TABLE IF EXISTS reporting_evaluations;
