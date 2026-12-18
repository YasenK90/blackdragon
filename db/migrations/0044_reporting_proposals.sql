-- Reporting proposals and owner decisions (Phase 6 of the reporting-learning
-- plan, docs/hermes-inspired-self-improvement-plan.md §§ 9, 13).
--
-- A proposal is declarative reporting guidance proposed against one company
-- audience. It is stored as the exact canonical JSON the model
-- (internal/reportlearning/proposal.go) produced, plus:
--   * content_digest / proposal_digest — the model's own digest binding, carried
--     verbatim so the server-side eligibility callback can verify it;
--   * proposal_json_digest — SHA-256 of the exact bytes in proposal_json. This
--     is what the storage layer re-checks on every read and decision, so a row
--     edited out of band is detected without importing the model package.
-- JSON is stored as TEXT, not JSONB, because jsonb normalises key order and
-- whitespace and would break the exact-bytes digest.
--
-- Nothing here can activate a proposal by being written: status starts
-- 'pending', only a human owner decision moves it to 'approved'/'rejected',
-- and the company's current pointer is a separate row updated in the same
-- transaction as the decision. There is no code path that deletes history.
--
-- Audience safety: company_id is NOT NULL and every read/decision is filtered
-- by it. Deleting the company deletes its proposals, pointer and decisions.

-- Up

CREATE TABLE IF NOT EXISTS reporting_proposals (
    id                   BIGSERIAL PRIMARY KEY,
    company_id           BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    -- The model's optional proposal id (informational only; never an authority).
    proposal_id          TEXT NOT NULL DEFAULT '',
    kind                 TEXT NOT NULL CHECK (kind IN (
                             'summary','section_organization','localization','references',
                             'checklist_wording','remediation_presentation','formatting','guidance')),
    content_digest       TEXT NOT NULL CHECK (content_digest ~ '^[a-f0-9]{64}$'),
    proposal_digest      TEXT NOT NULL CHECK (proposal_digest ~ '^[a-f0-9]{64}$'),
    -- Exact canonical proposal JSON. The CHECK rejects non-object/invalid JSON.
    proposal_json        TEXT NOT NULL CHECK (length(proposal_json) BETWEEN 2 AND 4194304),
    proposal_json_digest TEXT NOT NULL CHECK (proposal_json_digest ~ '^[a-f0-9]{64}$'),
    -- Persisted independent-evaluation reference. Re-checked at decision time.
    evaluation_id        BIGINT NOT NULL CHECK (evaluation_id > 0),
    -- Prior reporting_proposals row this revision can be rolled back to. 0 is a
    -- baseline proposal (no prior row); the JSON rollback_target.release_ref
    -- must then be set.
    rollback_revision_id BIGINT NOT NULL DEFAULT 0 CHECK (rollback_revision_id >= 0),
    status               TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected')),
    created_by           TEXT NOT NULL CHECK (length(btrim(created_by)) > 0),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (jsonb_typeof(proposal_json::jsonb) = 'object'),
    CHECK (rollback_revision_id <> id)
);
-- One row per exact proposal per audience. Re-saving identical content is
-- idempotent; a different body under the same digest is refused by the store.
CREATE UNIQUE INDEX IF NOT EXISTS uq_reporting_proposals_company_digest
    ON reporting_proposals(company_id, proposal_digest);
CREATE UNIQUE INDEX IF NOT EXISTS uq_reporting_proposals_company_proposal_id
    ON reporting_proposals(company_id, proposal_id)
    WHERE proposal_id <> '';
