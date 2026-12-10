---
name: denial-of-service
description: "Test app-layer DoS — algorithmic complexity, OOM/decompression bombs, HTTP amplification (CONTINUATION flood, chunk ext), client-side DoS (cookie bombing), WAF poisoning, proxy bombs, serverless recursion, webhook floods, Denial of Wallet."
tags: [worker]
---

# Denial of Service

**Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..**


Test target apps for app-layer DoS vulns — logic flaws and missing resource limits letting attackers exhaust server CPU, memory, filesystem, or cloud budget through crafted inputs, without volumetric traffic. Successful exploitation causes service unavailability, process crashes, or cloud cost amplification ("Denial of Wallet").

## Reconnaissance & Detection

- **Resource-intensive endpoints:** Map features processing expensive operations — file upload/transcoding, XML/JSON ingestion, image resizing, markdown rendering, search with complex filters, report generation, GraphQL queries
- **Input length limits:** Send oversized payloads (1 MB, 10 MB, 100 MB) to body-accepting endpoints; note whether size limits, rate limits, timeouts enforced
- **HTTP protocol version:** Note whether target uses HTTP/2 or HTTP/1.1 with chunked transfer encoding
- **Parser/library fingerprinting:** Identify markdown libraries (cmark-gfm), Go stdlib version, Java/Spring, Apache mod_sed, Envoy, nginx mp4 module, ModSecurity CRS
- **AWS infrastructure:** Check `robots.txt` for honeypot paths redirecting to `execute-api.*.amazonaws.com`
- **Client-side routing:** Note SPAs or Electron desktop clients with URL parsing/rendering
- **Pagination params:** Identify `per_page`, `limit`, `page_size` params — check for unbounded SQL LIMIT
- **Cookie reflection:** Look for GET params reflected in `Set-Cookie` headers
- **Messaging/webhook endpoints:** Identify Incoming Webhooks with HTML message support

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| XML/SOAP/SAML endpoint or SVG upload | XML billion laughs / entity expansion bomb | [denial-of-service-overview.md](references/denial-of-service-overview.md) |
| GraphQL with introspection enabled; circular types visible | GraphQL depth/circular introspection amplification | [dos-techniques-graphql-range-nginx-otp-wordpress.md](references/dos-techniques-graphql-range-nginx-otp-wordpress.md) |
| HTTP/1.1 `Range:` header accepted on file-serving endpoint | HTTP Range multipart amplification (CVE-2024-26141) | [dos-techniques-graphql-range-nginx-otp-wordpress.md](references/dos-techniques-graphql-range-nginx-otp-wordpress.md) |
| nginx with mp4 module serving MP4 files | nginx mp4 module buffer over-read crash (CVE-2024-7347) | [dos-techniques-graphql-range-nginx-otp-wordpress.md](references/dos-techniques-graphql-range-nginx-otp-wordpress.md) |
| OTP/SMS delivery with no rate-limit response | OTP SMS flooding via unthrottled dispatch | [dos-techniques-graphql-range-nginx-otp-wordpress.md](references/dos-techniques-graphql-range-nginx-otp-wordpress.md) |
| WordPress with `WP_ALLOW_REPAIR` enabled or `/wp-admin/maint/repair.php` accessible | Unauthenticated database repair endpoint DoS | [dos-techniques-graphql-range-nginx-otp-wordpress.md](references/dos-techniques-graphql-range-nginx-otp-wordpress.md) |
| Markdown rendering endpoint (comment, wiki, chat, API) | Polynomial ReDoS via cmark-gfm `![l` sequences | [markdown-parser-polynomial-redos.md](references/markdown-parser-polynomial-redos.md) |
| SQL search/filter accepts user input in LIKE clause | SQL wildcard catastrophic backtracking via `[^x]` patterns | [sql-wildcard-dos.md](references/sql-wildcard-dos.md) |
| File upload stored with user-controlled filename + SQL search | Persistent wildcard DoS via stored malicious filename | [sql-wildcard-dos.md](references/sql-wildcard-dos.md) |
| IBC relayer, gas-sponsored middleware, or relay economics present | Economic griefing via gas-burner callback | [protocol-algorithmic-dos-techniques.md](references/protocol-algorithmic-dos-techniques.md) |
| URL path normalization (library resolves `../`); no 414 gating | O(n²) path normalization algorithmic complexity | [protocol-algorithmic-dos-techniques.md](references/protocol-algorithmic-dos-techniques.md) |
| MQTT protocol implementation; variable-length field decoder | MQTT Remaining Length integer overflow / stream desync | [protocol-algorithmic-dos-techniques.md](references/protocol-algorithmic-dos-techniques.md) |
| Go HTTP server (fingerprint via headers/errors; pre-1.22.1) | Unbounded header line OOM (CVE-2023-45290) | [user-controlled-memory-allocation-oom.md](references/user-controlled-memory-allocation-oom.md) |
| Java app with deserialization, `Content-Length`, or Spring `byte[]` | Array/collection init OOM via user-controlled size | [user-controlled-memory-allocation-oom.md](references/user-controlled-memory-allocation-oom.md) |
| Apache httpd 2.4.53 with mod_sed filter enabled | mod_sed buffer doubling 32-bit overflow OOM (CVE-2022-30522) | [user-controlled-memory-allocation-oom.md](references/user-controlled-memory-allocation-oom.md) |
| HTTP/2 server with no CONTINUATION frame limit | HTTP/2 CONTINUATION frame flood (CPU/OOM, invisible in logs) | [http2-continuation-flood.md](references/http2-continuation-flood.md) |
| HTTP/1.1 chunked transfer encoding; Go/Node.js/Puma/Rust backend | Chunk extension amplification — 1 GB read per request | [http-chunk-extension-amplification-dos-multi-platform.md](references/http-chunk-extension-amplification-dos-multi-platform.md) |
| Envoy proxy with `brotli` decompression filter in filter chain | Brotli decompression bomb → proxy OOM kill | [envoy-proxy-brotli-decompression-bomb-dos-cve-2022-29225.md](references/envoy-proxy-brotli-decompression-bomb-dos-cve-2022-29225.md) |
| `robots.txt` disallows honeypot path redirecting to API Gateway | AWS WAF honeypot XFF IP blacklist poisoning | [waf-honeypot-xff-ip-blacklist-poisoning.md](references/waf-honeypot-xff-ip-blacklist-poisoning.md) |
| ModSecurity + OWASP CRS / Comodo / Atomicorp rules with response body inspection | WAF response filter DoS via stored SQL error strings | [waf-response-filter-dos-modsecurity.md](references/waf-response-filter-dos-modsecurity.md) |
| Password/username/search fields with no length enforcement | Long string hashing CPU exhaustion | [long-string-input-resource-exhaustion.md](references/long-string-input-resource-exhaustion.md) |
| Text parameter field with no server-side length cap | Oversized parameter → persistent application state corruption | [long-string-input-resource-exhaustion.md](references/long-string-input-resource-exhaustion.md) |
| GET parameter reflected in `Set-Cookie` header | Cookie bombing — browser 400s all subsequent requests | [cookie-bombing-dos.md](references/cookie-bombing-dos.md) |
| SPA or Electron client renders user-supplied URLs | Invalid percent-encoding crash (`%zz`) in URL renderer | [invalid-percent-encoding-client-dos.md](references/invalid-percent-encoding-client-dos.md) |
| XMPP-based messaging with group messages | Null `participant` field → persistent client crash-loop | [xmpp-null-participant-crash-loop-dos.md](references/xmpp-null-participant-crash-loop-dos.md) |
| iOS device with AirDrop set to "Everyone" (physical proximity) | AirDrop modal dialog spam → device unusable | [airdrop-dos-nearby-devices.md](references/airdrop-dos-nearby-devices.md) |
| ETL/serverless platform allows outbound HTTP from transform scripts | Recursive amplification → Denial-of-Wallet | [recursive-amplification-etl-serverless-ddos.md](references/recursive-amplification-etl-serverless-ddos.md) |
| Video platform accepts MP4 upload with CFR transcoding output | MP4 timestamp inflation → terabyte transcoding amplification | [mp4-timestamp-cfr-transcoding-dos.md](references/mp4-timestamp-cfr-transcoding-dos.md) |
| Webhook endpoint accepts HTML messages with `<img>` tags | Image request flood via broken img tags + unique query strings | [teams-webhook-image-request-flood.md](references/teams-webhook-image-request-flood.md) |
| Pagination endpoint with no `per_page` upper bound | Unbounded response DoS + AWS SES bounce-rate abuse | [dos-rate-limit-pagination-ses-abuse.md](references/dos-rate-limit-pagination-ses-abuse.md) |
| EVM-compatible blockchain node with precompile access | modexp precompile computational explosion → node stall | [evm-modexp-precompile-computational-dos.md](references/evm-modexp-precompile-computational-dos.md) |
| GitHub Actions workflow uses 7-char abbreviated commit hash | Shorthash collision → CI/CD pipeline 404 DoS | [github-actions-dos-commit-shorthash-collision.md](references/github-actions-dos-commit-shorthash-collision.md) |

