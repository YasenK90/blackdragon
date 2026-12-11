-- Program metadata: a bug-bounty program's handle/platform/payout/rules, stored on
-- the company (a program IS a company with scope). Nullable — most companies are not
-- imported programs. reward_min/max are USD; rules is free text (the program's brief).
ALTER TABLE companies ADD COLUMN IF NOT EXISTS program_handle   TEXT NOT NULL DEFAULT '';
ALTER TABLE companies ADD COLUMN IF NOT EXISTS program_platform TEXT NOT NULL DEFAULT '';
ALTER TABLE companies ADD COLUMN IF NOT EXISTS reward_min       NUMERIC NOT NULL DEFAULT 0;
ALTER TABLE companies ADD COLUMN IF NOT EXISTS reward_max       NUMERIC NOT NULL DEFAULT 0;
ALTER TABLE companies ADD COLUMN IF NOT EXISTS rules            TEXT NOT NULL DEFAULT '';
