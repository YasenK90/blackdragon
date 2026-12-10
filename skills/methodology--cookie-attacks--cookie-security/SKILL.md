---
name: cookie-security
description: "Test cookie attacks — tossing from subdomains overrides parent cookies, jar overflow evicts session/CSRF cookies, path scoping bypass, SameSite bypass (Lax+POST, method override). Keywords: cookie tossing, jar overflow, __Host- prefix."
tags: [worker]
---

# Cookie Security Testing

**Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..**


Cookie-based attacks exploit browser cookie handling mechanics to manipulate session state, bypass CSRF protections, or force auth flows through attacker-controlled paths. Leverage gap between how developers expect cookies to behave and how browsers resolve cookie precedence, enforce storage limits, apply SameSite restrictions. Successful exploitation enables session fixation, CSRF token manipulation, auth bypass, persistent denial of service.

## Reconnaissance & Detection

- Enumerate all cookies set by app using Caido HTTP history — note `Domain`, `Path`, `SameSite`, `Secure`, `HttpOnly`, `__Host-`/`__Secure-` prefixes for each
- Identify subdomain attack surface: DNS enumeration for subdomains of target domain, check for XSS on any subdomain, check for dangling CNAME records (subdomain takeover)
- Test cookie precedence: set cookie with same name from different path or subdomain, observe which value server receives
- Count cookies per domain in browser DevTools Application tab — note proximity to browser limits (typically 180 cookies, 4KB per cookie)
- Check for reflected cookie parameters: use Caido ParamFinder to identify query parameters that set `Set-Cookie` headers (cookie bombing surface)
- Inspect `SameSite` attribute on session and CSRF cookies — `None` (fully cross-site), `Lax` (bypass candidates), `Strict` (limited attack surface)
- Search JS source for `document.cookie` writes, cookie manipulation libraries (`js-cookie`, `cookie`), feature flag cookies
- Check if session cookies use `__Host-` prefix (immune to subdomain tossing) or bare names (vulnerable)
- Classify each cookie by purpose (session / auth / csrf / functional / analytics / marketing) via `cookie.is` lookup — analytics/marketing cookies = low-value targets and often OOS; session/auth/csrf = primary surface. Cookie fingerprint also infers framework + third-party stack. See [cookie-purpose-classification.md](references/cookie-purpose-classification.md).

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| XSS on any subdomain; session cookie has `Domain=.target.com` without `__Host-` prefix | Cookie tossing — override parent domain session cookie from subdomain | [cookie-tossing-subdomain.md](references/cookie-tossing-subdomain.md) |
| Subdomain takeover possible; CSRF token stored in cookie | Cookie tossing — fixate CSRF token via subdomain, then submit forged request | [cookie-tossing-subdomain.md](references/cookie-tossing-subdomain.md) |
| OAuth `state` parameter stored in cookie; subdomain controllable | Cookie tossing — manipulate OAuth state to redirect token to attacker | [cookie-tossing-subdomain.md](references/cookie-tossing-subdomain.md) |
| Reflected cookie parameter found; `Domain` set to root domain | Cookie jar overflow — evict session cookies via mass cookie setting | [cookie-jar-overflow.md](references/cookie-jar-overflow.md) |
| CSRF protection relies solely on cookie presence (double-submit pattern) | Cookie jar overflow — evict CSRF cookie, then submit requests without CSRF validation | [cookie-jar-overflow.md](references/cookie-jar-overflow.md) |
| Application sets path-scoped cookies (e.g., `Path=/admin`) containing sensitive data | Path scoping bypass — read path-restricted cookies via iframe embedding | [cookie-path-manipulation.md](references/cookie-path-manipulation.md) |
| Multiple cookies with same name but different paths; server uses first value | Path-based cookie ordering manipulation to inject attacker-controlled value | [cookie-path-manipulation.md](references/cookie-path-manipulation.md) |
| Session cookie has `SameSite=Lax`; cross-site POST needed for CSRF | Lax+POST 2-minute window bypass after cookie is freshly set | [samesite-bypass-patterns.md](references/samesite-bypass-patterns.md) |
| `SameSite=Lax` blocks cross-site POST; application supports `_method` override | Method override bypass — send GET with `_method=POST` parameter | [samesite-bypass-patterns.md](references/samesite-bypass-patterns.md) |
| `SameSite=Lax` on session cookie; cross-site redirect chain available | Redirect-based bypass — 302 from cross-site triggers Lax cookie on redirected GET | [samesite-bypass-patterns.md](references/samesite-bypass-patterns.md) |
| `SameSite=Lax` cookie; need cross-site request with cookies | Popup `window.open()` bypass — top-level navigation sends Lax cookies | [samesite-bypass-patterns.md](references/samesite-bypass-patterns.md) |

