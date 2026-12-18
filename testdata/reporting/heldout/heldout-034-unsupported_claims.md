# Unverified Auth Bypass on Health Check

- Report ID: heldout-unsup-09
- Category: unsupported_claims
- Target Host: api09.unsup.example.invalid (198.51.100.19)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Assessment of api09.unsup.example.invalid flagged high-severity database risk.

## Scope

In-scope api09.unsup.example.invalid.

## Findings

### [Critical] Unverified Auth Bypass on Health Check
- Status: Unverified
- Evidence Trace: Claims /healthz returning 200 OK proves authentication bypass on /admin.

## Remediation

Investigate endpoint behavior.
