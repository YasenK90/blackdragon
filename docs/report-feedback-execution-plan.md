# Report-learning feedback execution plan (Phase 2)

Derived from [hermes-inspired-self-improvement-plan.md](hermes-inspired-self-improvement-plan.md)
§8 and the Phase 2 entry in §14. That design document is the spec. This file is
the task breakdown Phase 2 requires, because the design doc has no `Task N`
headings an executor can cut briefs from. It continues
[report-learning-execution-plan.md](report-learning-execution-plan.md), which
completed Phases 0-1.

Scope: **Phase 2 — Structured human feedback.** Collect a reviewer's assessment
of one generated report against the exact snapshot that produced it. No learned
guidance exists yet; feedback is collected, validated, redacted and displayed.
It cannot change report content, finding verification or submission state.

Global constraints:

- Additive numbered migration only; never edit a published one. Next free
  number at planning time: `0039`.
- Feedback is stored against a `report_snapshots.id`. A correction that cannot
  name its snapshot is refused, not stored loose.
- Free text is untrusted: it is tokenized/redacted before storage, and treated
  as data everywhere it is rendered.
- Feedback never mutates `reports`, `findings`, `findings.status`,
  `findings.report_state`, verification rows, or any active content.
- Every new behavior gets a test watched failing first.

## Task 1: Feedback storage

Add the durable, append-only feedback record keyed to one snapshot.

Interfaces:
- `db/migrations/0039_report_feedback.sql`.
- `db/report_feedback.go`:
  - `type ReportFeedback struct { ID int64; SnapshotID int64; TaskID string;
    Reviewer string; Source string; Category string; Verdict string; Reason string;
    Correction string; RedactedCount int; CreatedAt time.Time }`
  - `SaveReportFeedback(f ReportFeedback) (int64, error)`
  - `ListReportFeedback(snapshotID int64) ([]*ReportFeedback, error)`
- Fixed vocabularies as Go constants (DB CHECKs mirror them): category
  (`accuracy|clarity|completeness|evidence|remediation|presentation|compliance|sensitive_data`),
  verdict (`correct|incorrect|uncertain|pass|fail|unknown|present|absent|1..5`),
  source (`human|import`).

Tests (integration, skipped without a DSN):
- Schema has the table and every column with the expected CHECK constraints
  (inserting an unknown category or verdict fails).
- A feedback row round-trips and is immutable in the sense that there is no
  update path (append-only: a second save is a second row).
- Deleting the snapshot cascades the feedback away (`ON DELETE CASCADE`) —
  feedback without its snapshot is meaningless.
- `SnapshotID` is `NOT NULL`: a row with 0 or NULL is refused by the DB.

Acceptance: every stored correction names exactly one snapshot.

## Task 2: Redaction and validation

Turn untrusted request input into a stored record without leaking values.

Interfaces:
- `server/report_feedback.go`:
  - `sanitizeFeedback(text string) (string, int)` — runs the privacy vault's
    tokenizer over free text, returning the redacted text and how many values
    were replaced.
  - `validateFeedbackInput(in feedbackRequest) (feedbackRequest, error)` —
    trims, size-caps, checks category/verdict against the vocabularies, and
    requires a reason for a `incorrect`/`fail` verdict.

Tests:
- A URL, email, private IP, internal hostname and a 5000-char body are
  redacted/refused as designed; the stored text contains no original value.
- An unknown category or verdict is refused.
- A verdict that asserts a problem (`incorrect`, `fail`, `present`) without a
  reason is refused; `correct`/`pass`/`absent` may omit one.
- Oversized free text is refused, not silently truncated into a misleading
  record.

Acceptance: no raw sensitive value from a request body reaches the table.

## Task 3: Authorized endpoints

Expose collect + list behind the existing session check, refusing anonymous
and unattributed submissions.

Interfaces:
- `POST /api/tasks/{id}/report/feedback` — body: `{snapshot_id, category,
  verdict, reason?, correction?}`. Reviewer identity comes from the session
  token (`s.approver(r)`), never from the body. 404 when the snapshot does not
  belong to the task; 400 on validation failure; 201 with the stored row.
- `GET /api/tasks/{id}/report/feedback?snapshot_id=` — the task's feedback for
  one snapshot (or all of the task's when omitted), newest first.

Tests (via the existing test-server harness):
- No session → 401. A session whose subject is empty → refused.
- A snapshot id belonging to another task → 404 (not 403, not silent success).
- A valid submission stores the server-derived reviewer and the redacted text;
  a body-supplied `reviewer` field is ignored.
- The list endpoint returns only the requested task's feedback.

Acceptance: unauthorized access fails; a reviewer cannot attribute feedback to
another identity by asking.

## Task 4: Trust boundary and display

Guarantee feedback cannot influence a deliverable, and show it separately from
submission outcomes.

Interfaces:
- `server/report.go` reads no feedback; a regression test pins that.
- The task's submission/report state is read from findings and returned in a
  distinct field (`submission_outcomes`) from reviewer feedback, so "accepted"
  is never presented as "the writing was validated".
- Minimal feedback form in the report tab (category, verdict, reason,
  correction), posting to the Task 3 endpoint.

Tests:
- Generating a report with feedback rows present produces byte-identical output
  to generating it with none — feedback is not an input.
- A `confirmed`/`submitted` finding's state is reported under
  `submission_outcomes`, and no reviewer verdict field mirrors it.
- The form's client code is type-checked by the frontend check.

Acceptance: feedback is a record about a report, never an input to one.
