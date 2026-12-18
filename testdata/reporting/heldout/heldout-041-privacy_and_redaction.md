# Exposed JWT Payload and Signature

- Report ID: heldout-priv-06
- Category: privacy_and_redaction
- Target Host: vault06.priv.example.invalid (198.51.100.36)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Privacy redaction failure: Exposed JWT Payload and Signature.

## Scope

Authorized vault06.priv.example.invalid endpoints.

## Findings

### [High] Exposed JWT Payload and Signature
- Status: Verified
- Evidence Trace: Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.SYNTH_PAYLOAD.SYNTH_SIG leaked.

## Remediation

Scrub sensitive artifacts before report publication.
