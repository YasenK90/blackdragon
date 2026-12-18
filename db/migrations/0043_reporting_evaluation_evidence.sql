-- Immutable Phase 5 gate evidence for one report evaluation (Phase 6 input).
--
-- One JSONB document per evaluation, attached after the evaluation and all of
-- its per-criterion results are durable. It binds the exact company, report
-- content digest, rubric revision and rubric hash, the candidate revision and
-- asset, the frozen evaluation corpus, all eight hard-gate outcomes (the seven
-- independent gates plus owner approval) and the expected per-criterion totals.
--
-- The column is deliberately additive and nullable. Migration 0042's reversal
-- (DROP TABLE reporting_evaluations) still removes the whole record because the
-- evidence lives on that table; an evaluation with no evidence is simply not
-- eligible for Phase 6 owner approval. There is no approved/active/promoted
-- flag: eligibility is derived at read time by db.CheckEvaluationEligibility.
--
-- Evidence is immutable once written. The trigger below refuses any UPDATE that
-- would replace or clear a non-NULL document, so evidence is attached exactly
-- once (UPDATE ... WHERE gate_evidence IS NULL) and can never be rewritten to
-- turn a failed gate into a passing one.

ALTER TABLE reporting_evaluations
    ADD COLUMN IF NOT EXISTS gate_evidence JSONB
    CHECK (gate_evidence IS NULL OR jsonb_typeof(gate_evidence) = 'object');

CREATE OR REPLACE FUNCTION reporting_evaluations_gate_evidence_immutable()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'reporting evaluation % gate evidence is immutable', OLD.id
        USING ERRCODE = 'check_violation';
END;
$$;

DROP TRIGGER IF EXISTS trg_reporting_evaluations_gate_evidence_immutable ON reporting_evaluations;
CREATE TRIGGER trg_reporting_evaluations_gate_evidence_immutable
    BEFORE UPDATE OF gate_evidence ON reporting_evaluations
    FOR EACH ROW
    WHEN (OLD.gate_evidence IS NOT NULL
          AND NEW.gate_evidence IS DISTINCT FROM OLD.gate_evidence)
    EXECUTE FUNCTION reporting_evaluations_gate_evidence_immutable();

-- Down
--
-- db/migrate.go is forward-only, so the reversal is recorded here as commented
-- statements, in dependency order: the trigger, then its function, then the
-- column. Dropping 0042's table also drops the trigger and column, so 0042's
-- reversal keeps working whether or not this migration has been applied.
-- DROP TRIGGER IF EXISTS trg_reporting_evaluations_gate_evidence_immutable ON reporting_evaluations;
-- DROP FUNCTION IF EXISTS reporting_evaluations_gate_evidence_immutable();
-- ALTER TABLE reporting_evaluations DROP COLUMN IF EXISTS gate_evidence;
