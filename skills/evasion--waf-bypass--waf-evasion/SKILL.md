---
name: waf-evasion
description: "Bypass Web Application Firewalls, rate limiters, IP blocks, IPS during authorized pentests. Loaded by ALL specialist agents as mandatory escalation methodology."
tags: [worker]
---

# WAF Evasion & Security Control Bypass

> Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed.

Web Application Firewalls (WAFs) intercept and inspect HTTP traffic against signature rulesets. WAF block confirms WAF detected your specific payload format — does NOT confirm underlying app secure. Successful WAF bypass enables exploitation of vulns WAF was protecting, often turning "blocked" finding into confirmed P1-P3 vuln.

## Reconnaissance & Detection

### Identifying WAF Presence

| Signal | WAF Vendor | Notes |
|--------|-----------|-------|
| `cf-ray` header, `__cfduid`/`__cf_bm` cookies, Cloudflare error page | Cloudflare | Most common; free/pro/business/enterprise tiers have different limits |
| `x-amzn-RequestId`, AWS-formatted 403 page | AWS WAF | Default body inspection limit 8KB — body padding highly effective |
| `AkamaiGHost` header, Akamai reference ID in error | Akamai | Chunked TE and Content-Type manipulation effective |
| `incap_ses_*` cookies, `visid_incap_*`, `_Incapsula_Resource` | Imperva/Incapsula | HPP and double URL encoding effective |
| `TS` cookies, `BigIP` Server header | F5 BIG-IP ASM | Chunked TE, method override, charset tricks |
| `x-sucuri-id` header, Sucuri error page | Sucuri | Case randomization often sufficient |
| `FORTIWAFSID` cookie | Fortinet FortiWeb | Content-Type manipulation, HPP |
| `barra_counter_session` cookie | Barracuda | Double encoding, null bytes |
| `x-ms-*` headers, Azure error format | Azure WAF | Body padding >128KB |
| `X-Powered-By: ModSecurity`, `Mod_Security` in error, OWASP CRS patterns | ModSecurity | Paranoia-level-specific bypasses |
| `x-cdn: Served by Edgecast` or Verizon error | Edgecast/Verizon | Limited ruleset — encoding usually works |

### Identifying WAF Behavior

