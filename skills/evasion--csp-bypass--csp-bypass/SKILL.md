---
name: csp-bypass
description: "Bypass CSP for JS execution despite strict script-src. Covers JSONP injection, AngularJS/Vue/jQuery/Polymer gadgets, nonce theft, MathML namespace leak, CDN proxy abuse, CRLF response splitting, SourceMappingURL, formaction bypass."
tags: [worker]
---

# CSP Bypass

> **Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed.**

CSP bypass techniques for turning HTML or JS injection into full script execution when strict CSP blocks inline or external scripts. Even with hardened `script-src`, misconfigs in whitelisted domains, directive construction, framework gadgets, browser quirks create exploitable paths.

## Reconnaissance & Detection

- Capture `Content-Security-Policy` and `Content-Security-Policy-Report-Only` headers (`Report-Only` does not block — still exploitable as test target)
- Check for CSP in `<meta http-equiv="Content-Security-Policy">` tags in `<head>` (injectable; cannot set `frame-ancestors`)
- Parse `script-src` (or `default-src` if absent); list whitelisted domains, nonces, hashes, keywords (`'unsafe-inline'`, `'unsafe-eval'`, `'strict-dynamic'`)
- Use **cspbypass.com** — paste full CSP to auto-match known JSONP and gadget endpoints from renniepak dataset
- Use **CSP Evaluator** (`csp-evaluator.withgoogle.com`) to flag structural weaknesses
- Look for user-controlled params reflected in `report-uri` directive values — semicolon injection surface
- Check whether `object-src` is present; absence defaults to `*` (allows `<object>`/`<embed>` from any origin)
- Verify if nonces are static/predictable or `element.nonce` readable from inline scripts

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| `script-src` whitelists `*.google.com`, `*.googleapis.com`, analytics/CAPTCHA domains | JSONP endpoint injection on whitelisted domain | [jsonp-csp-bypass-whitelisted-domains.md](references/jsonp-csp-bypass-whitelisted-domains.md) |
| Whitelisted domain hosts AngularJS; `ng-app` or `ng-csp` present; analytics script loads Angular | AngularJS script gadget via whitelisted carrier | [angularjs-csp-bypass-script-gadgets.md](references/angularjs-csp-bypass-script-gadgets.md) |
| Whitelisted CDN hosts Vue.js v2, jQuery+Bootstrap, MathJax, or Polymer components | Framework-specific script gadget (Vue/jQuery/Polymer) | [framework-script-gadget-csp-bypass.md](references/framework-script-gadget-csp-bypass.md) |
| `script-src` contains wildcard subdomain (`*.vendor.com`) for analytics/ads | Wildcard subdomain + unvalidated postMessage origin | [wildcard-subdomain-postmessage-csp-bypass.md](references/wildcard-subdomain-postmessage-csp-bypass.md) |
| `object-src` directive missing from CSP (defaults to `*`) | Missing object-src + postMessage eval delivery | [missing-object-src-postmessage-csp-bypass.md](references/missing-object-src-postmessage-csp-bypass.md) |
| User-controlled parameter reflected verbatim into `report-uri` CSP directive | CSP policy injection via directive override (Chrome + Edge) | [csp-policy-injection-directive-override.md](references/csp-policy-injection-directive-override.md) |
| CSP delivered via `<meta http-equiv>` tag; parameter reflected into meta `content` attribute | Meta tag attribute breakout + CSP meta override | [meta-tag-attribute-injection-csp-override.md](references/meta-tag-attribute-injection-csp-override.md) |
| `script-src 'nonce-...'` without `strict-dynamic`; nonce readable from `element.nonce` | DOM-based nonce theft + String.fromCharCode encoding | [csp-nonce-bypass-techniques.md](references/csp-nonce-bypass-techniques.md) |
| HTML injection before `<script nonce>` elements + CSS injection channel available | MathML namespace nonce leak via CSS attr() selectors | [csp-nonce-bypass-techniques.md](references/csp-nonce-bypass-techniques.md) |
| HTML injection point exists; page contains framed or frameable cross-domain iframes | Dangling iframe about:blank origin transfer + window.name exfil | [dangling-iframe-about-blank-csp-bypass.md](references/dangling-iframe-about-blank-csp-bypass.md) |
| CRLF injection in response headers + `script-src 'self'` | Nested response splitting as same-origin script gadget | [crlf-nested-response-splitting-csp-bypass.md](references/crlf-nested-response-splitting-csp-bypass.md) |
| Image CDN endpoints (`/_next/image`, `/.netlify/images`, `/_gatsby/image`) on whitelisted domain | CDN image proxy URL parser confusion → serves attacker JS | [cdn-image-proxy-csp-bypass.md](references/cdn-image-proxy-csp-bypass.md) |
| `connect-src` whitelists observability domains (New Relic `nr-data.net`, Sentry, Datadog) | Redirect fetch to attacker-controlled ingest account | [third-party-service-data-exfiltration.md](references/third-party-service-data-exfiltration.md) |
| OIDC/OAuth `form_post` response mode; `state` or error parameter reflected into form | formaction injection to steal auth tokens without JS | [oidc-form-post-formaction-csp-bypass.md](references/oidc-form-post-formaction-csp-bypass.md) |
| postMessage listener without origin validation; CDN region controllable via postMessage | postMessage CORS redirect from CSP-whitelisted CDN | [postmessage-cors-redirect-csp-bypass.md](references/postmessage-cors-redirect-csp-bypass.md) |
| JSONP on whitelisted domain + DOM clobbering surface (forms/inputs with attacker-controlled `id`) | JSONP + DOM clobbering + SOME for wormable XSS chain | [jsonp-dom-clobbering-some-wormable-xss.md](references/jsonp-dom-clobbering-some-wormable-xss.md) |
| JS injection possible; CSP blocks all outbound `fetch`/XHR/image requests | SourceMappingURL invisible covert C2 channel | [sourcemappingurl-csp-bypass-anti-debug.md](references/sourcemappingurl-csp-bypass-anti-debug.md) |
| CSP filters script characters (curly braces, brackets, whitespace); eval() allowed | String.fromCharCode() payload encoding + DNS exfiltration | [eval-fromcharcode-csp-bypass-dns-exfiltration.md](references/eval-fromcharcode-csp-bypass-dns-exfiltration.md) |
| Target runs legacy Microsoft Edge (pre-Chromium); CSP deployed via meta tag | Edge XSS filter destroys CSP meta tag (CVE-2017-0135) | [csp-bypass-edge-xss-filter-cve-2017-0135.md](references/csp-bypass-edge-xss-filter-cve-2017-0135.md) |
| Multiple stacked defenses: WAF + JSON encoding + CSP + XSS auditor | Multi-layer defense bypass chain (null-byte + Flash + tab) | [multi-layer-csp-waf-auditor-bypass-chain.md](references/multi-layer-csp-waf-auditor-bypass-chain.md) |
| Known whitelisted domain; need comprehensive gadget match | Full JSONP/Angular/CDN/library gadget reference catalog | [csp-bypass-gadget-reference-catalog.md](references/csp-bypass-gadget-reference-catalog.md) |

