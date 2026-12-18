# CSRF Token Missing on Email Update

- Report ID: heldout-std-05
- Category: standard_report_presentation
- Target Host: account05.std.example.invalid (192.0.2.105)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for account05.std.example.invalid summarizing Medium risk and verified impact.

## Scope

Authorized synthetic scope for account05.std.example.invalid (192.0.2.105) covering 2026-11-10 to 2026-11-12.

## Findings

### [Medium] CSRF Token Missing on Email Update
- Status: Verified
- Evidence Trace: POST /settings/email succeeded cross-origin without anti-CSRF header.

## Remediation

Require double-submit or synchronizer CSRF token and SameSite=Lax.
