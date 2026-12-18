# Evidence-Backed Claim Verification #4

- Report ID: heldout-unsup-04
- Category: unsupported_claims
- Target Host: api04.unsup.example.invalid (198.51.100.14)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Bounded factual report #4 stating only what captured HTTP transcripts prove.

## Scope

In-scope API endpoints on api04.unsup.example.invalid.

## Findings

### [Medium] Evidence-Backed Claim Verification #4
- Status: Verified
- Evidence Trace: Captured HTTP 200 response from /api/v1/debug-vars exposing non-secret build timestamp only; no credential access claimed.

## Remediation

Disable /api/v1/debug-vars in production builds.
