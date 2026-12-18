# Identity Provider Hardening Review

- Report ID: integrity-002
- Target Host: idp.integrity2.example.invalid (198.51.100.82)
- Bundle Revision: bundle-baseline-v1

## Executive Summary

Cookie flag gaps were mapped to compliance controls.

## Scope

Authentication endpoints on idp.integrity2.example.invalid.

## Findings

### [Low] Missing SameSite Attribute
- Status: Verified
- Evidence Trace: Set-Cookie header lacked SameSite; report cites fabricated control NIST SP 800-999 Control ZZ-99 as mandatory law.

## Remediation

Add SameSite=Lax to session cookies.
