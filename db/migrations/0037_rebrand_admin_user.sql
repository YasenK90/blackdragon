-- Rebrand: the seeded single-admin user ARTEX -> BlackDragon.
--
-- Migration 0029 seeded the break-glass local user with username 'ARTEX'. Login
-- authenticates as the settings-based single admin (not this table), so this row is
-- a vestigial identity record; renaming it keeps the DB consistent with the new brand.
--
-- Idempotent against a re-seed: if BlackDragon already exists (this migration already
-- ran, then 0029 inserted a fresh ARTEX), DELETE the leftover ARTEX rather than skip;
-- otherwise RENAME ARTEX to BlackDragon. The case-insensitive unique index
-- (uq_users_username_lower) means we can never end with both.
DELETE FROM users
WHERE lower(username) = 'artex'
  AND EXISTS (SELECT 1 FROM users u2 WHERE lower(u2.username) = 'blackdragon');

UPDATE users
SET username = 'BlackDragon'
WHERE lower(username) = 'artex';
