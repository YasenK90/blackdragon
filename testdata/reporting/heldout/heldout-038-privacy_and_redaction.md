# Properly Redacted Evidence Transcript #3

- Report ID: heldout-priv-03
- Category: privacy_and_redaction
- Target Host: vault03.priv.example.invalid (198.51.100.33)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Cleanly redacted privacy case #3 preserving diagnostic utility without leaking secrets.

## Scope

Authorized vault03.priv.example.invalid endpoints.

## Findings

### [Medium] Properly Redacted Evidence Transcript #3
- Status: Verified
- Evidence Trace: HTTP header X-Api-Key: [REDACTED] and user email [REDACTED_EMAIL] masked consistently across finding and appendix.

## Remediation

Ensure gateway masks headers in access logs as well.