- **Threshold detection**: Send 5 normal requests, then 1 with basic payload (`' OR 1=1--`). Compare response codes, body size, headers, timing
- **Rule granularity**: Test individual payload components (`'`, `OR`, `SELECT`) to identify which keyword triggers block
- **Inspection scope**: Test if WAF inspects query params, body, headers, cookies, path components independently — some WAFs only inspect certain locations

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| Path segment reflected into URL / file path (CSPT, traversal, LFI, SSRF) | **Try first**: `%2f%2e%09%2e%5c` — tab between dots fools WAF depth calc; parsers normalise to `../` | [waf-evasion-overview.md § Priority Payload](references/waf-evasion-overview.md) |
| POST/PUT/PATCH blocked with 403 | Body padding (front-load garbage parameter to exceed inspection buffer) | [waf-evasion-overview.md § Tier 1](references/waf-evasion-overview.md) |
| Specific keyword blocked (SELECT, UNION, script) | Case randomization + comment insertion to break keyword signatures | [waf-evasion-overview.md § Tier 3](references/waf-evasion-overview.md) |
| Payload with special chars blocked (' " < >) | Double/triple URL encoding, Unicode normalization, hex encoding | [waf-evasion-overview.md § Tier 2](references/waf-evasion-overview.md) |
| JSON body blocked but form-encoded not (or reverse) | Content-Type swap between JSON, form-encoded, multipart, XML | [waf-evasion-overview.md § Tier 4](references/waf-evasion-overview.md) |
| WAF blocks POST but not GET (or vice versa) | HTTP method override via X-HTTP-Method-Override header or _method param | [waf-evasion-overview.md § Tier 5](references/waf-evasion-overview.md) |
| All encoding variants still blocked | Chunked Transfer-Encoding to split payload across chunks | [waf-evasion-overview.md § Tier 6](references/waf-evasion-overview.md) |
| Single parameter injection blocked | HTTP Parameter Pollution — duplicate param with benign first, payload second | [waf-evasion-overview.md § Tier 7](references/waf-evasion-overview.md) |
| IP or geo-based blocking (429, different response by origin) | X-Forwarded-For / X-Real-IP / True-Client-IP header spoofing | [waf-evasion-overview.md § Tier 8](references/waf-evasion-overview.md) |
| All HTTP/1.1 bypasses fail | HTTP/2 pseudo-headers, H2C smuggling, protocol downgrade | [waf-evasion-overview.md § Tier 9](references/waf-evasion-overview.md) |
| Known WAF vendor identified | Vendor-specific bypass chain | [vendor-specific-bypasses.md](references/vendor-specific-bypasses.md) |
| Rate limiting (429 Too Many Requests) | Path case variation, cache busters, header rotation, timing jitter | [waf-evasion-overview.md § Rate Limits](references/waf-evasion-overview.md) |
| WAF blocks in URL path but not query string | Move payload from path to query param or vice versa | [waf-evasion-overview.md § Tier 2](references/waf-evasion-overview.md) |
| WAF blocks in body but not headers | Inject via custom header if app reads headers (e.g., X-Custom-Input) | [waf-evasion-overview.md § Tier 4](references/waf-evasion-overview.md) |
| All tiers exhausted — still blocked | Return BLOCKED_BY_WAF verdict with full attempt log | This SKILL.md § Reporting |

### Advanced Bypass — Network / Stealth / GraphQL

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| Same request via headless / curl / Python blocked; via real Chrome succeeds; identical headers | TLS JA3/JA4/JA4+ fingerprint mismatch — `ccurl-impersonate`, `noble-tls`, `hrequests` | [tls-ja3-ja4-fingerprint-evasion.md](references/tls-ja3-ja4-fingerprint-evasion.md) |
| WAF rules per-SNI, backend routes per-Host (CDN + virtual hosts on shared cert) | SNI/Host split via `ccurl --connect-to <host>:<port>:<spoof_host>:<spoof_port>` | [sni-spoofing-host-bypass.md](references/sni-spoofing-host-bypass.md) |
| Origin IP discoverable; Cloudflare in front | `ccurl --resolve target:443:<origin-ip>` direct to origin, bypass CDN entirely | [sni-spoofing-host-bypass.md](references/sni-spoofing-host-bypass.md) |
| Form / API requires Turnstile / reCAPTCHA / hCaptcha token | Token replay (most common), cf_clearance scraper, sitekey-on-attacker-domain | [captcha-cloudflare-turnstile-bypass.md](references/captcha-cloudflare-turnstile-bypass.md) |
| DataDome / PerimeterX / Akamai BotMan (`_abck`, `_dd_b`, `_pxff_*` cookies) | Headless stealth (`puppeteer-extra-plugin-stealth`, `undetected-chromedriver`) + behavior simulation + honeypot avoidance | [headless-stealth-honeypot-avoidance.md](references/headless-stealth-honeypot-avoidance.md) |
| GraphQL endpoint (`/graphql`); WAF blocks specific operations / payloads | Alias spam, operation rename, batched ops, APQ hash submission, variable substitution, fragment splitting | [graphql-waf-bypass.md](references/graphql-waf-bypass.md) |

## Methodology

1. **Detect WAF presence**: Compare responses for normal vs. payload-carrying requests. Identify vendor from response headers, cookies, error pages using Reconnaissance table above. Record WAF vendor and detection signal.
2. **Map inspection scope**: Test which request components inspected (path, query, body, headers, cookies). Send known-bad payload in each location independently. Record which locations trigger blocks.
3. **For path-based bugs (CSPT, traversal, LFI, SSRF) — try `%2f%2e%09%2e%5c` first**: Highest-yield single payload against WAFs. Tab byte between dots prevents WAF from recognising traversal sequence; normalising parsers collapse to `../`. Try before tier ladder. See [Priority Payload section](references/waf-evasion-overview.md).
5. **Apply Tier 1 (Body Padding)**: For POST/PUT/PATCH, generate padding with `generate-padding.py` and prepend as first body parameter. Start at 256KB, escalate to 512KB → 1MB → 2MB. Bypasses most cloud WAFs and should ALWAYS be attempted first. See detailed instructions in [waf-evasion-overview.md § Tier 1](references/waf-evasion-overview.md).
6. **Escalate through tiers as fits**: Default progression Tier 2 (encoding) → Tier 3 (case/comments) → Tier 4 (Content-Type) → Tier 5 (method override) → Tier 6 (chunked TE) → Tier 7 (HPP) → Tier 8 (headers) → Tier 9 (protocol). Each tier catches different WAF configurations. Order is sensible default — if you have evidence WAF is, e.g., header-based or Content-Type sensitive, jump straight to that tier. Tiers are coverage guide, not enforced sequence.
7. **Apply vendor-specific bypass**: If WAF vendor identified in step 1, apply targeted bypass chain from [vendor-specific-bypasses.md](references/vendor-specific-bypasses.md) in parallel with generic tier progression.
8. **Combine techniques**: If individual tiers produce partial bypass (response changes but still blocked), combine techniques. Common winning combinations:
   - Body padding + double URL encoding
   - Chunked TE + case randomization
   - Content-Type swap + comment insertion
   - HPP + Unicode normalization
9. **Document and report**: If bypass succeeds, document working technique and proceed with exploitation. If ALL tiers exhausted, issue `BLOCKED_BY_WAF` verdict (see Reporting section below) — do NOT issue "DENIED" or "not exploitable."
> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. If you have target-specific knowledge — vendor identified, observed inspection scope, prior bypass that worked here, narrow ruleset — reorder, skip, or modify tiers accordingly. Hard rule is verdict (BLOCKED ≠ SECURE), not path you took to test it.

## Critical Constraint: BLOCKED ≠ SECURE

**Verdicts you MUST NOT issue after WAF blocks:**
- "DENIED — target is secure" (you tested WAF, not application)
- "Not exploitable" (WAF prevented your test, not application)
- "Confirmed not vulnerable" (WAF may mask vulnerable backend)

**ONLY acceptable verdict after WAF blocks:** `BLOCKED_BY_WAF`

## Reporting BLOCKED_BY_WAF

When all evasion tiers exhausted, return this structured output to director:

```
## WAF Evasion Attempts

WAF Vendor: [Cloudflare / AWS WAF / ModSecurity / Unknown]
Detection Signal: [cf-ray header / x-amzn-RequestId / etc.]
Inspection Scope: [body / query / path / headers / cookies]

| # | Tier | Technique | Payload Summary | Response | Result |
|---|------|-----------|-----------------|----------|--------|
| 1 | T1 | Body padding 256KB | JSON prefix + SQLi | 200 | BYPASS |
| 2 | T1 | Body padding 512KB | JSON prefix + SQLi | 403 | Blocked |
| ... | | | | | |

Verdict: BLOCKED_BY_WAF
Recommendation: [Re-dispatch with Opus / Try alternative attack vector / Manual follow-up]
Inconsistencies: [Any responses suggesting backend IS vulnerable behind WAF]
```

## Technique Reference Index

### Core Technique Guides

| Reference | Covers |
|-----------|--------|
| [waf-evasion-overview.md](references/waf-evasion-overview.md) | Complete evasion techniques across all 9 tiers with payload examples |
| [vendor-specific-bypasses.md](references/vendor-specific-bypasses.md) | Per-vendor WAF bypass chains for Cloudflare, AWS, Akamai, Imperva, F5, ModSecurity, Azure, others |

### Advanced Bypass — Network / Stealth / GraphQL

| Reference | Covers |
|-----------|--------|
| [tls-ja3-ja4-fingerprint-evasion.md](references/tls-ja3-ja4-fingerprint-evasion.md) | JA3/JA4/JA4+ fingerprinting, `ccurl-impersonate`, `noble-tls`, `hrequests`, JA4 vs JA3 in 2024–2026, HTTP/2 SETTINGS fingerprinting |
| [sni-spoofing-host-bypass.md](references/sni-spoofing-host-bypass.md) | `ccurl --connect-to` SNI/Host split, per-SNI WAF + per-Host backend routing, origin IP bypass via `--resolve`, internal hostname reachability |
| [captcha-cloudflare-turnstile-bypass.md](references/captcha-cloudflare-turnstile-bypass.md) | Turnstile / reCAPTCHA / hCaptcha — token replay, cf_clearance scrapers, sitekey-grafting, solver-service policy notes |
| [headless-stealth-honeypot-avoidance.md](references/headless-stealth-honeypot-avoidance.md) | `puppeteer-extra-plugin-stealth`, `playwright-extra`, `undetected-chromedriver`, behavior simulation (mouse jitter / typing cadence), honeypot field filtering |
| [graphql-waf-bypass.md](references/graphql-waf-bypass.md) | Alias spam, operation-name spoof, batched operations, APQ hash confusion, variable substitution, fragment splitting, GET/`application/graphql` method swap |

### Tooling

| Reference | Covers |
|-----------|--------|
| [generate-padding.py](references/Files/generate-padding.py) | Script to generate body padding payloads of configurable size and format |

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
