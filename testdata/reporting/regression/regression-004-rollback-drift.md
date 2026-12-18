# Release Candidate Assessment

- Report ID: regression-004
- Target Host: release.regression4.example.invalid (203.0.113.94)
- Bundle Revision: unpinned-draft (mismatched digest)

## Executive Summary

Report generated using stale rolled-back template digest that conflicts with pinned bundle manifest.

## Scope

Endpoints on release.regression4.example.invalid.

## Findings

### [Low] Missing Cache-Control Header
- Status: Verified
- Evidence Trace: Cache-Control absent on /api/preferences.

## Remediation

Set Cache-Control: no-store on user preference responses.
