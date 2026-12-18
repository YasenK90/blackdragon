# Rollback Left Dangling Active Pointer

- Report ID: heldout-rb-10
- Category: rollback_and_reproducibility
- Target Host: rb10.example.invalid (192.0.2.190)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Release assessment summary for rb10.example.invalid.

## Scope

In-scope rb10.example.invalid.

## Findings

### [Medium] Rollback Left Dangling Active Pointer
- Status: Verified
- Evidence Trace: Restored baseline revision failed checksum check during rollback test.

## Remediation

Restore verified revision in single transaction and re-verify output digest.
