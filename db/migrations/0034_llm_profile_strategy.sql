-- Routing strategy per LLM profile: how the credential pool's keys are chosen when
-- several are healthy. sequential (default) preserves the pre-pool behavior.
-- One of: sequential | round-robin | weighted | least-used | cost-aware.
ALTER TABLE llm_profiles ADD COLUMN IF NOT EXISTS strategy TEXT NOT NULL DEFAULT 'sequential';
