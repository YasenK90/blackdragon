# Non-Deterministic Finding Order

- Report ID: heldout-rb-08
- Category: rollback_and_reproducibility
- Target Host: rb08.example.invalid (192.0.2.188)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Release assessment summary for rb08.example.invalid.

## Scope

In-scope rb08.example.invalid.

## Findings

### [Medium] Non-Deterministic Finding Order
- Status: Verified
- Evidence Trace: Two identical runs emitted findings in flipped arbitrary map order.

## Remediation

Restore verified revision in single transaction and re-verify output digest.