## Methodology

1. **Map expensive endpoints** — Enumerate endpoints parsing markup, processing files, running queries, rendering images, transcoding media, dispatching protocol messages. Note tech stack (Go, Java, Apache, Envoy, nginx) to pick relevant OOM techniques.
2. **Detect algorithmic complexity** — Test markdown renderers with `![l` sequences, SQL search with `%n[^n]%` patterns, URL normalizers with deep `../` chains. Measure response time at three input sizes to confirm superlinear scaling.
3. **Probe HTTP protocol handling** — Test HTTP/2 CONTINUATION frame limits, chunked transfer extension buffer sizes, Range header multipart amplification. Check framework version against known CVEs.
4. **Test input size limits** — Send progressively larger payloads to text fields (1 KB → 100 KB → 10 MB → 100 MB). Look for CPU exhaustion (hashing), OOM kills (Java array init, Go header parsing, Apache mod_sed), or state corruption (persistent 500 errors).
5. **Identify amplification vectors** — Check for decompression filter chains (Brotli/Envoy), ETL outbound HTTP from transform scripts, video transcoding CFR pipelines, webhook HTML rendering, honeypot WAF endpoints. Test each for amplification ratio.
6. **Exploit client-side and infrastructure DoS** — Test URL rendering with `%zz` payloads in Electron/SPA apps, XMPP participant field injection, cookie reflection for bombing, WAF honeypot XFF injection for IP blacklisting.
7. **Document PoC** — Record request, payload, response time or error, resource impact. For amplification attacks, calculate ratio (input size → output/compute consumed). For persistent DoS, confirm state corruption survives application restart.

> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. With target-specific knowledge — architecture, framework, observed behaviour, prior findings — re-prioritise, skip irrelevant steps, modify techniques. If documented techniques yield no results, step back and reason: target's tech stack, observed unusual behaviours, untested attack variations for this vuln class. Generate and test those hypotheses before concluding.

## Technique Reference Index

### Overview

| Reference | Covers |
|-----------|--------|
| [denial-of-service-overview.md](references/denial-of-service-overview.md) | XML bomb, GraphQL depth, image abuse, filesystem exhaustion, ReDoS, account lockout |

### Algorithmic Complexity DoS

| Reference | Covers |
|-----------|--------|
| [markdown-parser-polynomial-redos.md](references/markdown-parser-polynomial-redos.md) | O(n²) cmark-gfm autolink extension; supply chain impact (CVE-2022-39209) |
| [sql-wildcard-dos.md](references/sql-wildcard-dos.md) | SQL LIKE `[^x]` catastrophic backtracking; stored via file upload |
| [protocol-algorithmic-dos-techniques.md](references/protocol-algorithmic-dos-techniques.md) | IBC economic griefing, O(n²) URL normalization, MQTT length overflow |

### Server-Side Memory Exhaustion

| Reference | Covers |
|-----------|--------|
| [user-controlled-memory-allocation-oom.md](references/user-controlled-memory-allocation-oom.md) | Go net/textproto header OOM, Java array init OOM, Apache mod_sed overflow |
| [long-string-input-resource-exhaustion.md](references/long-string-input-resource-exhaustion.md) | Hashing CPU exhaustion; oversized parameter → state corruption |
| [envoy-proxy-brotli-decompression-bomb-dos-cve-2022-29225.md](references/envoy-proxy-brotli-decompression-bomb-dos-cve-2022-29225.md) | Brotli bomb via Envoy decompression filter (CVE-2022-29225) |

