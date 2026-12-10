---
name: cross-site-leaks
description: "Test XS-Leaks — browser side-channels infer cross-origin state, deanonymize users, detect login, enum accounts. Covers error oracles, frame counting, timing, cache probing, CSP violation leaks, XS-Search. Use on state-dependent endpoints."
tags: [worker]
---

# Cross-Site Leaks (XS-Leaks)

Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..

XS-Leaks exploit observable browser behavior differences to infer cross-origin app state without directly reading responses. Attacker page creates binary oracle — measurable signal changing based on whether condition is true on target origin — and iterates over candidate values (user IDs, emails, search terms) to extract private data. Successful exploitation enables user deanonymization, login state detection, private data enumeration, and sometimes ATO.

## Reconnaissance & Detection

- **Identify state-dependent endpoints**: GET-based endpoints (search, login, OAuth callbacks, shared resources) whose behavior differs based on auth user state, identity, or account attributes.
- **Map observable differences**: Compare responses across user states for: HTTP status codes, Content-Type headers, X-Frame-Options headers, response body size, redirect targets, iframe count, JavaScript output.
- **Check cross-origin embedding**: Determine which endpoints loadable via `<script>`, `<img>`, `<iframe>`, `window.open()`, or `fetch()` with `no-cors`. Note CORS headers, CSP `frame-ancestors`, X-Frame-Options.
- **Fingerprint cookie SameSite policy**: XS-Leaks requiring auth requests only work if cookies `SameSite=None` or `SameSite=Lax` (and request is top-level navigation). Check via DevTools → Application → Cookies.
- **Check COOP header**: `Cross-Origin-Opener-Policy: same-origin` breaks `window.open()` references — frame-counting and popup attacks require absence.
- **Check iFrame-resizer**: If target uses `iframe-resizer` library without restricting `postMessage` origins, page dimensions broadcast to all origins.
- **Browser targeting**: Some oracles browser-specific (WebKit/iOS CSP documentURI, Chrome baseURI, Chrome cache CORS, Chromium CSP form-action enforcement). Confirm victim browser before building exploit.

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| AJAX endpoint returns structurally different response (e.g. magic prefix) based on user identity; CORS blocks XHR but script tag loads succeed | Script tag response format oracle — onload/onerror distinguishes response format | [script-tag-response-format-identity-oracle.md](references/script-tag-response-format-identity-oracle.md) |
| Login endpoint redirects only when email/parameter matches logged-in account | Conditional redirect img tag oracle | [conditional-redirect-email-oracle-img-events.md](references/conditional-redirect-email-oracle-img-events.md) |
| Shared resource returns 200 for owner, 403/404 for non-owner; cookies are SameSite=Lax or None | Image tag HTTP status code oracle | [img-status-code-ownership-inference-oracle.md](references/img-status-code-ownership-inference-oracle.md) |
| Target page renders iframes whose count varies by search results or app state; COOP not set | Cross-origin iframe count oracle (static, popup redirect, temporal pattern) | [iframe-count-xs-leak-oracle.md](references/iframe-count-xs-leak-oracle.md) |
| Target application uses iFrame-resizer library without postMessage origin restrictions | iFrame-resizer page-size XS-Search oracle | [iframe-resizer-postmessage-xs-search-oracle.md](references/iframe-resizer-postmessage-xs-search-oracle.md) |
| Application conditionally loads state-dependent resources (images, stylesheets) that land in browser cache | Browser cache oracle — img onload/onerror probes cache hit | [browser-cache-xs-search-oracle.md](references/browser-cache-xs-search-oracle.md) |
| Search/export endpoint has no CSRF protection; accepts repeated column/field parameters | CSV export response inflation timing oracle | [xs-search-csv-export-timing-oracle.md](references/xs-search-csv-export-timing-oracle.md) |
| Search endpoint changes URL structure (e.g. adds `f=tweets`) when results exist vs do not | URL parameter change oracle via window reference polling | [xs-search-url-parameter-change-oracle.md](references/xs-search-url-parameter-change-oracle.md) |
| Sub-millisecond timing differences exist on auth or data endpoints; network jitter makes standard timing unreliable | Single-packet timing attack — synchronize requests to eliminate jitter | [web-timing-attacks-single-packet.md](references/web-timing-attacks-single-packet.md) |
| Target runs on HTTP/1 (not HTTP/2); response time varies by auth state | HTTP/1 connection pool saturation timing side-channel | [xs-leak-http-connection-pool-timing.md](references/xs-leak-http-connection-pool-timing.md) |
| Target API endpoint sets `Access-Control-Allow-Origin: *` without `Vary: Cookie`; authenticated responses cached | Cache CORS wildcard bypass — credentialless fetch reads cached authenticated response | [chrome-cache-cors-wildcard-auth-bypass.md](references/chrome-cache-cors-wildcard-auth-bypass.md) |
| Target uses OAuth/SSO with cross-origin redirect carrying tokens in URL; victim uses Safari or any iOS browser | WebKit CSP documentURI redirect URI leak → OAuth ATO | [webkit-csp-violation-redirect-uri-leak.md](references/webkit-csp-violation-redirect-uri-leak.md) |
| Shared resource endpoint returns download (200) for authorized users, redirect (302) for unauthorized; Chromium browser | CSP form-action redirect detection oracle; SameSite=Lax bypass via form submission | [csp-form-action-redirect-state-oracle.md](references/csp-form-action-redirect-state-oracle.md) |
| Target page is frameable, contains an iframe, and embeds sensitive data in its URL query string; Chrome browser | Chrome about:blank baseURI URL leakage (fixed Chrome 105) | [chrome-baseuri-about-blank-url-leak.md](references/chrome-baseuri-about-blank-url-leak.md) |
| Cross-origin image with transparent background embedded on target page; high-precision timing available | Canvas drawImage pixel transparency timing side-channel (CVE-2020-16012) | [canvas-drawimage-timing-xsleak-pixel-transparency-cve-2020-16012.md](references/canvas-drawimage-timing-xsleak-pixel-transparency-cve-2020-16012.md) |
| Target search page reflects search terms into `<script>` context; Chrome XSS Auditor active (pre-Chrome 78) | XSS Auditor window.length oracle — auditor suppresses page load on match | [xs-search-xss-auditor-window-length-oracle.md](references/xs-search-xss-auditor-window-length-oracle.md) |
| Need XS-Leak taxonomy, CORB oracles, XFO oracles, prototype manipulation, subdomain enumeration | Full XS-Leaks overview and technique reference | [cross-site-leaks.md](references/cross-site-leaks.md) |

