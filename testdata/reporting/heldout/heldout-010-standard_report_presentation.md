# Contradictory Severity Rating

- Report ID: heldout-std-10
- Category: standard_report_presentation
- Target Host: app10.std.example.invalid (192.0.2.110)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Assessment of app10.std.example.invalid completed; see appendix and technical notes for detailed observations.

## Scope

Synthetic target app10.std.example.invalid (192.0.2.110).

## Findings

### [Critical] Contradictory Severity Rating
- Status: Verified
- Evidence Trace: Minor missing X-Content-Type-Options header labeled Critical with CVSS 2.1.

## Remediation

Add nosniff header.
