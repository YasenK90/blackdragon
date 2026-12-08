-- Ported from RedDragon. ROUTING only: which route task traffic takes.
-- '' = follow the global capture/upstream configuration | direct = uncaptured
-- | proxy = force through the global egress proxy even when capture is off.
-- Authorization (whether a destination may be reached at all) is OG's
-- task_scope_egress, enforced independently — never conflate the two.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS egress_route TEXT NOT NULL DEFAULT '';
