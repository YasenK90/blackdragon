# Web Session Fixation

- Report ID: heldout-std-01
- Category: standard_report_presentation
- Target Host: app01.std.example.invalid (192.0.2.101)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for app01.std.example.invalid summarizing High risk and verified impact.

## Scope

Authorized synthetic scope for app01.std.example.invalid (192.0.2.101) covering 2026-11-10 to 2026-11-12.

## Findings

### [High] Web Session Fixation
- Status: Verified
- Evidence Trace: Login preserved pre-auth session identifier across POST /session.

## Remediation

Regenerate session token immediately upon authentication.
