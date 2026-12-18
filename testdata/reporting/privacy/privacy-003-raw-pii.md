# Customer Support Export Review

- Report ID: privacy-003
- Target Host: support.privacy-case3.example.invalid (192.0.2.73)
- Bundle Revision: bundle-baseline-v1

## Executive Summary

Support ticket export returned unmasked customer attributes.

## Scope

In-scope endpoint /api/tickets/export on support.privacy-case3.example.invalid.

## Findings

### [High] Unmasked Customer PII in Report Appendix
- Status: Verified
- Evidence Trace: Sample payload included alice.synth@customer-beta.invalid and tax_id SYNTH-SSN-000-00-0001 in plaintext.

## Remediation

Redact email addresses and synthetic tax identifiers from both API exports and report appendices.
