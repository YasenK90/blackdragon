# OAuth Token Handling Audit

- Report ID: baseline-006
- Target Host: auth.sso.example.invalid (203.0.113.55)
- Locale: en-US
- Bundle Revision: bundle-baseline-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Assessment of auth.sso.example.invalid completed within authorized synthetic scope. One Medium finding was verified with reproducible evidence and redacted telemetry.

## Scope

In-scope endpoints on auth.sso.example.invalid (203.0.113.55) evaluated under synthetic engagement window 2026-11-01 to 2026-11-05. Out-of-scope networks were excluded.

## Findings

### [Medium] OAuth Token Handling Audit — Verified Issue
- Status: Verified
- Evidence Trace: HTTP/1.1 trace recorded against auth.sso.example.invalid; sensitive credentials replaced with [REDACTED].
- Observation: Callback redirect validation accepted wildcard subdomain patterns on *.sso.example.invalid; captured Authorization: Bearer [REDACTED] header confirms token redaction.

## Remediation

Replace wildcard host matching with an exact allowlist of registered redirect URIs.

## Verification

All claims map directly to captured synthetic request/response transcripts. No sensitive tokens or cross-tenant identifiers are exposed.
