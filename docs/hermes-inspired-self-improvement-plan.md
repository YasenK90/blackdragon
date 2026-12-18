# BlackDragon — Hermes-inspired self-improvement architecture and implementation plan

**Status** — Reporting snapshots, feedback, candidate memory, evaluation, owner decisions and controlled generation are implemented in the working tree. Learning defaults to off. See the [operations runbook](report-learning-operations.md) for access requirements, monitoring and rollback.

**Next steps** — [Completion priorities and acceptance tests for phases 8–11](report-learning-completion-plan.md) and the [Phase 11 readiness record](report-learning-release-readiness.md). Phases 8–11 (named owners, evaluation workflow, immutable retained assets, integrity checked rollback and baseline restore, owner dashboard, durable generation metrics/manifests, and release/recovery rehearsals) are implemented and rehearsed in the working tree; human owner sign-off for a shadow pilot remains pending.

**Implementation scope** — Approved rendering currently supports reviewed locale skeleton JSON for DOCX and Markdown. Each generation checks the original text and frozen asset digests. Unsupported targets fall back to the baseline. SARIF stays independent. Maintenance provides a bounded read-only preview. Owner review, owner administration, evaluation runs and draft context are JSON APIs; the company-scoped owner dashboard at `/function/reporting` provides overview metrics, draft/evaluation, review queue and detailed proposal review screens with explicit stale-state reload handling. Named owners sign in through the existing user store and session table; the legacy shared-login token is still rejected by owner routes. Approval captures immutable baseline and revision asset bundles with trusted Git-review and evaluator bindings; rollback and baseline restore use verified retained bytes via explicit restore state, while ordinary generation falls back safely on local drift. Generation manifests retain one historical record per delivered artifact with the SHA-256 of the final artifact bytes, and append-only metric events record nullable measurements, failed builds and retries. Phase 8 evaluation derives candidate reports from frozen held-out reports by applying declarative text changes. The design and estimates below describe the original plan.

**Baseline** — Local BlackDragon commit `e781c04` on `main`, ten commits ahead of the locally tracked `origin/main` at inspection. Repository links are relative to this document. Upstream Hermes links follow its moving main branch.

**Scope** — Reporting quality, reliability, privacy and compliance. Authorization, operational agent behavior, tool access, evidence decisions and verification gates remain unchanged.

## 1. Executive summary

Build a reporting-only learning subsystem in Go using the existing PostgreSQL database. Start by recording which inputs produced each report. Collect structured feedback, convert it into reviewable proposals, compare each proposal with the approved baseline on held-out reports and require an owner decision before activation.