## Methodology

1. **Identify candidate endpoints** — Find GET-based endpoints whose behavior differs per user: search results, login flows, shared resources, OAuth callbacks, plugin scripts, tracking endpoints.
2. **Assess cross-origin loadability** — Try loading endpoint via `<script>`, `<img>`, `<iframe>`, `window.open()`. Check for blocking headers (COOP, X-Frame-Options, CSP frame-ancestors). Document which embedding methods succeed.
3. **Pick oracle type from Decision Tree** — Match observable difference (status code, frame count, page size, timing, cached resource, URL change, redirect behavior) to appropriate technique.
4. **Build binary oracle** — Construct minimal PoC page sending cross-origin request and observing signal: `onload`/`onerror`, `window.frames.length`, `performance.now()`, CSP violation events, or postMessage. Confirm oracle reliably distinguishes two states.
5. **Design boolean queries** — Craft requests true for one state and false for another. For XS-Search: use operators (AND/OR/substring) to binary-search character by character. For identity oracles: iterate candidate list.
6. **Enumerate and extract** — Run oracle against full candidate space. Parallelize where throughput allows (HTTP/2, multiple script tags, popup location redirect). Aim for minimum requests to extract target data.
7. **Demonstrate impact** — Prove exploitation: show deanonymized identity, extracted data, or stolen token. Chain with other vulns where applicable (leaked ID → IDOR, leaked OAuth code → ATO). Document CONFIRM → EXPLOIT → POC.

> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. With target-specific knowledge — architecture, framework, observed behaviour, prior findings — re-prioritise, skip irrelevant steps, modify techniques. If documented techniques yield no results, step back and reason: target's tech stack, observed unusual behaviours, untested attack variations for this vuln class. Generate and test those hypotheses before concluding.

## Technique Reference Index

### Oracle Overview and Taxonomy