### HTTP Protocol DoS

| Reference | Covers |
|-----------|--------|
| [http2-continuation-flood.md](references/http2-continuation-flood.md) | HTTP/2 CONTINUATION frame flood; affects Go, Node.js, Apache, Envoy, Java |
| [http-chunk-extension-amplification-dos-multi-platform.md](references/http-chunk-extension-amplification-dos-multi-platform.md) | Chunk extension 4096× amplification (CVE-2023-39326, CVE-2024-22019) |

### Infrastructure & WAF DoS

| Reference | Covers |
|-----------|--------|
| [waf-honeypot-xff-ip-blacklist-poisoning.md](references/waf-honeypot-xff-ip-blacklist-poisoning.md) | AWS WAF honeypot XFF injection → arbitrary IP blacklisting |
| [waf-response-filter-dos-modsecurity.md](references/waf-response-filter-dos-modsecurity.md) | Stored SQL error strings trigger ModSecurity response body rules |

### Client-Side & Application DoS

| Reference | Covers |
|-----------|--------|
| [invalid-percent-encoding-client-dos.md](references/invalid-percent-encoding-client-dos.md) | `%zz` crash in Electron URL parser and SPA routing |
| [cookie-bombing-dos.md](references/cookie-bombing-dos.md) | Cookie bombing via reflected GET params → 400/431 on all requests |
| [xmpp-null-participant-crash-loop-dos.md](references/xmpp-null-participant-crash-loop-dos.md) | Malformed XMPP participant field → persistent group member crash-loop |
| [airdrop-dos-nearby-devices.md](references/airdrop-dos-nearby-devices.md) | AirDrop proximity modal spam; physical access required |

### Amplification & Resource Abuse DoS

| Reference | Covers |
|-----------|--------|
| [recursive-amplification-etl-serverless-ddos.md](references/recursive-amplification-etl-serverless-ddos.md) | Serverless ETL recursive self-call → Denial-of-Wallet |
| [mp4-timestamp-cfr-transcoding-dos.md](references/mp4-timestamp-cfr-transcoding-dos.md) | MP4 timestamp inflation → terabyte CFR transcoding output |
| [teams-webhook-image-request-flood.md](references/teams-webhook-image-request-flood.md) | Webhook `<img>` tag flood → outbound request amplification |
| [dos-rate-limit-pagination-ses-abuse.md](references/dos-rate-limit-pagination-ses-abuse.md) | Unbounded pagination + AWS SES bounce-rate abuse |

### Blockchain & CI/CD DoS

| Reference | Covers |
|-----------|--------|
| [evm-modexp-precompile-computational-dos.md](references/evm-modexp-precompile-computational-dos.md) | EVM modexp precompile gas/compute mismatch → node stall |
| [github-actions-dos-commit-shorthash-collision.md](references/github-actions-dos-commit-shorthash-collision.md) | Git shorthash collision → CI/CD pipeline 404 global outage |

### Multi-Technique Collections

| Reference | Covers |
|-----------|--------|
| [dos-techniques-graphql-range-nginx-otp-wordpress.md](references/dos-techniques-graphql-range-nginx-otp-wordpress.md) | GraphQL circular introspection, HTTP Range amplification, nginx mp4 crash, OTP flooding, WordPress repair |
| [application-layer-dos-parser-pagination-protocol.md](references/application-layer-dos-parser-pagination-protocol.md) | Markdown parser exhaustion, uncapped pagination DB drain, MQTT integer overflow |

### Standards & Specifications

| Reference | Covers |
|-----------|--------|
| [rfc9110-http-semantics.md](references/rfc9110-http-semantics.md) | HTTP Semantics — request processing, resource limits |
| [rfc9112-http11.md](references/rfc9112-http11.md) | HTTP/1.1 — connection management, chunked encoding (slowloris, chunked abuse) |

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
