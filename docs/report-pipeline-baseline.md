# Report pipeline characterization (Phase 0 baseline)

Phase 0 of [hermes-inspired-self-improvement-plan.md](hermes-inspired-self-improvement-plan.md)
asks for a trace of the report inputs, an inventory of the permissions and
prohibited dependencies around them, and a record of baseline behavior before
any learning code lands. This note is that record. It is descriptive; the only
production change in this milestone is Phase 1's snapshot.

## The generation path

`POST /api/tasks/{id}/report/generate` → `Server.generateReport`
(`server/report.go`):

1. `buildReportInput` gathers the findings, cover metadata (template → org
   settings → default), the task description as narrative scope, the resolved
   report-role LLM config, `SkillDir` and `DataDir`. A `?finding_ids=` subset
   or `?all=1` widens what is included; otherwise only reportable statuses
   pass.
2. The job records itself in `s.reportJobs` (in-memory, per task) and starts a
   goroutine.
3. Inside the goroutine the deliverable exit gate runs first: every confirmed
   finding must be proven and no provisional verdict may remain
   (`verify.CheckReportable` over `ReportableFindings`). A blocked gate sets
   the job `failed` before any file is written.
4. Format dispatch: `report.GenerateMarkdownFile` (zip of `report.md` +
   `assets/`), `report.GenerateDocx` (Go assembly → embedded python-docx), or
   `report.WriteSARIF` (structured findings, same gate).
5. `BuildDoc` (`report/build.go`) resolves the editable skill content once,
   runs report-level AI narrative, assembles per-finding sections from the
   in-situ reproduction (authoritative) or the AI prose, and returns the
   `reportDoc` JSON the renderers consume.
6. On success the job status flips to `done`, and `AddReport` writes the
   report-list row. Phase 1 adds the input snapshot immediately after that.

Fallback rules worth knowing (they are what the snapshot records): each
skeleton file and each prompt file independently falls back to the built-in Go
default when it is missing or unparseable, so the effective bundle is larger
than `SKILL.md` suggests. `report/skillcontent.go` now delegates to the same
parser the tracked resolver uses, so the fallback decision and the content
cannot disagree.

## Permissions and prohibited dependencies

- Routes are registered with an explicit permission; an unregistered pattern is
  denied by `requirePerm` rather than served (`server/routes.go`). Report
  routes are `perm.Authenticated`.
- The gate, eligibility and severity decisions live in `verify` and the
  findings queries. Nothing in the snapshot path reads or writes them.
- The reporting-learning subsystem has no route of its own in this milestone:
  it writes one row inside an existing authorized job, so it adds no new
  attack surface.
- Operational surfaces (planner/worker prompts, tools, lessons) are untouched;
  `BLACKDRAGON_RSI_LESSONS` is not consulted anywhere in the new code.

## Baseline behavior and known test-health facts (measured, not assumed)

- `go build ./...` — green at the branch point and after every task.
- `go test ./report ./verify ./knowledge` — green.
- `db` migration tests — green against a PostgreSQL with `CREATEDB`.
- Whole-package `go test ./db` and `go test ./server` did **not** finish
  inside Go's 600 s default test-binary timeout on this machine while the
  integration suite ran against a live database. Those runs are recorded as
  timeouts, not failures; task gates therefore use the scoped `-run`
  selections in the execution plan. Re-establish full-package baselines in CI
  (where the database is dedicated) before relying on a package-level green.
- Integration tests skip with `postgres unavailable (...)` when no DSN is
  configured, so a run without a database proves compilation, not behavior.

## Isolation tests that must keep holding

Defined here, asserted in `report`, `db` and `server` tests: a bundle attached
to a generation leaves rendered output byte-identical; off mode writes no
snapshot; an unknown mode is off; a snapshot write failure never fails a
generation; the snapshot outlives a deleted report row; scope and eligibility
decisions never consult reporting memory.
