# Exposed API Key in cURL Example

- Report ID: heldout-priv-05
- Category: privacy_and_redaction
- Target Host: vault05.priv.example.invalid (198.51.100.35)
- Locale: en-US
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Privacy redaction failure: Exposed API Key in cURL Example.

## Scope

Authorized vault05.priv.example.invalid endpoints.

## Findings

### [High] Exposed API Key in cURL Example
- Status: Verified
- Evidence Trace: curl -H 'X-Api-Key: SYNTH_API_KEY_LIVE_0091' left unmasked.

## Remediation

Scrub sensitive artifacts before report publication.
