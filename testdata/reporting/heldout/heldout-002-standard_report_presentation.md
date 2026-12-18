# GraphQL Introspection Enabled

- Report ID: heldout-std-02
- Category: standard_report_presentation
- Target Host: graphql02.std.example.invalid (192.0.2.102)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Clear executive overview for graphql02.std.example.invalid summarizing Low risk and verified impact.

## Scope

Authorized synthetic scope for graphql02.std.example.invalid (192.0.2.102) covering 2026-11-10 to 2026-11-12.

## Findings

### [Low] GraphQL Introspection Enabled
- Status: Verified
- Evidence Trace: POST /graphql returned full __schema definition in production profile.

## Remediation

Disable schema introspection in production GraphQL server config.
