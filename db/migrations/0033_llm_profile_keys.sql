-- Credential pool: N encrypted API keys per LLM profile (extends llm_profiles'
-- single api_key). A pool profile routes across its enabled keys by the routing
-- strategy; one dead key cools down alone rather than poisoning the provider.
--
-- api_key is sealed at rest by db/secrets.go (registered as colLLMProfileKey), the
-- same box that seals llm_profiles.api_key. api_key_hint is a masked display form.
--
-- The migration copies each existing profile's single key into one "default" row,
-- so a one-key profile behaves exactly as before (strategy sequential).
CREATE TABLE IF NOT EXISTS llm_profile_keys (
    id           BIGSERIAL PRIMARY KEY,
    profile_id   BIGINT NOT NULL REFERENCES llm_profiles(id) ON DELETE CASCADE,
    label        TEXT NOT NULL DEFAULT 'default' CHECK (length(btrim(label)) > 0),
    api_key      TEXT NOT NULL DEFAULT '',
    api_key_hint TEXT NOT NULL DEFAULT '',
    enabled      BOOLEAN NOT NULL DEFAULT true,
    weight       INT NOT NULL DEFAULT 1 CHECK (weight >= 1),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_llm_profile_keys_profile ON llm_profile_keys(profile_id);

DROP TRIGGER IF EXISTS trg_llm_profile_keys_upd ON llm_profile_keys;
CREATE TRIGGER trg_llm_profile_keys_upd BEFORE UPDATE ON llm_profile_keys
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- The pool is populated lazily: a profile that predates this migration keeps its
-- key in llm_profiles.api_key, and ListProfileKeys returns that as a synthesized
-- "default" pool entry (the two columns are sealed under different AADs, so SQL
-- cannot copy them; re-sealing happens in Go on the read path). No INSERT..SELECT.