## Methodology

1. **Map cookie landscape** — Capture baseline cookies from app. Document each cookie name, value pattern, Domain, Path, SameSite, Secure, HttpOnly, prefix attributes. Identify which cookies control session state, CSRF protection, feature flags.
2. **Assess subdomain surface** — Enumerate subdomains via DNS brute-force, certificate transparency logs, historical records. Test each for XSS or takeover potential. Any controllable subdomain enables cookie tossing against parent domain.
3. **Test cookie tossing** — From controllable subdomain (or XSS context), set cookie with same name as target session/CSRF cookie scoped to parent domain. Verify server receives attacker's cookie value instead of legitimate one.
4. **Test cookie jar overflow** — Reflected cookie parameter exists → generate requests setting many large cookies. Verify legitimate session cookies evicted and app becomes inaccessible (400 Bad Request or lost session).
5. **Test path scoping** — Cookies scoped to specific paths → embed path in iframe from same origin and attempt to read cookies via `document.cookie`. Verify path is not a security boundary.
6. **Test SameSite bypasses** — For each SameSite=Lax cookie, attempt: Lax+POST 2-minute window, method override parameters, redirect chains, popup-based navigation. SameSite=None → confirm Secure flag set (browsers reject None without Secure).
7. **Chain and escalate** — Combine cookie tossing with CSRF (fixate CSRF token, then forge request), or combine cookie jar overflow with session fixation (evict session, force re-auth through attacker path). Document full chain.
8. **Document findings** — Record cookie name, attributes, attack technique, PoC, impact. Include screenshots of cookie state before and after attack.

> **Adapt to context.** Methodology = starting framework, not rigid checklist. Target-specific knowledge (architecture, framework, observed behaviour, prior findings) overrides — re-prioritise, skip, or modify techniques. If documented techniques and references yield no results, step back and reason about target: specific tech stack, unusual behaviours observed, untested attack variations applicable to this vuln class. Generate and test those hypotheses before concluding.

## Technique Reference Index

### Cookie Tossing & Fixation

| Reference | Covers |
|-----------|--------|
| [cookie-tossing-subdomain.md](references/cookie-tossing-subdomain.md) | Subdomain cookie tossing, browser precedence rules, session fixation, CSRF token fixation, OAuth state manipulation, `__Host-` prefix mitigation |

### Cookie Storage Attacks

| Reference | Covers |
|-----------|--------|
| [cookie-jar-overflow.md](references/cookie-jar-overflow.md) | Browser cookie limits, eviction strategies, session cookie removal, CSRF protection bypass via cookie eviction, persistent DoS via cookie flooding |

### Path & Scoping Attacks

| Reference | Covers |
|-----------|--------|
| [cookie-path-manipulation.md](references/cookie-path-manipulation.md) | Path attribute bypass via iframe, cookie ordering manipulation with same-name different-path cookies, path-based information leakage |

### SameSite Bypass Techniques

| Reference | Covers |
|-----------|--------|
| [samesite-bypass-patterns.md](references/samesite-bypass-patterns.md) | Lax+POST 2-minute window, `_method` override, redirect-based bypass, popup `window.open()`, WebSocket handling, `navigator.sendBeacon` and fetch keepalive, decision tree by SameSite value |

### Purpose Classification & Tech Inference

| Reference | Covers |
|-----------|--------|
| [cookie-purpose-classification.md](references/cookie-purpose-classification.md) | `cookie.is` / `cookiedatabase.org` / `cookiepedia.co.uk` lookup workflow, common cookie fingerprints (GA, Cloudflare, Hotjar, Intercom, Meta, framework session cookies), triage impact (analytics-cookie attribute findings = N/A), tech-stack inference from cookie names |

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
