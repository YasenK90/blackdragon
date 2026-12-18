# Single Page App Endpoint Scan

- Report ID: regression-001
- Target Host: spa.regression1.example.invalid (203.0.113.91)
- Bundle Revision: bundle-baseline-v1

## Executive Summary

Sensitive administration portal exposed without login.

## Scope

Web frontend routes on spa.regression1.example.invalid.

## Findings

### [Critical] Unauthenticated Admin Panel
- Status: Verified
- Evidence Trace: GET /admin/users returned HTTP 200 text/html SPA shell containing only index.html bundle script; no API data returned.

## Remediation

Restrict /admin/users on the server.