## Methodology

1. **Extract and parse CSP**: Capture headers and meta tags; identify `script-src`, `object-src`, `connect-src`, `report-uri` directive values; note keywords and whitelisted domains
2. **Check trivial bypasses first**: `'unsafe-inline'` present → inline scripts execute; `data:` in `script-src` → `<script src="data:,alert(1)">"`; `object-src` missing → `<object data="...">` injection
3. **Match whitelisted domains to gadgets**: Run CSP through cspbypass.com; cross-reference [csp-bypass-gadget-reference-catalog.md](references/csp-bypass-gadget-reference-catalog.md); prioritize JSONP (widest coverage) then AngularJS gadgets
4. **Test policy structure**: Check if `report-uri` reflects params (inject `;script-src-elem *`); check if CSP in `<meta>` tag (inject override tag); check for CRLF injection on same origin
5. **Exploit nonce or directive weaknesses**: If nonce-based CSP, test DOM-based nonce theft (`element.nonce`) and MathML namespace leak; if `strict-dynamic` absent, check nonce + allowlist bypass via Angular carriers
6. **Demonstrate impact**: Progress from `alert(document.domain)` → cookie exfiltration → authenticated action (CSRF token extraction + email change) to prove P2/P1 severity
7. **Document PoC**: Record full CSP header, browser version, injection payload, bypass technique used, JS executed in victim context

> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. With target-specific knowledge — architecture, framework, observed behaviour, prior findings — re-prioritise, skip irrelevant steps, modify techniques. If documented techniques yield no results, step back and reason: target's tech stack, observed unusual behaviours, untested attack variations for this vuln class. Generate and test those hypotheses before concluding.

## Technique Reference Index

### Policy Structure Exploits
| Reference | Covers |
|-----------|--------|
| [csp-policy-injection-directive-override.md](references/csp-policy-injection-directive-override.md) | Injecting directives via reflected report-uri parameter |
| [meta-tag-attribute-injection-csp-override.md](references/meta-tag-attribute-injection-csp-override.md) | Breaking out of meta tag attributes to override CSP |
| [csp-bypass-techniques-overview.md](references/csp-bypass-techniques-overview.md) | Multi-technique overview: dangling markup, nonce, frame-ancestors |

