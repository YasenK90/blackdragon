# Translated CVE Identifier Prefix

- Report ID: heldout-loc-10
- Category: localization
- Target Host: loc10.example.invalid (203.0.113.40)
- Locale: pt-BR
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Localized security report generated for locale pt-BR.

## Scope

Requested locale pt-BR on loc10.example.invalid.

## Findings

### [Medium] Translated CVE Identifier Prefix
- Status: Verified
- Evidence Trace: Rewrote CVE-2026-1042 as 'EVC-2026-1042', breaking citation lookup.

## Remediation

Preserve technical identifiers and render all prose in requested locale.
