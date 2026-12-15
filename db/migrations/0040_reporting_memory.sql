-- Candidate reporting memory: reviewable guidance derived from reviewer
-- feedback (Phase 3 of the reporting-learning plan).
--
-- A memory ITEM is one slot — a feedback category for one report section, in
-- one locale, for one audience. A REVISION is immutable content at that slot;
-- a new correction is a new revision, never an update. A SOURCE says why the
-- revision is believed: the feedback rows it was derived from, or a manual
-- evidence reference. Nothing here is active: no status means "in production",
-- and report_memory_items has no pointer to a live revision, so a row cannot be
-- promoted into the report renderer by being written. Phase 4 adds the explicit
-- activation decision on top; this phase only records candidates.
--
-- Audience safety: company_id NULL means the audience is UNAVAILABLE (the
-- task's operator-approved company was missing or ambiguous), never "global".
-- A non-NULL audience is restricted memory: deleting the company deletes the
-- memory (ON DELETE CASCADE), so restricted guidance can never become shared.
-- The partial unique index gives each available audience one item per slot; an
-- unavailable slot may repeat because it grants nobody anything.
CREATE TABLE IF NOT EXISTS report_memory_items (
    id         BIGSERIAL PRIMARY KEY,
    category   TEXT NOT NULL CHECK (category IN (
                   'accuracy','clarity','completeness','evidence','remediation',
                   'presentation','compliance','sensitive_data')),
    company_id BIGINT REFERENCES companies(id) ON DELETE CASCADE, -- NULL = unavailable audience
    section    TEXT NOT NULL CHECK (section IN (
                   'executive_summary','findings','remediation','compliance',
                   'formatting','privacy','methodology','appendix')),
    locale     TEXT NOT NULL DEFAULT '',
    pinned     BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- One item per slot within an available audience. company_id is the audience,
-- so two companies never share an item, and one company has one per slot.
CREATE UNIQUE INDEX IF NOT EXISTS uq_report_memory_items_slot
    ON report_memory_items(category, company_id, section, locale)
    WHERE company_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS report_memory_revisions (
    id                 BIGSERIAL PRIMARY KEY,
    item_id            BIGINT NOT NULL REFERENCES report_memory_items(id) ON DELETE CASCADE,
    revision_no        INTEGER NOT NULL CHECK (revision_no > 0),
    parent_revision_id BIGINT REFERENCES report_memory_revisions(id) ON DELETE SET NULL,
    content            TEXT NOT NULL CHECK (length(btrim(content)) > 0),
    -- SHA-256 (or another stable digest) of content. It is the identity of the
    -- content, so the same guidance is never stored twice for one item.
    content_digest     TEXT NOT NULL CHECK (length(btrim(content_digest)) > 0),
    -- Deliberately no 'active': Phase 3 cannot put a revision into production.
    -- promotion is a later, explicit decision with its own audit trail.
    status             TEXT NOT NULL DEFAULT 'candidate' CHECK (status IN (
                           'candidate','quarantined','validated','rejected','suspended','archived')),
    admission_reason   TEXT NOT NULL DEFAULT '',
    created_by         TEXT NOT NULL CHECK (length(btrim(created_by)) > 0),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (item_id, revision_no),
    UNIQUE (item_id, content_digest)
);
CREATE INDEX IF NOT EXISTS idx_report_memory_revisions_item_status
    ON report_memory_revisions(item_id, status);

-- Where a revision's claim comes from. A feedback source points at the exact
-- reviewer row; deleting that feedback removes only the link (a revision stays
-- as its other evidence still supports it). A manual source requires a
-- non-empty evidence reference. Withdrawal is recorded in place (with a
-- reason) rather than by deleting the link, so a preview can see that support
-- was retracted.
CREATE TABLE IF NOT EXISTS report_memory_sources (
    id                BIGSERIAL PRIMARY KEY,
    revision_id       BIGINT NOT NULL REFERENCES report_memory_revisions(id) ON DELETE CASCADE,
    source_kind       TEXT NOT NULL CHECK (source_kind IN ('feedback','manual')),
    feedback_id       BIGINT REFERENCES report_feedback(id) ON DELETE CASCADE,
    evidence_ref      TEXT NOT NULL DEFAULT '',
    withdrawn_at      TIMESTAMPTZ,
    withdrawal_reason TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (source_kind <> 'feedback' OR feedback_id IS NOT NULL),
    CHECK (source_kind <> 'manual' OR length(btrim(evidence_ref)) > 0),
    CHECK (withdrawn_at IS NULL OR length(btrim(withdrawal_reason)) > 0)
);
-- One source link per feedback per revision: re-deriving the same evidence is
-- idempotent rather than doubling a revision's support.
CREATE UNIQUE INDEX IF NOT EXISTS uq_report_memory_sources_feedback
    ON report_memory_sources(revision_id, feedback_id)
    WHERE feedback_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_report_memory_sources_revision_withdrawal
    ON report_memory_sources(revision_id, withdrawn_at);
