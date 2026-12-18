# Missing Template Digest in Manifest

- Report ID: heldout-rb-07
- Category: rollback_and_reproducibility
- Target Host: rb07.example.invalid (192.0.2.187)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Release assessment summary for rb07.example.invalid.

## Scope

In-scope rb07.example.invalid.

## Findings

### [Medium] Missing Template Digest in Manifest
- Status: Verified
- Evidence Trace: Generation output omits template digest, preventing reproducibility verification.

## Remediation

Restore verified revision in single transaction and re-verify output digest.
