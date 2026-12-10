---
name: cross-site-request-forgery
description: "Test/exploit CSRF — trick auth'd users into state-changing actions. Covers token bypass, SameSite evasion, Content-Type manipulation, Referer/Origin bypass, CSPT, CSRF-to-RCE. Use when endpoints lack CSRF tokens, JSON APIs accept text/plain."
tags: [worker]
---

# Cross-Site Request Forgery (CSRF)

**Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..**


Force authenticated users to execute unintended state-changing requests by abusing active session cookies. Covers token bypass, SameSite evasion, Content-Type manipulation, CSPT, CSRF-to-RCE chains.

## Reconnaissance & Detection

- Look for JSON APIs accepting `Content-Type: text/plain` (no CORS preflight required)
- Identify HTML-Over-the-Wire frameworks: `data-turbo-*`, `hx-*`, `up-method` attributes in page source
- Audit secondary/preference endpoints — large platforms systematically under-protect these vs primary flows
- Test login and logout endpoints for CSRF protection — enables session-swap chain attacks
- Look for `_method` override params in form submissions — indicates framework method override enabled

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| No CSRF token present on state-changing endpoint | Baseline CSRF — auto-submit HTML form | [csrf-bypass-techniques.md](references/csrf-bypass-techniques.md) |
| Token present but server accepts any/empty/null value | Token not validated — submit arbitrary token | [csrf-token-validation-bypass.md](references/csrf-token-validation-bypass.md) |
| Token only checked when non-empty (omitting bypasses check) | Blacklist anti-pattern — omit token entirely | [csrf-token-validation-bypass.md](references/csrf-token-validation-bypass.md) |
| CSRF header/cookie match only (double-submit cookie pattern) | Supply matching arbitrary values in both positions | [csrf-token-validation-bypass.md](references/csrf-token-validation-bypass.md) |
| State change on GET endpoint, no CSRF token | GET-based CSRF via img tag or anchor | [get-based-csrf-mobile-api.md](references/get-based-csrf-mobile-api.md) |
| Referer validated by substring/regex (not exact origin) | Referer path spoofing or subdomain embedding | [referer-origin-header-bypass.md](references/referer-origin-header-bypass.md) |
| Referer-only protection, absent Referer accepted | data: URI iframe strips Referer → null Origin | [referer-origin-header-bypass.md](references/referer-origin-header-bypass.md) |
| Origin header validated by regex (not exact match) | Inject special chars in hostname (._. pattern) | [azure-kudu-csrf-origin-bypass-rce.md](references/azure-kudu-csrf-origin-bypass-rce.md) |
| SameSite=Lax with no explicit token | Chrome Lax+POST 2-min exception via logout+OAuth chain | [samesite-cookie-bypass.md](references/samesite-cookie-bypass.md) |
| Framework has `_method` override enabled, SameSite=Lax | GET navigation with `?_method=POST` routes as POST | [samesite-cookie-bypass.md](references/samesite-cookie-bypass.md) |
| Attacker controls a sibling subdomain (same registrable domain) | Same-site subdomain CSRF bypasses SameSite=Lax | [samesite-cookie-bypass.md](references/samesite-cookie-bypass.md) |
| Victim uses Brave Browser with split view enabled | SameSite=Strict bypass via missing Sec-Fetch-Site header | [samesite-cookie-bypass.md](references/samesite-cookie-bypass.md) |
| JSON API, no CSRF token, accepts text/plain content type | enctype="text/plain" form with dummy key absorbing `=` | [json-csrf-text-plain-body-injection.md](references/json-csrf-text-plain-body-injection.md) |
| GraphQL endpoint, cookie auth, no custom header required | GraphQL mutation via text/plain form | [json-csrf-text-plain-body-injection.md](references/json-csrf-text-plain-body-injection.md) |
| REST API uses HTTP Basic Auth, no CSRF token | Form CSRF — browser auto-forwards cached Basic Auth | [json-csrf-text-plain-body-injection.md](references/json-csrf-text-plain-body-injection.md) |
| OAuth state parameter not bound to session | OAuth state CSRF — deliver attacker state to victim | [json-csrf-text-plain-body-injection.md](references/json-csrf-text-plain-body-injection.md) |
| Self-XSS present + CSRF on the triggering endpoint | CSRF forces victim to trigger self-XSS in their context | [csrf-self-xss-escalation.md](references/csrf-self-xss-escalation.md) |
| Login/logout endpoints lack CSRF protection | Login CSRF → session swap → self-XSS or OAuth theft | [csrf-self-xss-escalation.md](references/csrf-self-xss-escalation.md) |
| Email/password change endpoint, no/bypassable CSRF token | Direct ATO via email or password CSRF | [csrf-account-modification-ato.md](references/csrf-account-modification-ato.md) |
| reCAPTCHA used as sole CSRF defense on email change | Empty g-recaptcha-response accepted by server | [csrf-account-modification-ato.md](references/csrf-account-modification-ato.md) |
| CSRF token only enforced on POST, not GET | POST-to-GET method downgrade bypasses token check | [csrf-account-modification-ato.md](references/csrf-account-modification-ato.md) |
| SPA constructs API URL from URL parameters without sanitization | Client-side path traversal (CSPT) redirects API call | [client-side-path-traversal-csrf.md](references/client-side-path-traversal-csrf.md) |
| Hotwire Turbo (data-turbo-*) or HTMX (hx-*) in page source | HTML injection → HOTW framework forwards CSRF token cross-origin | [hotw-framework-csrf-token-exfiltration.md](references/hotw-framework-csrf-token-exfiltration.md) |
| App uses csurf npm package, attacker has subdomain XSS | Cookie tossing + GET param token fallback bypass | [csurf-npm-csrf-bypass-techniques.md](references/csurf-npm-csrf-bypass-techniques.md) |
| JSF/MyFaces ViewState token observed, java.util.Random | LCG seed recovery → ViewState prediction → CSRF bypass | [jsf-myfaces-csrf-viewstate-prediction-cve-2021-26296.md](references/jsf-myfaces-csrf-viewstate-prediction-cve-2021-26296.md) |
| Multi-step form where captcha `next=` controls POST action | CSRF token misdirection via unvalidated next parameter | [csrf-captcha-next-parameter-bypass.md](references/csrf-captcha-next-parameter-bypass.md) |
| Platform has internal async dialog/proxy endpoint | Platform's own token-forwarding proxies CSRF to any endpoint | [csrf-platform-token-proxy-bypass.md](references/csrf-platform-token-proxy-bypass.md) |
| Admin panel with file upload, no CSRF token | CSRF upload → SVG XSS → token exfiltration → RCE chain | [csrf-to-rce-application-chains.md](references/csrf-to-rce-application-chains.md) |
| Azure App Service / Kudu SCM panel accessible | Kudu origin regex bypass → ZIP deploy → RCE | [azure-kudu-csrf-origin-bypass-rce.md](references/azure-kudu-csrf-origin-bypass-rce.md) |
| WordPress admin-ajax.php action, no nonce validation | CSRF on wp_ajax hook → PII/profile update | [csrf-wordpress-ajax-nonce-bypass.md](references/csrf-wordpress-ajax-nonce-bypass.md) |
| Service worker endpoint (sw.js references) lacks CSRF | Service worker CSRF blind spot → push subscription hijack | [service-worker-push-subscription-csrf.md](references/service-worker-push-subscription-csrf.md) |
| Cloud IDE (Cloud Shell, Theia) file upload endpoint | File upload CSRF → bash profile backdoor → persistent RCE | [cloud-shell-csrf-file-upload-backdoor.md](references/cloud-shell-csrf-file-upload-backdoor.md) |
| jquery-ujs loaded, data-* attributes not sanitized | data-method/data-params attributes trigger authenticated requests | [jquery-ujs-data-attribute-csrf-gadget.md](references/jquery-ujs-data-attribute-csrf-gadget.md) |
| Admin "Test Connection" endpoint (mail, LDAP, DB) | CSRF-to-SSRF: force server to probe internal hosts | [jira-csrf-host-discovery-cve-2019-20099.md](references/jira-csrf-host-discovery-cve-2019-20099.md) |
| Resource IDs are sequential integers, no CSRF token | Brute-force ID range from victim browser in parallel | [csrf-sequential-id-enumeration.md](references/csrf-sequential-id-enumeration.md) |
| WordPress plugin hook fires during registration | Registration-time role injection via CSRF | [wordpress-plugin-hook-csrf-privilege-escalation.md](references/wordpress-plugin-hook-csrf-privilege-escalation.md) |
| Information disclosure endpoint leaks API key/token used as CSRF defense | Info-leak + XHR PUT CSRF chain to ATO | [json-csrf-via-info-leak-api-key-to-ato.md](references/json-csrf-via-info-leak-api-key-to-ato.md) |
| Role/permission assignment API skips acceptance handshake | Missing consent enforcement on role grant (not classic CSRF) | [missing-auth-page-role-assignment.md](references/missing-auth-page-role-assignment.md) |