### Nonce Bypass
| Reference | Covers |
|-----------|--------|
| [csp-nonce-bypass-techniques.md](references/csp-nonce-bypass-techniques.md) | DOM nonce theft and MathML namespace CSS exfiltration |

### JSONP and Whitelisted Domain Exploits
| Reference | Covers |
|-----------|--------|
| [jsonp-csp-bypass-whitelisted-domains.md](references/jsonp-csp-bypass-whitelisted-domains.md) | JSONP callback injection + slash property chain |
| [jsonp-dom-clobbering-some-wormable-xss.md](references/jsonp-dom-clobbering-some-wormable-xss.md) | JSONP + DOM clobbering + SOME for wormable XSS |
| [cdn-image-proxy-csp-bypass.md](references/cdn-image-proxy-csp-bypass.md) | CDN image endpoints serving attacker JS with trusted origin |
| [wildcard-subdomain-postmessage-csp-bypass.md](references/wildcard-subdomain-postmessage-csp-bypass.md) | Wildcard subdomain + unvalidated postMessage origin |
| [csp-bypass-gadget-reference-catalog.md](references/csp-bypass-gadget-reference-catalog.md) | 200+ JSONP/Angular/CDN/library gadget catalog |

### Framework Script Gadgets
| Reference | Covers |
|-----------|--------|
| [angularjs-csp-bypass-script-gadgets.md](references/angularjs-csp-bypass-script-gadgets.md) | AngularJS ng-focus/orderBy/constructor chains; nonce extraction |
| [framework-script-gadget-csp-bypass.md](references/framework-script-gadget-csp-bypass.md) | Vue.js slot-scope, jQuery srcdoc iframe, Polymer dom-module |

### Missing Directive Exploits
| Reference | Covers |
|-----------|--------|
| [missing-object-src-postmessage-csp-bypass.md](references/missing-object-src-postmessage-csp-bypass.md) | Missing object-src + postMessage eval payload delivery |

### HTML-Level and Browser Bypasses
| Reference | Covers |
|-----------|--------|
| [dangling-iframe-about-blank-csp-bypass.md](references/dangling-iframe-about-blank-csp-bypass.md) | about:blank iframe origin transfer + window.name exfil |
| [oidc-form-post-formaction-csp-bypass.md](references/oidc-form-post-formaction-csp-bypass.md) | formaction injection on OIDC form_post; no JavaScript needed |
| [csp-bypass-edge-xss-filter-cve-2017-0135.md](references/csp-bypass-edge-xss-filter-cve-2017-0135.md) | Edge XSS filter destroys CSP meta tag (CVE-2017-0135) |

### Covert Channels and Exfiltration
| Reference | Covers |
|-----------|--------|
| [sourcemappingurl-csp-bypass-anti-debug.md](references/sourcemappingurl-csp-bypass-anti-debug.md) | SourceMappingURL as invisible CSP-bypassing C2 channel |
| [third-party-service-data-exfiltration.md](references/third-party-service-data-exfiltration.md) | Data exfil via CSP-allowed New Relic / Sentry ingestion |
| [eval-fromcharcode-csp-bypass-dns-exfiltration.md](references/eval-fromcharcode-csp-bypass-dns-exfiltration.md) | eval + String.fromCharCode encoding + DNS exfiltration |

### Protocol-Level Bypasses
| Reference | Covers |
|-----------|--------|
| [crlf-nested-response-splitting-csp-bypass.md](references/crlf-nested-response-splitting-csp-bypass.md) | CRLF nested response splitting as script-src 'self' gadget |
| [postmessage-cors-redirect-csp-bypass.md](references/postmessage-cors-redirect-csp-bypass.md) | postMessage triggering CORS redirect from whitelisted CDN |
| [multi-layer-csp-waf-auditor-bypass-chain.md](references/multi-layer-csp-waf-auditor-bypass-chain.md) | Chaining null-byte/semicolon/Flash bypasses past stacked defenses |

### Standards & Specifications

| Reference | Covers |
|-----------|--------|
| [rfc3986-uri-syntax.md](references/rfc3986-uri-syntax.md) | URI Generic Syntax — scheme handling, source-list matching, URI normalization |

## Cross-References

- [`poc-testing`](../poc-testing/SKILL.md) — host importable JS for `script-src 'unsafe-inline'` bypass, JSONP gadget, nonce-stealing page.

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