CREATE INDEX IF NOT EXISTS idx_reporting_proposals_company_created
    ON reporting_proposals(company_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_proposals_company_status
    ON reporting_proposals(company_id, status, id DESC);

-- Proposal content is immutable. Only the status may move, once, from pending
-- to approved or rejected. This protects the digest binding even from a direct
-- UPDATE that bypasses the Go API.
CREATE OR REPLACE FUNCTION reporting_proposals_reject_content_change() RETURNS trigger AS $$
BEGIN
    IF NEW.company_id           IS DISTINCT FROM OLD.company_id
       OR NEW.proposal_id       IS DISTINCT FROM OLD.proposal_id
       OR NEW.kind              IS DISTINCT FROM OLD.kind
       OR NEW.content_digest    IS DISTINCT FROM OLD.content_digest
       OR NEW.proposal_digest   IS DISTINCT FROM OLD.proposal_digest
       OR NEW.proposal_json     IS DISTINCT FROM OLD.proposal_json
       OR NEW.proposal_json_digest IS DISTINCT FROM OLD.proposal_json_digest
       OR NEW.evaluation_id     IS DISTINCT FROM OLD.evaluation_id
       OR NEW.rollback_revision_id IS DISTINCT FROM OLD.rollback_revision_id
       OR NEW.created_by        IS DISTINCT FROM OLD.created_by
       OR NEW.created_at        IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'reporting_proposals content is immutable (proposal %)', OLD.id;
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status THEN
        IF OLD.status <> 'pending' OR NEW.status NOT IN ('approved','rejected') THEN
            RAISE EXCEPTION 'invalid reporting proposal status transition % -> % (proposal %)',
                OLD.status, NEW.status, OLD.id;
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_reporting_proposals_immutable ON reporting_proposals;
CREATE TRIGGER trg_reporting_proposals_immutable BEFORE UPDATE ON reporting_proposals
    FOR EACH ROW EXECUTE FUNCTION reporting_proposals_reject_content_change();

-- Append-only owner decision audit. Every activation, rejection and rollback
-- writes one row in the same transaction as the pointer change, so neither can
-- exist without the other.
CREATE TABLE IF NOT EXISTS reporting_proposal_decisions (
    id                       BIGSERIAL PRIMARY KEY,
    company_id               BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    -- For approve/reject: the proposal decided. For rollback: the revision
    -- restored (the target), while previous_current_id names the active row.
    proposal_id              BIGINT NOT NULL CHECK (proposal_id > 0),
    action                   TEXT NOT NULL CHECK (action IN ('approve','reject','rollback')),
    decided_by               TEXT NOT NULL CHECK (length(btrim(decided_by)) > 0),
    reason                   TEXT NOT NULL DEFAULT '',
    expected_current_id      BIGINT NOT NULL DEFAULT 0 CHECK (expected_current_id >= 0),
    expected_current_digest  TEXT NOT NULL DEFAULT '',
    previous_current_id      BIGINT NOT NULL DEFAULT 0 CHECK (previous_current_id >= 0),
    resulting_current_id     BIGINT NOT NULL DEFAULT 0 CHECK (resulting_current_id >= 0),
    proposal_digest          TEXT NOT NULL CHECK (proposal_digest ~ '^[a-f0-9]{64}$'),
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_reporting_proposal_decisions_company
    ON reporting_proposal_decisions(company_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_reporting_proposal_decisions_proposal
    ON reporting_proposal_decisions(company_id, proposal_id, id DESC);

CREATE OR REPLACE FUNCTION reporting_proposal_decisions_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'reporting_proposal_decisions is append-only (decision %)', OLD.id;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_reporting_proposal_decisions_append_only ON reporting_proposal_decisions;
CREATE TRIGGER trg_reporting_proposal_decisions_append_only BEFORE UPDATE ON reporting_proposal_decisions
    FOR EACH ROW EXECUTE FUNCTION reporting_proposal_decisions_append_only();

-- The company's one active reporting revision. The pointer is updated in the
-- same transaction as the decision; id 0 is represented by an absent row
-- (baseline), never by a NULL proposal_id.
CREATE TABLE IF NOT EXISTS reporting_proposal_current (
    company_id      BIGINT PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    proposal_id     BIGINT NOT NULL CHECK (proposal_id > 0),
    proposal_digest TEXT NOT NULL CHECK (proposal_digest ~ '^[a-f0-9]{64}$'),
    updated_by      TEXT NOT NULL CHECK (length(btrim(updated_by)) > 0),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A pointer may only name an approved proposal in the same company, with the
-- digest that was approved. This closes the direct-SQL path to activating an
-- unapproved or cross-company revision.
CREATE OR REPLACE FUNCTION reporting_proposal_current_guard() RETURNS trigger AS $$
DECLARE
    target_status   TEXT;
    target_company  BIGINT;
    target_digest   TEXT;
BEGIN
    SELECT status, company_id, proposal_digest
      INTO target_status, target_company, target_digest
      FROM reporting_proposals WHERE id = NEW.proposal_id;
    IF target_status IS NULL THEN
        RAISE EXCEPTION 'reporting_proposal_current names missing proposal %', NEW.proposal_id;
    END IF;
    IF target_status <> 'approved' THEN
        RAISE EXCEPTION 'reporting_proposal_current cannot name unapproved proposal %', NEW.proposal_id;
    END IF;
    IF target_company <> NEW.company_id THEN
        RAISE EXCEPTION 'reporting_proposal_current cannot cross companies (proposal % company %)',
            NEW.proposal_id, NEW.company_id;
    END IF;
    IF target_digest <> NEW.proposal_digest THEN
        RAISE EXCEPTION 'reporting_proposal_current digest does not match approved proposal %', NEW.proposal_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_reporting_proposal_current_guard ON reporting_proposal_current;
CREATE TRIGGER trg_reporting_proposal_current_guard BEFORE INSERT OR UPDATE ON reporting_proposal_current
    FOR EACH ROW EXECUTE FUNCTION reporting_proposal_current_guard();

-- Down
--
-- db/migrate.go is forward-only, so the reversal is recorded here as commented
-- statements. db/reporting_proposals_test.go executes them in this order to
-- prove 0044 reverses cleanly, dependants before the table they reference.
-- DROP TRIGGER IF EXISTS trg_reporting_proposal_current_guard ON reporting_proposal_current;
-- DROP FUNCTION IF EXISTS reporting_proposal_current_guard();
-- DROP TABLE IF EXISTS reporting_proposal_current;
-- DROP TRIGGER IF EXISTS trg_reporting_proposal_decisions_append_only ON reporting_proposal_decisions;
-- DROP FUNCTION IF EXISTS reporting_proposal_decisions_append_only();
-- DROP TABLE IF EXISTS reporting_proposal_decisions;
-- DROP TRIGGER IF EXISTS trg_reporting_proposals_immutable ON reporting_proposals;
-- DROP FUNCTION IF EXISTS reporting_proposals_reject_content_change();
-- DROP TABLE IF EXISTS reporting_proposals;
