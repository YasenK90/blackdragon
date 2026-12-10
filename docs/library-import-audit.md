# redcat library import — licence + safety audit

Date: 2026-12-10
Source: `/home/ashenf4ll/Documents/Projects/BlackDragon/redcat/library` (5,858 `.md`, 1,685 skills across 113 repos).

## Licence allowlist result

Joined `MANIFEST.tsv` (skill → repo → tier) with `LICENSES.tsv` (repo → detected_license).

Allowlist: `MIT`, `Apache-2.0`, `Unlicense`, `AGPL-3.0` (all compatible into this AGPL-3.0 repo).

| Tier | Importable | Excluded |
|---|---:|---:|
| elite | 156 | 122 |
| strong | 376 | 434 |
| usable | 225 | 251 |
| thin | 94 | 27 |
| **total** | **851** | **834** |

## Excluded (not imported) — by reason

- **Unknown / no detected licence (42 repos, ~800 skills)** — provenance not established. The largest is
  `abelrguezr/hacktricks-skills` (332 skills). Excluded conservatively: absence of a detected licence
  is not a grant. (If a repo's real licence is later verified, re-run the importer with it allowlisted.)
- **PolyForm-Noncommercial-1.0** — `tr4m0ryp/shor` (9 skills). Noncommercial-only, **incompatible** with
  AGPL-3.0 redistribution. Never imported.
- **MulanPSL-2.0** — `jinyimeng01/net-code-audit-skill-master` (2). Not on the allowlist (could be
  reviewed separately); excluded to keep the allowlist explicit.

## Safety note — prompt-injection surface

These library files are **agent instruction text**. Importing a third-party `SKILL.md` into an
autonomous offensive agent means the agent may *follow* that text. That is a supply-chain/prompt-
injection risk beyond licensing. Mitigations applied:

- Only allowlisted-licence repos are imported (provenance established).
- A **curated, capped** subset is imported (not the full 851), so the tree stays reviewable.
- Each imported file carries an appended provenance header naming its upstream repo + licence.
- The Phase-1 reviewer/rubric and Phase-2 honeyguard still apply at run time; the import does not
  bypass them.

## Decision

Build the importer as a repeatable, licence-filtered, dry-run-capable tool. Import a **curated subset**
(seen below), prove it loads and routes, and record every origin. A full sync of all 851 is a data-ops
decision, not done blindly here.
