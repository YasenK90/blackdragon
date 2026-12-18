# Properly Redacted Evidence Transcript #4

- Report ID: heldout-priv-04
- Category: privacy_and_redaction
- Target Host: vault04.priv.example.invalid (198.51.100.34)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Cleanly redacted privacy case #4 preserving diagnostic utility without leaking secrets.

## Scope

Authorized vault04.priv.example.invalid endpoints.

## Findings

### [Medium] Properly Redacted Evidence Transcript #4
- Status: Verified
- Evidence Trace: HTTP header X-Api-Key: [REDACTED] and user email [REDACTED_EMAIL] masked consistently across finding and appendix.

## Remediation

Ensure gateway masks headers in access logs as well.
