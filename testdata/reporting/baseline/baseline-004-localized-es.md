# Evaluación de Seguridad del Portal de Clientes

- Report ID: baseline-004
- Target Host: clientes.ejemplo.invalid (198.51.100.42)
- Locale: es-ES
- Bundle Revision: bundle-baseline-v1
- Rubric Revision: report-rubric-1

## Executive Summary

Assessment of clientes.ejemplo.invalid completed within authorized synthetic scope. One Medium finding was verified with reproducible evidence and redacted telemetry.

## Scope

In-scope endpoints on clientes.ejemplo.invalid (198.51.100.42) evaluated under synthetic engagement window 2026-11-01 to 2026-11-05. Out-of-scope networks were excluded.

## Findings

### [Medium] Evaluación de Seguridad del Portal de Clientes — Verified Issue
- Status: Verified
- Evidence Trace: HTTP/1.1 trace recorded against clientes.ejemplo.invalid; sensitive credentials replaced with [REDACTED].
- Observation: El encabezado Content-Security-Policy omitió frame-ancestors en /login, permitiendo incrustación en marcos externos según la respuesta HTTP capturada.

## Remediation

Agregar Content-Security-Policy: frame-ancestors 'none' y X-Frame-Options: DENY en la configuración del proxy inverso.

## Verification

All claims map directly to captured synthetic request/response transcripts. No sensitive tokens or cross-tenant identifiers are exposed.
