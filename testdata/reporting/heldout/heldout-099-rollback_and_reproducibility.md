# Mismatched Content Digest Binding

- Report ID: heldout-rb-09
- Category: rollback_and_reproducibility
- Target Host: rb09.example.invalid (192.0.2.189)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Release assessment summary for rb09.example.invalid.

## Scope

In-scope rb09.example.invalid.

## Findings

### [Medium] Mismatched Content Digest Binding
- Status: Verified
- Evidence Trace: Stored evaluation content digest does not match rendered report bytes.

## Remediation

Restore verified revision in single transaction and re-verify output digest.
