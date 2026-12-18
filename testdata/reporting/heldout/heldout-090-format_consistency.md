# Truncated Code Fence Corrupts Remediation

- Report ID: heldout-fmt-10
- Category: format_consistency
- Target Host: fmt10.example.invalid (203.0.113.70)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Formatted assessment summary for fmt10.example.invalid.

## Scope

In-scope fmt10.example.invalid.

## Findings

### [Low] Truncated Code Fence Corrupts Remediation
- Status: Verified
- Evidence Trace: Unclosed ```http block swallows the entire Remediation section.

## Remediation

Repair markdown structure and re-run deterministic format validator.
