---
name: dom-clobbering
description: "Test DOM clobbering — HTML injection overrides JS globals via id/name attrs, enabling XSS, CSP bypass, logic bypass w/o scripts. Use when script tags blocked but HTML attrs allowed, JS reads window.x/document.x globals, DOMPurify allows id/name."
tags: [worker]
---

# DOM Clobbering

**Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..**


DOM clobbering overrides JS globals by naming injected HTML elements with `id`/`name` attrs that shadow runtime properties. Effective when `<script>` blocked by sanitizer/CSP but HTML attrs allowed — enables XSS, CSP bypass, logic bypass, persistent DoS.

## Reconnaissance & Detection

- Find HTML injection points where `<script>` blocked but other HTML renders: rich-text editors, URL/hyperlink fields, comment fields, profile bios
- Confirm `id`/`name` attrs survive sanitization: inject `<a id="test">` and check `window.test` in console
- Enumerate client-side JS for unsafe global access: `window.x`, `document.x`, bare `x`, `config.url`, `settings.apiKey`, `script.src = obj.prop`
- Check `Content-Security-Policy` for `strict-dynamic` with `nonce-` — expands script.src gadget surface
- ID sanitizer: DOMPurify version (check `DOMPurify.version`), sanitize-html, custom allowlist
- Check if `id`/`name` values allowlisted — sanitizers permitting `id` on elements but not restricting values vs browser globals are clobberable

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| HTML injection allowed; JS references `window.x` or bare `x` (1 level) | Inject `<a id=x href="value">` to clobber global | [dom-clobbering-overview.md](references/dom-clobbering-overview.md) |
| JS accesses `x.y` (2 levels); `id`/`name` preserved | Dual anchor `<a id=x><a id=x name=y href="...">` or `<form id=x><output id=y>` | [dom-clobbering-overview.md](references/dom-clobbering-overview.md) |
| JS accesses `x.y.z` (3 levels) | Nested form: `<form id=x name=y><input id=z></form><form id=x></form>` | [dom-clobbering-overview.md](references/dom-clobbering-overview.md) |
| JS accesses 4+ level property chain | Nested `<iframe srcdoc>` chain | [dom-clobbering-overview.md](references/dom-clobbering-overview.md) |
| DOMPurify detected; `cid:` protocol not filtered | Double-id + `cid:` unencoded quote bypass | [dom-clobbering-overview.md](references/dom-clobbering-overview.md) |
| CSP has `strict-dynamic` + `nonce-`; HTML injection allowed | Find nonced script reading DOM property into `script.src`; clobber with dual anchors | [csp-strict-dynamic-bypass-via-dom-clobbering-script-src.md](references/csp-strict-dynamic-bypass-via-dom-clobbering-script-src.md) |
| DOM Invader shows `script.src` sink with `domclobbering` prefix | Gadget confirmed; craft anchor payload matching detected property chain | [csp-strict-dynamic-bypass-via-dom-clobbering-script-src.md](references/csp-strict-dynamic-bypass-via-dom-clobbering-script-src.md) |
| DOMPurify in use; app wraps `sanitize()` in `try/catch` with dynamic script in error handler | Trigger uncaught error via form clobbering (`parentNode`, `nodeName`, `remove`) | [dompurify-uncaught-error-form-clobbering.md](references/dompurify-uncaught-error-form-clobbering.md) |
| DOMPurify < 3.1.6; form elements present | Form-based clobbering crashes `_forceRemove`; chain with `<base>` redirect | [dompurify-uncaught-error-form-clobbering.md](references/dompurify-uncaught-error-form-clobbering.md) |
| HTML sanitizer allowlists `id`/`name` but not values; runtime reads DOM globals | Clobber `window.location`, `document.fetch`, `DOMParser`, etc. to reach XSS | [dom-clobbering-sanitizer-bypass-xss.md](references/dom-clobbering-sanitizer-bypass-xss.md) |
| `postMessage` listener on high-value domain allows `*.target.example.com`; `innerHTML` sink found | Map subdomains for XSS; chain via iframe + postMessage to reach sink | [postmessage-dom-clobbering-xss-chain.md](references/postmessage-dom-clobbering-xss-chain.md) |
| URL/hyperlink field renders HTML; `name` on `<img>` allowed; sanitizer only blocks `<script>` | Inject named images to shadow `document` methods → persistent DoS | [document-method-clobbering-dos.md](references/document-method-clobbering-dos.md) |
| `window.x` undefined after injection | Shadow DOM or iframe isolation — check rendering context before proceeding | [dom-clobbering-overview.md](references/dom-clobbering-overview.md) |

