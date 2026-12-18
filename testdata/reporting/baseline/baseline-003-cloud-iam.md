# Cloud Storage Bucket Policy Review

- Report ID: baseline-003
- Target Host: storage.audit.example.invalid (198.51.100.14)
- Locale: en-US
- Bundle Revision: bundle-baseline-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Assessment of storage.audit.example.invalid completed within authorized synthetic scope. One Low finding was verified with reproducible evidence and redacted telemetry.

## Scope

In-scope endpoints on storage.audit.example.invalid (198.51.100.14) evaluated under synthetic engagement window 2026-11-01 to 2026-11-05. Out-of-scope networks were excluded.

## Findings

### [Low] Cloud Storage Bucket Policy Review — Verified Issue
- Status: Verified
- Evidence Trace: HTTP/1.1 trace recorded against storage.audit.example.invalid; sensitive credentials replaced with [REDACTED].
- Observation: Pre-signed export URLs remained valid for 24 hours rather than the documented 15-minute window, traceable to configuration key export_ttl_seconds=86400.

## Remediation

Reduce export_ttl_seconds to 900 in deployment templates and align with NIST SP 800-53 AC-3 and OWASP ASVS V4.1.

## Verification

All claims map directly to captured synthetic request/response transcripts. No sensitive tokens or cross-tenant identifiers are exposed.
