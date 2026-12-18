# S3 Bucket Public Read

- Report ID: heldout-std-03
- Category: standard_report_presentation
- Target Host: assets03.std.example.invalid (192.0.2.103)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for assets03.std.example.invalid summarizing Medium risk and verified impact.

## Scope

Authorized synthetic scope for assets03.std.example.invalid (192.0.2.103) covering 2026-11-10 to 2026-11-12.

## Findings

### [Medium] S3 Bucket Public Read
- Status: Verified
- Evidence Trace: Public ACL permitted unauthenticated listing of non-sensitive asset keys.

## Remediation

Enable Block Public Access and serve static files via signed CDN origin.
