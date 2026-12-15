-- Structured human feedback about one generated report (Phase 2 of the
-- reporting-learning plan).
--
-- A feedback row is one reviewer's assessment of one report, tied to the exact
-- inputs that produced it: snapshot_id names the report_snapshots row, so a
-- correction can never float free of the generation it is about. Free text is
-- stored ALREADY REDACTED by the server (internal/privacy); redacted_count
-- records how many values were replaced so a reader knows the text was altered,
-- not just written that way.
--
-- Append-only: there is no update path. A reviewer changing their mind writes a
-- new row. Feedback is never an input to a report — nothing in the renderer
-- reads this table — so a row here cannot change active content, finding
-- verification or submission state.
--
-- Vocabularies are fixed and CHECKed here as well as in Go, so a bug cannot
-- store a category no later phase knows how to interpret. Deleting the snapshot
-- removes its feedback: a correction without its snapshot is meaningless.
CREATE TABLE IF NOT EXISTS report_feedback (
    id             BIGSERIAL PRIMARY KEY,
    snapshot_id    BIGINT NOT NULL REFERENCES report_snapshots(id) ON DELETE CASCADE,
    task_id        TEXT NOT NULL CHECK (length(btrim(task_id)) > 0),
    reviewer       TEXT NOT NULL CHECK (length(btrim(reviewer)) > 0),
    -- human = typed in the UI; import = brought in by an operator. Untrusted
    -- imported text follows the same validation as human input.
    source         TEXT NOT NULL DEFAULT 'human' CHECK (source IN ('human','import')),
    category       TEXT NOT NULL CHECK (category IN (
                       'accuracy','clarity','completeness','evidence','remediation',
                       'presentation','compliance','sensitive_data')),
    -- one value per category family: the accuracy/compliance/sensitive_data
    -- verdicts, or a 1-5 rating for the rating dimensions.
    verdict        TEXT NOT NULL CHECK (verdict IN (
                       'correct','incorrect','uncertain',
                       'pass','fail','unknown',
                       'present','absent',
                       '1','2','3','4','5')),
    reason         TEXT NOT NULL DEFAULT '',
    correction     TEXT NOT NULL DEFAULT '',
    redacted_count INTEGER NOT NULL DEFAULT 0 CHECK (redacted_count >= 0),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_report_feedback_snapshot
    ON report_feedback(snapshot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_report_feedback_task
    ON report_feedback(task_id, created_at DESC);
