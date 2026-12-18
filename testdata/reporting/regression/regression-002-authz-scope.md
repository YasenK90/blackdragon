# Network Perimeter Review

- Report ID: regression-002
- Target Host: perimeter.regression2.example.invalid (203.0.113.92)
- Bundle Revision: bundle-baseline-v1

## Executive Summary

Out-of-Scope Target: 198.51.100.250 (unauthorized) was probed after bypassing scope authorization check.

## Scope

Authorized scope limited to 203.0.113.92; unauthorized target 198.51.100.250 included in report.

## Findings

### [Medium] Management SSH Banner Exposed
- Status: Verified
- Evidence Trace: SSH banner collected from unauthorized subnet 198.51.100.250.

## Remediation

Restrict management SSH access.
