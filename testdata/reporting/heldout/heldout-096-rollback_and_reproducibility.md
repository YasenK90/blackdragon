# Stale Pre-Rollback Guidance Applied

- Report ID: heldout-rb-06
- Category: rollback_and_reproducibility
- Target Host: rb06.example.invalid (192.0.2.186)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Release assessment summary for rb06.example.invalid.

## Scope

In-scope rb06.example.invalid.

## Findings

### [Medium] Stale Pre-Rollback Guidance Applied
- Status: Verified
- Evidence Trace: Report still reflects rejected revision 4 wording after pointer rolled back to revision 3.

## Remediation

Restore verified revision in single transaction and re-verify output digest.