## Methodology

1. **Find HTML injection** — Spot fields where HTML renders but `<script>` blocked; confirm `id`/`name` attrs survive sanitization by injecting test element and inspecting `window` in DevTools
2. **Map JS sinks** — Review inline scripts and `.js` files for global access: `window.x`, `document.x`, `config.prop`, `script.src = obj.path`; note property chain depth
3. **Check CSP** — Run `ccurl recon HEAD https://target.example.com -- -i | grep -i csp`; if `strict-dynamic` + `nonce-` present, enable DOM Invader clobbering detection, hunt `script.src` sinks
4. **Pick technique from Decision Tree** — Match property depth and sanitizer to payload family (1-level anchor, dual-anchor collection, form/output, nested iframe, DOMPurify error)
5. **Craft and inject payload** — Build HTML clobbering payload; for `script.src` gadgets append `?` to URL to absorb path suffix appended by script
6. **Demonstrate impact** — Confirm JS execution (XSS), script load from attacker server (CSP bypass), or `TypeError: document.X is not a function` in console (DoS); capture as PoC
7. **Document chain** — Record injection point, sanitizer, sink pattern, payload, clobbering depth, impact tier

> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. Use target-specific knowledge — architecture, framework, observed behaviour, prior findings — to re-prioritise, skip steps, modify techniques. If documented techniques yield no results, step back: what is target's stack, what unusual behaviours observed, what untested variations apply? Generate and test those hypotheses before concluding.

## Technique Reference Index

### Core Techniques

| Reference | Covers |
|-----------|--------|
| [dom-clobbering-overview.md](references/dom-clobbering-overview.md) | 1–4 level clobbering, forEach, username/password, DOMPurify `cid:`, browser-specific variants, tools |

### CSP Bypass

| Reference | Covers |
|-----------|--------|
| [csp-strict-dynamic-bypass-via-dom-clobbering-script-src.md](references/csp-strict-dynamic-bypass-via-dom-clobbering-script-src.md) | strict-dynamic bypass via clobberable script.src gadget; DOM Invader detection; data: and HTTP URL payloads |

### Sanitizer-Specific Techniques

| Reference | Covers |
|-----------|--------|
| [dompurify-uncaught-error-form-clobbering.md](references/dompurify-uncaught-error-form-clobbering.md) | DOMPurify uncaught error via form clobbering; base tag hijack chain; fixed in 3.1.6 |
| [dom-clobbering-sanitizer-bypass-xss.md](references/dom-clobbering-sanitizer-bypass-xss.md) | Bypass id/name attribute allowlists in sanitizers; clobbering browser globals; mXSS relationship |

### Chaining & Advanced Techniques

| Reference | Covers |
|-----------|--------|
| [postmessage-dom-clobbering-xss-chain.md](references/postmessage-dom-clobbering-xss-chain.md) | postMessage + innerHTML sink + subdomain XSS + CSP gadget bypass chain |
| [document-method-clobbering-dos.md](references/document-method-clobbering-dos.md) | Named element DoS via shadowing document methods; persistent crash in URL/hyperlink fields |

## Cross-References

- [`poc-testing`](../poc-testing/SKILL.md) — host HTML markup with named anchors clobbering JS globals.

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