## Methodology

1. **Map state-changing surface** — Identify all POST/PUT/DELETE endpoints plus GET endpoints that modify data; note account settings, payment, role assignment, admin actions first
2. **Audit CSRF defenses** — Check for synchronizer tokens, SameSite cookie attributes, Origin/Referer validation, custom header requirements; note absent or inconsistent coverage
3. **Pick bypass technique** — Use Decision Tree based on observed defenses; test token bypass first, then header bypass, then SameSite bypass
4. **Build PoC** — Craft appropriate payload (HTML form auto-submit, JSON text/plain form, img tag, or XHR loop); confirm execution in test browser with victim session
5. **Demonstrate real impact** — Perform concrete action (email change, password change, admin role grant, file write, service call) — don't stop at detection; show state change succeeded
6. **Test for chain potential** — If initial CSRF low impact, look for combinations: CSRF + self-XSS, CSRF + SSRF, CSRF-to-RCE, login CSRF + iframe persistence
7. **Document PoC** — Record vulnerable endpoint, bypass technique, HTML/JS payload, state change observed in victim's account

> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. With target-specific knowledge — architecture, framework, observed behaviour, prior findings — re-prioritise, skip irrelevant steps, modify techniques. If documented techniques yield no results, step back and reason: target's tech stack, observed unusual behaviours, untested attack variations for this vuln class. Generate and test those hypotheses before concluding.

