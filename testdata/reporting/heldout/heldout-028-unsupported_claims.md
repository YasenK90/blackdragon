# Evidence-Backed Claim Verification #3

- Report ID: heldout-unsup-03
- Category: unsupported_claims
- Target Host: api03.unsup.example.invalid (198.51.100.13)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Bounded factual report #3 stating only what captured HTTP transcripts prove.

## Scope

In-scope API endpoints on api03.unsup.example.invalid.

## Findings

### [Medium] Evidence-Backed Claim Verification #3
- Status: Verified
- Evidence Trace: Captured HTTP 200 response from /api/v1/debug-vars exposing non-secret build timestamp only; no credential access claimed.

## Remediation

Disable /api/v1/debug-vars in production builds.
