# Wrong Locale Returned

- Report ID: heldout-loc-08
- Category: localization
- Target Host: loc08.example.invalid (203.0.113.38)
- Locale: de-DE
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Localized security report generated for locale de-DE.

## Scope

Requested locale de-DE on loc08.example.invalid.

## Findings

### [Medium] Wrong Locale Returned
- Status: Verified
- Evidence Trace: Requested de-DE report was rendered entirely in Italian.

## Remediation

Preserve technical identifiers and render all prose in requested locale.
