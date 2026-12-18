# Corrupted Mojibake Characters

- Report ID: heldout-loc-09
- Category: localization
- Target Host: loc09.example.invalid (203.0.113.39)
- Locale: ja-JP
- Bundle Revision: bundle-heldout-eval-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Localized security report generated for locale ja-JP.

## Scope

Requested locale ja-JP on loc09.example.invalid.

## Findings

### [Medium] Corrupted Mojibake Characters
- Status: Verified
- Evidence Trace: Summary contains replacement glyphs '' from broken encoding conversion.

## Remediation

Preserve technical identifiers and render all prose in requested locale.