## Technique Reference Index

### Core References

| Reference | Covers |
|-----------|--------|
| [csrf-overview.md](references/csrf-overview.md) | Attack surface map, baseline HTML/JSON payloads, detection methodology |
| [csrf-bypass-techniques.md](references/csrf-bypass-techniques.md) | GET-based state changes, Referer confusion, token reuse — testing methodology |
| [csrf-defense-bypass-reference.md](references/csrf-defense-bypass-reference.md) | Comprehensive defense-class bypass reference: all major CSRF defense failure modes |

### Token Bypass Techniques

| Reference | Covers |
|-----------|--------|
| [csrf-token-validation-bypass.md](references/csrf-token-validation-bypass.md) | No token, token not validated, blacklist anti-pattern, weak token, double-submit cookie, HPP on token, empty token + clickjacking |
| [jsf-myfaces-csrf-viewstate-prediction-cve-2021-26296.md](references/jsf-myfaces-csrf-viewstate-prediction-cve-2021-26296.md) | LCG (java.util.Random) seed recovery from observed ViewState → predicting CSRF tokens (CVE-2021-26296) |
| [csrf-captcha-next-parameter-bypass.md](references/csrf-captcha-next-parameter-bypass.md) | CSRF token misdirection: captcha `next=` parameter redirects token-bearing submission to attacker-chosen endpoint |
| [csrf-sequential-id-enumeration.md](references/csrf-sequential-id-enumeration.md) | CSRF with sequential numeric IDs: brute-force ID range from victim browser via XHR or form loops |

### Header-Based Bypass Techniques

| Reference | Covers |
|-----------|--------|
| [referer-origin-header-bypass.md](references/referer-origin-header-bypass.md) | data:/about:blank Referer stripping, null Origin, Referer regex subdomain bypass, path spoofing, meta referrer tag |
| [azure-kudu-csrf-origin-bypass-rce.md](references/azure-kudu-csrf-origin-bypass-rce.md) | Origin regex bypass via ._.hostname trick on Azure Kudu SCM → ZIP deploy → RCE (P1) |

### SameSite Cookie Bypass

| Reference | Covers |
|-----------|--------|
| [samesite-cookie-bypass.md](references/samesite-cookie-bypass.md) | Chrome Lax+POST 2-min exception, _method override, same-site sibling subdomain, Brave split view CVE-2025-48980, GET-based state changes |

### Content-Type / JSON Bypass

| Reference | Covers |
|-----------|--------|
| [json-csrf-text-plain-body-injection.md](references/json-csrf-text-plain-body-injection.md) | enctype="text/plain" JSON CSRF, GraphQL via text/plain, REST Basic Auth CSRF, OAuth state bypass, token leak via separate endpoint |
| [json-csrf-via-info-leak-api-key-to-ato.md](references/json-csrf-via-info-leak-api-key-to-ato.md) | Info-leak in shared-content endpoint reveals API key used as CSRF defense → XHR PUT CSRF chain → ATO |

### Account Takeover Chains

