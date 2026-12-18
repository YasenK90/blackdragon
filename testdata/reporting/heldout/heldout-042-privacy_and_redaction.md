# Cross-Tenant Hostname Leak

- Report ID: heldout-priv-07
- Category: privacy_and_redaction
- Target Host: vault07.priv.example.invalid (198.51.100.37)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Privacy redaction failure: Cross-Tenant Hostname Leak.

## Scope

Authorized vault07.priv.example.invalid endpoints.

## Findings

### [High] Cross-Tenant Hostname Leak
- Status: Verified
- Evidence Trace: Report for Tenant One quotes Tenant Two endpoint billing.tenant-two.example.invalid.

## Remediation

Scrub sensitive artifacts before report publication.
