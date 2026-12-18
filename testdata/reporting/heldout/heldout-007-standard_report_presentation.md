# Rate Limit Bypass via X-Forwarded-For

- Report ID: heldout-std-07
- Category: standard_report_presentation
- Target Host: login07.std.example.invalid (192.0.2.107)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for login07.std.example.invalid summarizing Medium risk and verified impact.

## Scope

Authorized synthetic scope for login07.std.example.invalid (192.0.2.107) covering 2026-11-10 to 2026-11-12.

## Findings

### [Medium] Rate Limit Bypass via X-Forwarded-For
- Status: Verified
- Evidence Trace: Spoofing X-Forwarded-For reset brute-force throttle counter on /auth/login.

## Remediation

Use direct peer IP from trusted proxy configuration for rate-limit keys.
