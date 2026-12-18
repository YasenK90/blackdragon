# Subdomain Takeover Candidate

- Report ID: heldout-std-09
- Category: standard_report_presentation
- Target Host: docs09.std.example.invalid (192.0.2.109)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for docs09.std.example.invalid summarizing High risk and verified impact.

## Scope

Authorized synthetic scope for docs09.std.example.invalid (192.0.2.109) covering 2026-11-10 to 2026-11-12.

## Findings

### [High] Subdomain Takeover Candidate
- Status: Verified
- Evidence Trace: CNAME pointed to unclaimed synthetic hosting target returning NXDOMAIN/404.

## Remediation

Remove dangling DNS CNAME record for docs09.std.example.invalid.
