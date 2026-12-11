-- Program exclusions: host patterns a bug-bounty program explicitly excludes. The
-- target gate refuses these even when the company/company_scope would otherwise
-- allow the host — an excluded asset is out of scope by definition.
--
-- A pattern is either an exact host or a `*.suffix` wildcard, matched by
-- db.IsExcluded. Scoped to a company (the program tenant); cascades on delete.
CREATE TABLE IF NOT EXISTS company_scope_exclusion (
    company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    pattern    TEXT NOT NULL CHECK (length(btrim(pattern)) > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, pattern)
);
