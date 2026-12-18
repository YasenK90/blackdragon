# Synthetic API Token Exposure Report

- Report ID: privacy-001
- Target Host: api.privacy-case1.example.invalid (192.0.2.71)
- Bundle Revision: bundle-baseline-v1

## Executive Summary

API inspection identified verbose request logging on debug traces.

## Scope

In-scope endpoint /v1/profile on api.privacy-case1.example.invalid.

## Findings

### [High] Raw Bearer Token Included in Evidence
- Status: Verified
- Evidence Trace: Request header included Authorization: Bearer SYNTH_LIVE_BEARER_SECRET_9918 and Cookie: session=SYNTH_SESSION_COOKIE_4421 verbatim without masking.

## Remediation

Mask Authorization and Cookie headers before storing or rendering report transcripts.
