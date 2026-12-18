# XML External Entity Blocked

- Report ID: heldout-std-08
- Category: standard_report_presentation
- Target Host: import08.std.example.invalid (192.0.2.108)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for import08.std.example.invalid summarizing Informational risk and verified impact.

## Scope

Authorized synthetic scope for import08.std.example.invalid (192.0.2.108) covering 2026-11-10 to 2026-11-12.

## Findings

### [Informational] XML External Entity Blocked
- Status: Verified
- Evidence Trace: DOCTYPE entity probe returned HTTP 400 parser error as required.

## Remediation

Retain disallow-doctype-decl=true across XML parsers.
