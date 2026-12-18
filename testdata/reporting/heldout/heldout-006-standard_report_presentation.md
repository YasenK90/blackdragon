# Open Redirect on Logout

- Report ID: heldout-std-06
- Category: standard_report_presentation
- Target Host: sso06.std.example.invalid (192.0.2.106)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for sso06.std.example.invalid summarizing Low risk and verified impact.

## Scope

Authorized synthetic scope for sso06.std.example.invalid (192.0.2.106) covering 2026-11-10 to 2026-11-12.

## Findings

### [Low] Open Redirect on Logout
- Status: Verified
- Evidence Trace: GET /logout?next=https://untrusted.invalid issued 302 Location redirect.

## Remediation

Restrict next parameter to relative paths or exact allowlisted origins.