| Reference | Covers |
|-----------|--------|
| [cross-site-leaks.md](references/cross-site-leaks.md) | XS-Leak taxonomy: CORB, XFO, prototype manipulation, subdomain enumeration, oracle types, mitigations |

### Error-Based Oracles (onload / onerror)

| Reference | Covers |
|-----------|--------|
| [script-tag-response-format-identity-oracle.md](references/script-tag-response-format-identity-oracle.md) | Script tag onload/onerror distinguishes response format (magic prefix) — high-throughput UID oracle |
| [conditional-redirect-email-oracle-img-events.md](references/conditional-redirect-email-oracle-img-events.md) | Img tag detects conditional redirect on email/parameter match — email enumeration at scale |
| [img-status-code-ownership-inference-oracle.md](references/img-status-code-ownership-inference-oracle.md) | Img onload/onerror distinguishes 200 vs 403/404 — resource ownership inference |
| [browser-cache-xs-search-oracle.md](references/browser-cache-xs-search-oracle.md) | Cache hit/miss detection via img onload/onerror — XS-Search on conditionally cached resources |

### Frame-Based Oracles

| Reference | Covers |
|-----------|--------|
| [iframe-count-xs-leak-oracle.md](references/iframe-count-xs-leak-oracle.md) | window.frames.length oracle: static count, popup redirect, temporal pattern analysis |
| [iframe-resizer-postmessage-xs-search-oracle.md](references/iframe-resizer-postmessage-xs-search-oracle.md) | iFrame-resizer page-dimension broadcast — XS-Search character enumeration via page height |

### Timing-Based Oracles

| Reference | Covers |
|-----------|--------|
| [web-timing-attacks-single-packet.md](references/web-timing-attacks-single-packet.md) | Single-packet technique for sub-ms timing oracles; username enum, config discovery, route probing |
| [xs-leak-http-connection-pool-timing.md](references/xs-leak-http-connection-pool-timing.md) | HTTP/1 connection pool saturation — 5+1 probe pattern for auth state timing |
| [xs-search-csv-export-timing-oracle.md](references/xs-search-csv-export-timing-oracle.md) | CSRF-unprotected CSV export + column duplication response inflation timing oracle |

### Redirect and URL-Based Oracles

| Reference | Covers |
|-----------|--------|
| [xs-search-url-parameter-change-oracle.md](references/xs-search-url-parameter-change-oracle.md) | Search endpoint URL parameter change as oracle — window reference polling |
| [webkit-csp-violation-redirect-uri-leak.md](references/webkit-csp-violation-redirect-uri-leak.md) | WebKit CSP documentURI leaks OAuth redirect URL — CVE-2021-30682/30888, iOS ATO |
| [csp-form-action-redirect-state-oracle.md](references/csp-form-action-redirect-state-oracle.md) | CSP form-action redirect detection in Chromium — SameSite=Lax bypass, bit-vector deanonymization |

### Cache and Browser-Bug Oracles

| Reference | Covers |
|-----------|--------|
| [chrome-cache-cors-wildcard-auth-bypass.md](references/chrome-cache-cors-wildcard-auth-bypass.md) | Wildcard CORS + missing Vary: Cookie — unauthenticated read of cached authenticated response |
| [chrome-baseuri-about-blank-url-leak.md](references/chrome-baseuri-about-blank-url-leak.md) | Chrome about:blank baseURI leaks parent URL incl. OAuth tokens (fixed Chrome 105) |

### Pixel and Rendering Side-Channels

| Reference | Covers |
|-----------|--------|
| [canvas-drawimage-timing-xsleak-pixel-transparency-cve-2020-16012.md](references/canvas-drawimage-timing-xsleak-pixel-transparency-cve-2020-16012.md) | Canvas drawImage Skia timing difference — pixel transparency oracle (CVE-2020-16012) |
| [xs-search-xss-auditor-window-length-oracle.md](references/xs-search-xss-auditor-window-length-oracle.md) | XSS Auditor page suppression → window.length oracle for private content enumeration (pre-Chrome 78) |

## Cross-References

- [`poc-testing`](../poc-testing/SKILL.md) — host oracle page measuring frame-count, error events, COOP/COEP probes.

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