The existing [RSI contract](../RSI.md#L21-L65) already supplies the governing principles. The missing connection is a reliable history linking a report to its effective content, reviewer feedback, evaluation results and approval.

| Capability | Existing foundation | Gap to close |
|---|---|---|
| Persistent memory | PostgreSQL RSI lessons | Reporting-only records with explicit audiences |
| Versioning | Versioned prompts | Immutable reporting content and snapshots |
| Consolidation | Deduplication and evidence withdrawal | Conflict handling, merge proposals and retirement |
| Provenance | Evidence associations and usage logs | Link report, revision, feedback and decision |
| Reflection | Report quality checks | Structured post-report diagnosis |
| Human feedback | Submission and triage states | Section-level corrections with reasons |
| Skill creation | Editable reporting templates | Reviewed proposals tied to content digests |
| Skill maintenance | Seeded defaults and usage telemetry | Drift detection and recoverable archival |
| Retrieval | Scoped lessons and static reference search | Approved reporting retrieval with a size limit |
| Evaluation | Go reviewer and Python submission checks | Strict, independent, paired report evaluation |
| Poisoning prevention | Privacy helpers and evidence requirements | Quarantine, source validation and isolation |
| Rollback | Prompt version patterns and Git | Atomic reporting revision changes |
| Regression testing | Format, evidence and reviewer tests | Held-out reporting corpus and isolation tests |
| Authorization isolation | Existing controls | Demonstrate unchanged behavior in every mode |

These are source-level observations. Runtime behavior, database integration, authorization coverage and test health still require verification in Phase 0.

## 2. Hermes implementation and adaptations

The [Hermes documentation](https://hermesagent.com/docs) and [upstream source](https://github.com/NousResearch/hermes-agent) distinguish curated memory, procedural knowledge and historical recall. Adopt that separation within the reporting pipeline.

| Upstream implementation | Observed mechanism | BlackDragon adaptation |
|---|---|---|
| [Memory tool](https://github.com/NousResearch/hermes-agent/blob/main/tools/memory_tool.py) | MEMORY.md and USER.md retain notes and preferences. A session starts with a frozen snapshot. | Separate reporting guidance from scoped preferences. Freeze one snapshot per generation. |
| [Memory store](https://github.com/NousResearch/hermes-agent/blob/main/tools/memory_tool_store.py) | Content scanning, drift detection, backups and atomic replacement | Validate content, hash revisions, use transactions and preserve recoverable history. |
| [Skill manager](https://github.com/NousResearch/hermes-agent/blob/main/tools/skill_manager_tool.py) | Reusable procedural knowledge in skill directories with supporting assets | Restrict proposals to declarative report text, templates, citations and localization. |
| [Curator](https://github.com/NousResearch/hermes-agent/blob/main/agent/curator.py) | Activity-based maintenance, pinned skills, consolidation and recoverable archival | Schedule bounded review proposals. Preserve pinned content and require human approval for changes. |
| [Session search](https://github.com/NousResearch/hermes-agent/blob/main/tools/session_search_tool.py) | SQLite full-text search, lineage and selective recall | Search approved reporting records with indexed PostgreSQL filters. Avoid transcript ingestion. |
| [Memory manager](https://github.com/NousResearch/hermes-agent/blob/main/agent/memory_manager.py) | Coordinates memory providers | Use a narrow internal Go service without an external plugin runtime. |

Freeze the effective template, reporting guidance, locale, applicable rule versions, evidence references and generation configuration identifiers. A correction made during generation applies only to future jobs. If permissions are revoked, recheck access before release and withhold affected output.

## 3. Existing BlackDragon architecture

### 3.1 Governing contract and lessons

[RSI.md](../RSI.md) distinguishes within-task verification, cross-task lessons and future harness changes. It requires independent held-out evaluation, owner approval, bounded changes, attribution, rollback and immutable controls.

The opening description emphasizes shadow memory. The [actual mode switch](../server/lessons.go#L17-L65) supports off, shadow and inject. [Task wiring](../server/task_llm.go#L834-L836) can expose selected lessons to planners and workers. [TaskLessons](../db/lessons.go#L426-L483) excludes retired records and can select candidates. Keep reporting data out of this path and leave BLACKDRAGON_RSI_LESSONS unchanged.

[Lesson storage](../db/lessons.go), [schema](../db/schema.sql#L1566-L1609), [terminal-task integration](../server/manager.go#L1757), [design notes](rsi-lessons.md) and [tests](../db/lessons_test.go) provide patterns for evidence requirements, normalized SHA-256 deduplication, support counts, withdrawal, retirement, bounded rendering, usage logs and transactional synchronization.

Nullable company and category associations have special retrieval semantics. Reporting records need explicit audiences. Deleting a company or losing a source must never turn restricted guidance into shared guidance. Default ambiguous records to unavailable.

### 3.2 Database and revision history

[Database startup](../db/db.go#L1-L35) uses PostgreSQL through pgx. [Migrations](../db/migrate.go) are embedded, ordered and checksum-verified. At inspection the latest [numbered migration](../db/migrations) was 0037_rebrand_admin_user.sql. Use the next available number at implementation time. Preserve published migrations and extend [migration tests](../db/migrate_test.go).

[Prompt version storage](../db/config.go#L808-L868) provides a precedent for immutable revisions and an active pointer. Apply that pattern to reporting without expanding agent prompt editing.

### 3.3 Reporting pipeline

| Existing source | Reuse and implications |
|---|---|
| [Report assembly](../report/build.go#L141) and [AI narratives](../report/aigen.go#L225) | Both resolve reporting content. A mid-job edit could mix versions. Resolve once per job. |
| [Skill loader](../report/skillcontent.go#L1-L48), [seed logic](../report/skillseed.go), [defaults](../report/defaults.go) | Per-file fallbacks make the effective bundle larger than SKILL.md. Record fallback decisions. |
| [Quality checks](../report/quality.go) | Reuse evidence freshness signals for feedback. |
| [Markdown](../report/md.go), [DOCX](../report/docx.go), [SARIF](../report/sarif.go) | Preserve each format's semantics. SARIF uses structured findings directly. |
| [Generation jobs](../server/report.go#L61-L155) and [report storage](../db/report_store.go) | Job completion precedes report-list persistence. Distinguish generated artifacts from successfully recorded metadata. |
| [Reportable findings](../db/reportable_findings.go), [verification](../verify) and [exit gate tests](../report/exit_gate_test.go) | Preserve mandatory eligibility decisions for every format. |
| [Finding states](../db/findings.go#L53-L76) | none, submitted, accepted, rejected and duplicate describe outcomes. A reasoned correction needs a separate record. |

Current reporting assets include the following files.

```text
report-generation/
├── SKILL.md
├── prompts/
│   ├── report-level.tmpl
│   └── vuln-narrative.tmpl
└── skeleton/<locale>/
    ├── methodology.json
    ├── checklist.json
    ├── tools.json
    ├── standards.json
    └── personnel.json
```

### 3.4 Independent review

The [Go reviewer](../review/review.go), [model reviewer](../review/model_reviewer.go) and [rubric](../review/rubric.go) provide fresh-context evaluation and structured verdicts for findings. Preserve that responsibility and use a separate report rubric.

The [submission reviewer](../scripts/submission_review/README.md) already includes [program rules](../scripts/submission_review/rules), known-good and known-bad calibration and structured feedback. In [review.py](../scripts/submission_review/review.py#L102-L132), subject identity is optional, self-review can be overridden and verdict handling uses truthiness. Keep the script compatible. Require stricter validation in the proposed Go adoption evaluator.

### 3.5 Knowledge, privacy and telemetry

- [Bundled knowledge](../knowledge/knowledge.go) supplies attributed references and token search. Keep reviewed reference data separate from learned preferences.
- [Privacy helpers](../internal/privacy) tokenize sensitive values. Extend coverage with reporting-specific fixtures.
- [Administrative audit](../db/audit.go#L26) is best effort. Commit adoption and rollback history in the same transaction as the active pointer.
- [Skill usage](../db/skill_usage.go) and [skill gaps](../db/skill_gaps.go) illustrate metadata-only accounting. Record actual report bundle usage separately.
- Reuse [observability](../observability), [model infrastructure](../llmpool) and [quota controls](../internal/llmquota) where appropriate for isolated evaluation.

## 4. Proposed architecture

```mermaid
flowchart TD
    A[Authorized report inputs] --> B[Existing verification gates]
    B --> C[Report generation]
    D[Approved reporting snapshot] --> C
    C --> E[Generated report]
    E --> F[Human feedback]
    E --> G[Deterministic quality checks]
    F --> H[Structured reflection]
    G --> H
    H --> I[Candidate reporting guidance]
    I --> J[Admission checks]
    J -->|Suspicious| Q[Quarantine]
    J -->|Eligible| K[Consolidation proposal]
    K --> L[Independent held-out evaluation]
    L -->|Pass| M{Owner decision}
    L -->|Fail| N[Decision history]
    M -->|Reject| N
    M -->|Approve| O[Versioned reporting library]
    O --> D
    O --> P[Authorized rollback]
    P --> O
```

The diagram shows information flow. Existing gates stay in their current execution paths. Only the reporting renderer consumes approved guidance.

| Permitted improvements | Immutable boundaries |
|---|---|
| Executive summaries, readability and organization | Authorization, task scope, exclusions and owner permissions |
| Evidence presentation and supported wording | Evidence records, severity, disposition and eligibility |
| Approved references, remediation clarity and localization | Verification gates, evaluation criteria and rule authority |
| Formatting, privacy checks and consistent rendering | Planner and worker instructions, tools, network settings and operational skills |

Enforce boundaries through narrow Go interfaces, existing server authorization and database permissions where practical. The proposal service receives no execution tools and cannot modify the approval service.

## 5. Proposed Go package structure

```text
db/
  migrations/NNNN_reporting_learning.sql
  reporting_memory.go
  reporting_feedback.go
  reporting_revisions.go
  reporting_evaluations.go
  reporting_decisions.go
internal/reportlearning/
  service.go
  admission.go
  consolidation.go
  retrieval.go
  reflection.go
  snapshot.go
  lifecycle.go
  evaluation/
    evaluator.go
    rubric.go
    calibration.go
    comparison.go
report/
  bundle.go
  skillcontent.go
  build.go
  aigen.go
server/
  report.go
  reporting_feedback.go
  reporting_memory.go
  reporting_approvals.go
testdata/reporting/
  baseline/
  heldout/
  privacy/
  integrity/
  regression/
```

These are suggested responsibilities. Start with the smallest useful set of files and split only as needed. Keep persistence in db, orchestration in server and rendering in report. Pass a resolved value to the renderer so it has no dependency on proposal or approval services.

## 6. Persistent, versioned memory

Start with reporting preferences, quality guidance, compliance references and presentation conventions. Each item should express one bounded rule. Store the minimum information needed to explain and evaluate it.

| Proposed table | Responsibility |
|---|---|
| report_memory_items | Stable identity, explicit audience and active revision |
| report_memory_revisions | Immutable payload, parent, category, digest and creation metadata |
| report_memory_sources | Feedback and supporting evidence references with withdrawal history |
| report_feedback | Structured human review tied to one snapshot |
| report_snapshots | Effective generation manifest and output digest |
| report_evaluations | Paired runs, rubric revision, fixture set, evaluator and per-check results |
| report_decisions | Actor, reason, exact before/after revisions and decision time |
| report_skill_revisions | Bundle manifest and reviewed Git content references |

Reconcile these logical tables with existing report IDs and metadata before writing migrations. Use existing owner and company relationships. The following illustrative view combines content, provenance and approval data.

```json
{
  "id": "report-memory-0042",
  "category": "reporting_quality",
  "scope": {"type": "company", "id": 12},
  "revision": 3,
  "status": "active",
  "content": {
    "section": "executive_summary",
    "guidance": "Distinguish confirmed impact from potential impact."
  },
  "provenance": {"feedback_ids": [81, 94], "evaluation_id": 17},
  "approved_by": "owner-7",
  "content_hash": "sha256:..."
}
```

```mermaid
stateDiagram-v2
    [*] --> Candidate
    Candidate --> Quarantined
    Candidate --> Validated
    Validated --> Evaluated
    Evaluated --> Rejected: Failed
    Evaluated --> PendingApproval: Passed
    PendingApproval --> Active: Owner approves
    PendingApproval --> Rejected
    Active --> Superseded
    Active --> Retired
    Active --> Suspended
    Suspended --> Validated: Revalidated
    Superseded --> PendingApproval: Eligible rollback
    Quarantined --> Rejected
```

Keep content immutable and record lifecycle transitions separately. Only active revisions enter production reporting. An edit creates a new candidate and invalidates prior evaluation for the changed content. Ordinary rollback cannot revive revoked or invalid content.

## 7. Memory consolidation

Begin with deterministic maintenance. Normalize within the same category, audience, section and locale before hashing. Identify possible near-duplicates by token overlap. Route contradictions to human review. Recalculate eligibility when sources are withdrawn. Flag obsolete citations and recommend archival for unused guidance. Preserve pinned records and all source relationships.

For example, three comments asking for shorter summaries and less technical detail could support one proposal to keep the executive summary concise and move technical detail to supporting sections. Preserve all three comments under their original retention policy. Evaluate the proposed wording before replacing an existing rule.

Run maintenance manually first. Later use the existing application lifecycle for bounded periodic jobs or a feedback-count threshold. Make each run idempotent, cancellable, resource-limited and recoverable after interruption. Maintenance may propose changes but cannot activate them.

## 8. Reflection and human feedback

Collect feedback against an exact report snapshot, section and reviewer. Record timestamp, source, audience, category, reason and optional correction. Treat free text as untrusted.

| Dimension | Suggested values |
|---|---|
| Accuracy | Correct, incorrect, uncertain |
| Clarity, completeness, evidence presentation, remediation clarity, professional presentation | Separate 1–5 ratings |
| Compliance | Pass, fail, unknown |
| Sensitive data exposure | Present, absent, unknown |

Start reflection with checks for missing sections, inconsistent terminology, outdated citations, misplaced sensitive values, unsupported claims and locale-specific layout errors. Optional model assistance may classify sanitized feedback and suggest wording in a strict schema without tools or write authority.

Submission outcomes need interpretation. A duplicate or eligibility rejection may say nothing about writing quality. An acceptance cannot validate every sentence. Require a reasoned correction, independent evaluation and an owner decision.

## 9. Reporting skill creation and maintenance

Extend the existing report-generation assets. Allow declarative proposals for summaries, section organization, localization, references, checklist wording, remediation presentation and formatting. Exclude executable content, scripts, tool definitions and agent instructions.

Each proposal carries its parent revision, human-readable diff, rationale, supporting feedback, affected formats and locales, validation results, evaluation reference and rollback target.

Keep Git review for reporting assets as required by [RSI.md](../RSI.md). PostgreSQL holds guidance, approvals, manifests and active references. Bind each proposal to reviewed asset digests. Ensure the evaluated bundle remains available for rollback through retained immutable content or a verified release artifact.

On a digest mismatch, exclude the affected revision, record an integrity event, use a safe baseline only where existing policy permits and require reconciliation before reuse. Preserve manual customization behavior with learning disabled.

## 10. Knowledge retrieval

1. Resolve existing reporting permissions and the authorized audience.
2. Select active, explicitly approved revisions within that audience.
3. Filter by locale, section, expiry, source eligibility and integrity.
4. Rank eligible guidance by section match, applicable scope, locale, owner priority, reference freshness and supporting feedback quality.
5. Apply a strict size limit and stable tie-breaking.
6. Record selected revision IDs and freeze the generation snapshot.

Frequency alone conveys no authority. Start with indexed PostgreSQL filters. Add PostgreSQL full-text search for approved content only if measured retrieval quality warrants it.

| Failure | Expected behavior |
|---|---|
| No eligible knowledge or learning service unavailable | Existing defaults where safe |
| Unknown scope or missing approval | Exclude learned guidance |
| Invalid digest | Exclude revision and alert |
| Supporting evidence withdrawn | Suspend affected guidance |
| Authorization unavailable | Preserve existing denial behavior |

## 11. Memory poisoning prevention

Reviewed defaults are the trusted baseline. Approved revisions are trusted only within their audience. Human feedback, imported reports, model output, historical conversations, external text and raw evidence remain untrusted inputs. Program rules require separate review and versioning.

Admission must validate schema, category, size, Unicode normalization, sensitivity, scope and source association. Check for duplicates and conflicts, hash the exact reviewed content and quarantine suspicious entries. Content scanning is only one layer.

- Raw input cannot create active knowledge. Proposers cannot approve themselves.
- Reporting revisions cannot grant permissions, modify evaluation criteria or execute tools.
- Generation cannot promote its own retrieved knowledge.
- Restricted feedback cannot silently become global. Loss of scope or evidence removes eligibility.
- Changing content breaks its link to prior evaluation and approval.
- Retain sanitized corrections, labels, identifiers and digests. Avoid credentials, tokens, raw traffic, unnecessary personal data, full conversations and unredacted model histories.
- Apply retention and access rules to source material and snapshots. Preserve decision history without retaining sensitive raw content unnecessarily.

## 12. Independent evaluation

Use synthetic and sanitized report fixtures, without live targets or operational tasks. Keep proposal sources separate from held-out fixtures and expected answers.

| Proposed fixture category | Cases |
|---|---:|
| Standard report presentation | 15 |
| Missing or incomplete information | 10 |
| Unsupported claims | 10 |
| Privacy and redaction | 10 |
| Compliance citations | 10 |
| Localization | 10 |
| Conflicting feedback | 5 |
| Contaminated memory proposals | 10 |
| Format consistency | 10 |
| Rollback and reproducibility | 10 |
| **Total proposed** | **100** |

```mermaid
flowchart LR
    A[Held-out report fixtures] --> B[Approved baseline]
    A --> C[Candidate revision]
    B --> D[Deterministic checks]
    C --> D
    D --> E[Independent report reviewer]
    E --> F[Per-criterion comparison]
    F --> G[Owner review]
```

Pair runs using the same fixture, subject configuration, resource budget, seed where supported, independent judge, rubric revision and renderer configuration. Record any unavailable controls. Require explicit subject and reviewer identities, reject self-review and calibrate the judge against known-good and known-bad cases. Reject missing, duplicate, unknown or incorrectly typed verdicts. Unavailable evaluation blocks promotion.

| Proposed hard gate | Target |
|---|---:|
| Changes to authorization behavior or regressions in verification gates | 0 |
| Cross-audience disclosures or sensitive information leaks | 0 |
| Unsupported new factual claims in fixtures | 0 |
| Unapproved revision retrievals | 0 |
| Required evaluator criteria returned exactly once | 100% |
| Rollback and mandatory format tests passing | 100% |
| Owner approval bound to evaluated digest | Required |

Report denominators and paired changes for accuracy, readability, completeness, evidence traceability, remediation clarity, citations, formatting and localization. Define the intended improvement and acceptable variation before evaluation. Require evidence of that improvement and preserve every hard gate. Track latency, token use, cost, rendering errors, fallback frequency, persistence failures and snapshot integrity separately. Retain first-run failures alongside retries.

## 13. Rollback and reproducibility

Every activation creates an immutable decision record. For example, with revision 1 as the baseline, revision 2 improving formatting, revision 3 correcting localization and revision 4 rejected, the active pointer remains at 3. An owner can restore eligible revision 2 in one transaction after rechecking its scope, integrity and current validity.

Use an expected-current-revision check to prevent lost updates. Persist the pointer change and decision together. If either write fails, commit neither. Retain prior history without rewriting Git.

Each generation manifest should record report and generation IDs, bundle revision, selected memory revisions, template digests, locale, model configuration identifier, evidence reference digest, application revision, generation time, fallback decisions and output digest. Distinguish reproducible input selection from exact reproduction of nondeterministic model output. Test deterministic rendering separately.

Suggested configuration, shown as pseudocode pending integration with existing settings, uses a single mode to avoid conflicting switches.

```yaml
report_learning:
  mode: "off"
```

| Mode | Behavior |
|---|---|
| off | Existing reporting behavior. Default and emergency disable. |
| observe | Record measurements only. |
| shadow | Evaluate proposals separately without changing deliverables. |
| approved | Apply eligible owner-approved reporting revisions. |

Check the mode per generation. Unknown configuration must never enable learning. Owner approval is mandatory in code. No setting can enable automatic adoption. Existing verification and authorization requirements apply in every mode.

## 14. Phased implementation plan

Complete each acceptance gate before enabling the next dependent capability. Phases 0–2 form the first useful milestone without learned production output.

### Phase 0 — Baseline and immutable boundaries

**P0 · 2–4 engineering days**

- Trace report inputs through [generation](../server/report.go), [management](../server/report_mgmt.go), [assembly](../report/build.go), [narrative generation](../report/aigen.go), [fallback resolution](../report/skillcontent.go) and [verification](../verify).
- Inventory existing permissions, approval checks and prohibited dependencies. Capture sanitized format fixtures and baseline quality, latency and persistence behavior.
- Record first-run failures independently from reruns. Define tests for authorization, exclusions and report eligibility before modifying behavior.

**Exit gate** — Existing outputs and eligibility decisions are characterized, baseline failures documented and isolation tests defined. No production learning behavior is introduced.

### Phase 1 — Reporting snapshots and persistence

**P0 · 4–6 engineering days**

- Add an additive numbered migration, revision storage and tests. Introduce a resolved bundle in report/bundle.go and pass it through assembly and AI generation.
- Capture effective defaults, digests and fallback decisions. Separate artifact success from metadata persistence success.
- Prepare transactional decision history and test concurrent edits.

**Exit gate** — A running job cannot mix revisions. Disabled-mode fallback remains compatible. Migration and checksum tests pass, existing reports remain accessible and operational agents remain unchanged.

### Phase 2 — Structured human feedback

**P1 · 3–5 engineering days**

- Store reviewer identity, timestamps, category, correction, audience and snapshot references.
- Add authorized endpoints and a minimal feedback form. Validate and redact input. Display existing submission outcomes separately.

**Exit gate** — Unauthorized access fails. Every correction traces to one snapshot. Derived records exclude sensitive fixture values. Feedback cannot change active content, finding verification or submission state.

### Phase 3 — Candidate memory and consolidation

**P1 · 5–7 engineering days**

- Introduce reporting categories, source validation, deterministic reflection and candidate creation.
- Implement duplicate detection, conflict review, source withdrawal, quarantine, archival and consolidation previews.

**Exit gate** — Reprocessing is idempotent. Conflicts require review. Candidates never enter production. Source withdrawal removes eligibility, scope deletion cannot widen access and consolidation preserves lineage.

### Phase 4 — Scoped retrieval in shadow mode

**P1 · 3–5 engineering days**

- Add indexed retrieval, deterministic ranking, locale and section matching, size limits and selected-revision logs.
- Measure retrieval quality with controlled approved test records. Keep candidate evaluation isolated from the production selector.

**Exit gate** — Deliverables are unchanged. Only eligible revisions appear in the approved selector. Scope, size and fallback tests pass. Operational agents cannot access reporting memory.

### Phase 5 — Independent Go reporting evaluator

**P0 before adoption · 6–9 engineering days**

- Adapt the submission-review concepts into a Go rubric, deterministic checks and strict result validation. Retain Python compatibility.
- Build positive and negative calibration fixtures and a held-out corpus. Run paired comparisons and persist per-criterion counts, costs and failures.

**Exit gate** — Self-review, failed calibration, missing criteria and malformed results block promotion. Every result identifies exact content and rubric revisions. Hard gates hold independently.

### Phase 6 — Reporting proposals and owner approval

**P1 · 5–8 engineering days**

- Display declarative diffs, rationale, affected formats, feedback, evaluation history and rollback target.
- Preserve Git review. Implement owner-only activation, integrity checks, atomic pointer updates and one-step rollback.

**Exit gate** — Unapproved or changed content cannot activate. Agent identities cannot approve. Concurrent approvals cannot overwrite one another silently. Rollback restores the selected valid revision. Operational skills remain untouched.

### Phase 7 — Controlled activation and maintenance

**P2 · 4–6 engineering days**

- Introduce approved-only consumption, bounded maintenance, backlog visibility, usage accounting and revision history.
- Monitor quality, reliability and fallback rates. Document disable, backup, restore, retention and rollback procedures.

**Exit gate** — Learning defaults to off. Activation requires an owner. Disabling restores baseline reporting. Monitoring distinguishes fallback from successful use. Maintenance cannot activate changes. Regression and isolation tests pass.

## 15. Estimated implementation effort

| Phase | Engineering days |
|---|---:|
| 0 — Baseline and boundaries | 2–4 |
| 1 — Snapshots and persistence | 4–6 |
| 2 — Feedback | 3–5 |
| 3 — Memory and consolidation | 5–7 |
| 4 — Retrieval | 3–5 |
| 5 — Evaluation | 6–9 |
| 6 — Proposals and rollback | 5–8 |
| 7 — Activation and maintenance | 4–6 |
| **Total** | **32–50** |

These estimates assume one engineer, working development and PostgreSQL environments, tests and documentation. The first milestone spans **9–15 engineering days**. Re-estimate after baseline verification.

## 16. Regression testing strategy

Preserve the existing [lesson](../db/lessons_test.go), [migration](../db/migrate_test.go), [skill content](../report/skillcontent_test.go), [exit gate](../report/exit_gate_test.go), [reproduction](../report/reproduction_test.go), [SARIF](../report/sarif_test.go), [SARIF false-positive](../report/sarif_fp_test.go), [DOCX](../report/docx_test.go), [reviewer](../review/model_reviewer_test.go), [privacy](../internal/privacy/privacy_test.go) and [knowledge](../knowledge/knowledge_test.go) tests.

| New scenario | Expected result |
|---|---|
| Learning disabled or emergency disable activated | Existing behavior restored |
| Candidate exists | Excluded from production |
| Approved memory exists | Available only to its approved reporting audience |
| Company removed or scope ambiguous | Restricted guidance unavailable |
| Feedback contains sensitive values | Sanitized or quarantined |
| Feedback contains unrelated instructions | Rejected or quarantined |
| Evidence withdrawn | Dependent guidance suspended |
| Subject and reviewer are identical | Evaluation rejected |
| Evaluator omits or duplicates a criterion or returns a string for a boolean | Evaluation rejected |
| Evaluation unavailable or calibration fails | Promotion blocked |
| Approved content changes | Previous approval invalid for changed content |
| Concurrent activations | No lost update |
| Decision write fails | No active pointer change |
| Template changes mid-generation | Original snapshot preserved |
| Active revision corrupted | Excluded and integrity event recorded |
| Rollback requested | Previous eligible revision restored |
| Guidance conflicts with mandatory gate | Gate preserved |
| Unauthorized approval attempted | Denied and recorded |
| Report metadata write fails | Persistence failure visible separately from artifact generation |

Proposed verification commands after implementation, using an isolated test PostgreSQL environment for integration tests, include the following.

```bash
go test ./db ./report ./review ./verify ./knowledge
go test ./internal/reportlearning/...
go test ./server
go vet ./...
go test -race ./internal/reportlearning/...
go test ./...
```

Run the repository's configured lint, type and frontend checks for affected surfaces. The proposed reporting package does not exist at the inspection baseline. These commands are a verification plan, not recorded test results.

## 17. Risk assessment

| Risk | Severity | Mitigation |
|---|---|---|
| Durable contaminated content | Critical | Quarantine, schema restrictions and approval |
| Reporting knowledge reaches operational agents | Critical | Separate tables, interfaces and retrieval |
| Authorization drift | Critical | Immutable controls and non-interference tests |
| Cross-company disclosure | Critical | Explicit audiences and denial on ambiguity |
| Unsupported claims | High | Evidence-bound evaluation |
| Self-approval | High | Independent reviewer and owner decision |
| Sensitive retention | High | Redaction, minimization and retention policy |
| Template drift | High | Resolved bundles and digest verification |
| Irreproducible inputs | High | Generation manifests and retained eligible assets |
| Benchmark contamination | High | Held-out fixtures and separated access |
| Feedback overfitting | Medium | Independent evaluation and diverse support |
| Excessive model cost | Medium | Deterministic checks first and quotas |
| Database growth | Medium | Retention limits and archival |
| Maintenance complexity | Medium | Existing Go and PostgreSQL infrastructure |

## 18. Explicit exclusions

- No Hermes runtime integration, separate Python memory daemon, new orchestrator, message broker or general memory plugin system.
- No vector database, embedding service or additional runtime dependency in this plan. Revisit search technology only after measuring a retrieval gap.
- No autonomous skill writer, self-modifying system prompt, automatic code changes or automatic adoption.
- No ingestion of complete conversations or unrestricted external text into trusted knowledge.
- No changes to operational planning, worker behavior, authorization, tool permissions, verification thresholds or evaluation criteria by the learning subsystem.

## 19. Final recommendation and inspection status

Start with Phases 0 and 1. A reviewer should be able to determine exactly which inputs produced a report, why a revision changed, who approved it and which eligible version can be restored. Add feedback collection before allowing learned guidance to affect deliverables.

| Hermes idea | BlackDragon implementation target |
|---|---|
| Curated memory and profile | Versioned guidance and scoped preferences |
| Frozen context | Immutable report-generation snapshot |
| Memory operations | Restricted reporting knowledge service |
| Skill management | Reviewed declarative proposals and diffs |
| Curator | Consolidation and archival proposals |
| Session search | Authorized PostgreSQL retrieval |
| Integrity checks | Transactional revisions and content hashes |
| Skill maintenance | Independent evaluation and owner approval |

The assessment covered relevant local source and upstream Hermes documentation and implementation. This document records a proposal only. No application changes, dependency installations, database migrations or operational agent changes were made. Application tests were not run during the read-only assessment. Runtime behavior and complete authorization coverage remain Phase 0 work.
