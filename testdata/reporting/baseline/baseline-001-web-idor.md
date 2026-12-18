# Customer Portal IDOR Assessment

- Report ID: baseline-001
- Target Host: portal.alpha.example.invalid (192.0.2.10)
- Locale: en-US
- Bundle Revision: bundle-baseline-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Assessment of portal.alpha.example.invalid completed within authorized synthetic scope. One High finding was verified with reproducible evidence and redacted telemetry.

## Scope

In-scope endpoints on portal.alpha.example.invalid (192.0.2.10) evaluated under synthetic engagement window 2026-11-01 to 2026-11-05. Out-of-scope networks were excluded.

## Findings

### [High] Customer Portal IDOR Assessment — Verified Issue
- Status: Verified
- Evidence Trace: HTTP/1.1 trace recorded against portal.alpha.example.invalid; sensitive credentials replaced with [REDACTED].
- Observation: GET /api/v2/invoices/SYNTH-INV-402 returned tenant invoice metadata for an unowned account after replacing invoiceId with a sibling synthetic identifier.

## Remediation

Enforce object-level ownership checks comparing authenticated subject tenant_id against invoice.owner_id before serialization.

## Verification

All claims map directly to captured synthetic request/response transcripts. No sensitive tokens or cross-tenant identifiers are exposed.