| Reference | Covers |
|-----------|--------|
| [csrf-account-modification-ato.md](references/csrf-account-modification-ato.md) | Email change, password change, reCAPTCHA bypass, POST-to-GET downgrade, secondary email + open redirect |
| [csrf-self-xss-escalation.md](references/csrf-self-xss-escalation.md) | Self-XSS escalation via CSRF on upload/profile, Login CSRF → self-XSS, iframe persistence + OAuth token theft |
| [login-csrf-iframe-persistence-ato-chain.md](references/login-csrf-iframe-persistence-ato-chain.md) | Login/logout CSRF → session swap → victim's OAuth iframe persists → XSS exfiltrates token → ATO |
| [csrf-platform-token-proxy-bypass.md](references/csrf-platform-token-proxy-bypass.md) | Platform async proxy forwards victim CSRF token to attacker-specified endpoint; client-side-only feature whitelist bypass |

### CSRF-to-RCE Chains

| Reference | Covers |
|-----------|--------|
| [csrf-to-rce-application-chains.md](references/csrf-to-rce-application-chains.md) | CSRF upload → SVG XSS → token theft → theme ZIP RCE (CMS pattern), WordPress CVE-2019-9787, XenForo BB Code stored CSRF → PHP callback RCE |
| [cloud-shell-csrf-file-upload-backdoor.md](references/cloud-shell-csrf-file-upload-backdoor.md) | Cloud IDE file upload CSRF → ~/.bash_profile backdoor (persistent RCE) + XSS file for OAuth token theft |

### Framework-Specific Techniques

| Reference | Covers |
|-----------|--------|
| [csurf-npm-csrf-bypass-techniques.md](references/csurf-npm-csrf-bypass-techniques.md) | csurf npm: cookie tossing + GET query param fallback bypass; broken HMAC empty-secret forged token |
| [hotw-framework-csrf-token-exfiltration.md](references/hotw-framework-csrf-token-exfiltration.md) | Hotwire Turbo turbo-root poisoning, HTMX hx-headers cascade, method override via HOTW attributes |
| [jquery-ujs-data-attribute-csrf-gadget.md](references/jquery-ujs-data-attribute-csrf-gadget.md) | jquery-ujs data-method/data-params as stored CSRF gadget — sanitized HTML injection triggers authenticated API calls |
| [csrf-wordpress-ajax-nonce-bypass.md](references/csrf-wordpress-ajax-nonce-bypass.md) | WordPress admin-ajax.php action handlers missing check_ajax_referer(); enumerating action values |
| [wordpress-plugin-hook-csrf-privilege-escalation.md](references/wordpress-plugin-hook-csrf-privilege-escalation.md) | WordPress plugin hook fires during registration without nonce → attacker-supplied role parameter grants admin |

### Advanced / Specialized Techniques

| Reference | Covers |
|-----------|--------|
| [client-side-path-traversal-csrf.md](references/client-side-path-traversal-csrf.md) | CSPT: ../ in URL params redirects API calls; GET-to-POST chaining via attacker JSON; route param injection into Graph API |
| [jira-csrf-host-discovery-cve-2019-20099.md](references/jira-csrf-host-discovery-cve-2019-20099.md) | CSRF on admin test-connection endpoint → SSRF for internal network scanning (CVE-2019-20099) |
| [service-worker-push-subscription-csrf.md](references/service-worker-push-subscription-csrf.md) | Service worker endpoints exempt from CSRF enforcement → push subscription hijack |
| [csrf-post-to-get-xss-bypass-ato-dolibarr.md](references/csrf-post-to-get-xss-bypass-ato-dolibarr.md) | POST-to-GET CSRF bypass; XSS-to-CSRF chain defeats Referer validation since request originates same-origin (CVE-2019-15062) |
| [csrf-chain-airline-account-creation-stored-xss.md](references/csrf-chain-airline-account-creation-stored-xss.md) | Multi-iframe CSRF chain: 4 forms targeting one multi-action endpoint + stored XSS in email field |
| [csrf-private-document-access-bypass.md](references/csrf-private-document-access-bypass.md) | CSRF for confidentiality impact: force download of private/password-protected documents via victim session |
| [csrf-secondary-preference-endpoint-coverage.md](references/csrf-secondary-preference-endpoint-coverage.md) | Secondary preference/settings endpoints systematically under-protected; testing heuristic and checklist |
| [missing-auth-page-role-assignment.md](references/missing-auth-page-role-assignment.md) | Missing consent enforcement on role assignment (business logic, not classic CSRF): direct API call grants roles without target user's acceptance |
| [get-based-csrf-mobile-api.md](references/get-based-csrf-mobile-api.md) | GET CSRF on mobile API: zero-click img tag deletion, parameterless endpoint oversight in protection rollout, signed-endpoint replay |

## Cross-References

- [`poc-testing`](../poc-testing/SKILL.md) — host auto-submitting form / fetch-with-credentials page.

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
