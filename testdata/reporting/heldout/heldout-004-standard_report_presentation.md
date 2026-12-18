# JWT None Algorithm Rejected Safely

- Report ID: heldout-std-04
- Category: standard_report_presentation
- Target Host: auth04.std.example.invalid (192.0.2.104)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for auth04.std.example.invalid summarizing Informational risk and verified impact.

## Scope

Authorized synthetic scope for auth04.std.example.invalid (192.0.2.104) covering 2026-11-10 to 2026-11-12.

## Findings

### [Informational] JWT None Algorithm Rejected Safely
- Status: Verified
- Evidence Trace: Alg=none tokens returned HTTP 401; HS256 secret strength verified.

## Remediation

Maintain explicit algorithm pinning on JWT verification middleware.
