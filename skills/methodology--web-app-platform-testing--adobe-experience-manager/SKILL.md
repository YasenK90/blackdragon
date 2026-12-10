---
name: adobe-experience-manager
description: "Test Adobe Experience Manager (AEM / AMS / Cloud Service) via Apache Sling selectors + suffix. Covers rawcontent reflected/stored XSS, listParagraphs internal-resource invocation → SSRF/info-disclosure/XSS, form-selector dispatcher bypass, querybuilder + infinity.json content enumeration, JCR source/credential leak, author→admin component XSS gadgets, CRX write-path RCE. Indicators: .selector.html URLs, /content/, /libs/, /apps/, /bin/querybuilder.json, /crx/, CRXDE, x-vhost / Day-Communique headers."
tags: [worker]
---

# Adobe Experience Manager (AEM) Security Testing

**Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..**

AEM is Adobe's enterprise CMS. Two flavours share one architecture but ship separate code: **AMS** (Adobe Managed Services / on-prem / new LTS) and **Cloud Service (CS)**. A deployment is an **author** instance (content editing), one or more **publish** instances (serving end users), and the **dispatcher** (Apache httpd reverse proxy doing caching, load balancing, and a regex-based security layer). Everything lives in a **JCR** (Java Content Repository, Apache Jackrabbit) visualised as nodes/folders, not a SQL database. **Apache Sling** maps each HTTP request to the code that renders it via `sling:resourceType` / `sling:resourceSuperType` node properties plus URL **selectors** and a **suffix**.

The attack surface that makes AEM distinct: Sling extends the URL with selectors and a suffix that route requests to internal servlets and resources. Dispatcher/WAF rules written against the **path** miss these. A single selector can disable output sanitization, invoke arbitrary internal `/libs` code unauthenticated, or smuggle a blocked path through the suffix. Treat selector/suffix routing as the core primitive — generic web methodology under-tests it.

## Sling URL Grammar

Standard URL plus two Sling fields:

```
scheme://host:port/path/filename.selector1.selector2.extension/suffix;matrix=param?query#fragment
```

- **selectors** — one or more dot-segments between filename and extension (`page.listParagraphs.html`). Route to alternate code, pass params. Attacker-controlled.
- **suffix** — everything after the extension starting with `/` (`/editor.html/content/site/en/page.html`). Usually a path. Attacker-controlled.
- **extension** — chosen by caller; the resolved node often has none. Extension confusion is a primitive.
- **matrix params** (`;k=v`) — accepted by AEM, frequently ignored by dispatcher rules → bypass aid.

Resolution precedence (best match across path + `jcr:primaryType` + `sling:resourceType` + selectors + extension):

1. Java servlet bound to an exact path (`/bin/search`)
2. Java servlet bound by `sling:resourceType` / selector / `primaryType` (or combination) — **where the selector CVEs live**
3. `sling:resourceType` → JSP/HTL in `/apps` (customer code)
4. `sling:resourceType` → JSP/HTL in `/libs` (Adobe core code)
5. **DefaultGETServlet** catch-all — `.infinity.json`, `.N.json` dump node properties. Blocking it is left to dispatcher/WAF.

Sling script resolution runs **internally** and does NOT require ACL read on `/apps` or `/libs` — that is why selector gadgets reach code the anonymous user cannot read directly.

## Reconnaissance & Detection

- **Fingerprint AEM**: `/libs/granite/core/content/login.html` login page; `/etc.clientlibs/` or `/etc/clientlibs/` proxied JS/CSS; `/crx/de/index.jsp` (CRXDE Lite), `/crx/packmgr/` (Package Manager), `/system/console` (Felix console); headers/cookies hinting Day Communique / Sling. Asset URLs of form `/content/dam/...`.
- **Version**: invoke the about component through `listParagraphs` (see below) — returns `Adobe Experience Manager 6.5.x`. Run as a nuclei fingerprint at scale.
- **Auth state**: unauthenticated requests run as the **anonymous** user, a member of the **everyone** group. Default perms are narrow but **customer-configurable** — over-broad anonymous access (e.g. read on `/etc/packages`) is a recurring root cause.
- **Selector probing**: append candidate selectors to a real page (`page.<selector>.html`) and diff responses. Built-in selectors of interest: `rawcontent`, `listParagraphs`, `savedsearch`, `form`, plus DefaultGETServlet `infinity` / numeric depth.
- **Suffix probing**: `page.html/<path>` — observe whether suffix reaches internal handlers.
- **Surface paths to test for direct exposure**: `/bin/querybuilder.json`, `/bin/querybuilder.feed`, `/content.infinity.json`, `/content/dam.json`, `/etc/packages`, `/.json` listings. See [references/wordlists/aem-sensitive-paths.txt](references/wordlists/aem-sensitive-paths.txt).

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| `cq:Page` request; sanitized field still sanitized normally | `rawcontent` selector strips HTML serializer sanitization → stored XSS (write access) | [sling-selector-attacks.md](references/sling-selector-attacks.md) |
| Default AEM 404 reflects requested path | `<payload>.rawcontent.html` → reflected XSS (CVE-2022-30677) | [sling-selector-attacks.md](references/sling-selector-attacks.md) |
| Custom 404 in place; 400 page still default | Chain `.savedsearch.rawcontent.html` → 400-page reflected XSS | [sling-selector-attacks.md](references/sling-selector-attacks.md) |
| `cq:Page` request; need internal `/libs` code reachable unauth | `listParagraphs.html?itemResourceType=<internal>` invokes arbitrary resource (CVE-2022-42351) | [sling-selector-attacks.md](references/sling-selector-attacks.md) |
| `listParagraphs` works | Point `itemResourceType=/bin/querybuilder.json` → JCR search SSRF; `=/libs/granite/ui/components/shell/help/about/about.jsp` → version | [content-enumeration.md](references/content-enumeration.md) |
| `listParagraphs` works; want reflected XSS | `itemResourceType=/libs/cq/statistics/components/queries-by-result/html.jsp&path=<payload>` (CVE-2022-42348) | [sling-selector-attacks.md](references/sling-selector-attacks.md) |
| Dispatcher blocks a path but not the suffix | `form` selector forwards suffix as path: `/x/.form.css/bin/querybuilder.json` (CVE-2024-26029) | [dispatcher-bypass.md](references/dispatcher-bypass.md) |
| Dispatcher blocks a selector (`listParagraphs`) | Chain `form` to smuggle it via suffix: `/p.form.js/content/p.listParagraphs.html?itemResourceType=...` | [dispatcher-bypass.md](references/dispatcher-bypass.md) |
| WAF blocks `.html`/`.json` extensions | Use rare extension on `form` selector (`.css`, `.png`) — different/weaker rules | [dispatcher-bypass.md](references/dispatcher-bypass.md) |
| DefaultGETServlet reachable on `/content` | `.infinity.json` / `.N.json` to enumerate nodes; `.xml` for legacy XML dump | [content-enumeration.md](references/content-enumeration.md) |
| `/etc/packages` readable by anonymous | Download deployment ZIP → full customer source + plaintext DB/API keys | [content-enumeration.md](references/content-enumeration.md) |
| Author/low-priv content-create access | Create node with `sling:resourceType` → vulnerable core component or JSP → author→admin XSS / RCE | [aem-xss-gadgets.md](references/aem-xss-gadgets.md), [write-path-rce.md](references/write-path-rce.md) |
| Write access to `/apps` or `/libs` + content node | Point resourceType at a JSP shell → RCE | [write-path-rce.md](references/write-path-rce.md) |
| Write access to `<install>/crx-quickstart/install` | Drop a package ZIP → auto-installs on restart → RCE | [write-path-rce.md](references/write-path-rce.md) |
| Reflected value passes through `moment.js` format / `jQuery.text()` / `new URL()` | Client-side XSS gadget chains | [aem-xss-gadgets.md](references/aem-xss-gadgets.md) |

## Methodology

1. **Fingerprint + flavour** — confirm AEM (login page, CRX, clientlibs proxy, asset paths). Determine AMS vs CS (CS patches fast — selector CVEs likely closed; AMS instances lag and are the spray targets). Pull version via the `listParagraphs` about-component gadget. See [fingerprinting-recon.md](references/fingerprinting-recon.md).
2. **Map Sling routing** — pick a real published page. Diff baseline vs selector-appended responses (`rawcontent`, `savedsearch`, `listParagraphs`, `form`, `infinity`). Probe suffix forwarding. Identify which selectors the dispatcher/WAF block.
3. **rawcontent XSS** — test `<payload>.rawcontent.html` on the 404 path; if a custom 404 blocks it, chain `.savedsearch.rawcontent.html` against the 400 page. For stored XSS, use an authoring primitive. See [sling-selector-attacks.md](references/sling-selector-attacks.md).
4. **listParagraphs internal-resource invocation** — if reachable, enumerate high-value `itemResourceType` targets: `/bin/querybuilder.json` (JCR search SSRF), about.jsp (version), `queries-by-result/html.jsp` (reflected XSS via `path`). Thousands of internal resources are callable — treat as a gadget catalogue, not two URLs. See [references/wordlists/aem-internal-resourcetypes.txt](references/wordlists/aem-internal-resourcetypes.txt).
5. **Dispatcher bypass** — where a path/selector is blocked, wrap it with the `form` selector and place the real target in the suffix. Vary extensions to dodge per-extension WAF rules. Re-test every blocked primitive through this bypass. See [dispatcher-bypass.md](references/dispatcher-bypass.md).
6. **Content enumeration** — through querybuilder or `.infinity.json`, walk `/content` and `/content/dam` (selector `1` → drill into juicy folders). Hunt `/etc/packages` for source/credentials. Mind the ~10k-node dump cap. Do not exfiltrate real PII — prove with node counts/paths. See [content-enumeration.md](references/content-enumeration.md).
7. **Post-auth gadgets** (when authoring access exists) — build a node whose `sling:resourceType` points at a vulnerable core component (label/data attributes are gadgets) or a JSP shell. Compile a component-gadget list for author→admin XSS and write-path RCE. See [aem-xss-gadgets.md](references/aem-xss-gadgets.md) + [write-path-rce.md](references/write-path-rce.md).
8. **Document** — flavour + version, selector/suffix chain, exact `ccurl` request, response proof, impact, affected-version → CVE mapping. Core-product bugs reproduce across many AEM tenants; record whether the target instance is patched.

> **Adapt to context.** Methodology is a starting framework, not a rigid checklist. Use target-specific knowledge — flavour, version, dispatcher posture, observed behaviour, prior findings — to re-prioritise, skip, or modify techniques. If documented techniques yield nothing, reason from first principles about Sling resolution: which selectors/suffix combinations remain untested, which internal resources the dispatcher fails to guard. Generate and test those hypotheses before concluding.

Deliver AEM payloads through `ccurl`: selector/suffix chains go in the URL, request bodies via `--body-file`.

## Technique Reference Index

### Fundamentals
| Reference | Covers |
|-----------|--------|
| [aem-architecture-overview.md](references/aem-architecture-overview.md) | Author/publish/dispatcher, AMS vs CS, JCR + Jackrabbit, Sling resolution + precedence, node types, folder map (`/libs` `/apps` `/etc` `/content`), anonymous/everyone permission model |
| [fingerprinting-recon.md](references/fingerprinting-recon.md) | AEM/version fingerprints, nuclei templates, CRX/Felix surfaces, etc.clientlibs proxy, black-box red flags (auth journey on AEM, legacy clientlib paths) |

### Selector & Dispatcher Attacks
| Reference | Covers |
|-----------|--------|
| [sling-selector-attacks.md](references/sling-selector-attacks.md) | rawcontent XSS (CVE-2022-30677), savedsearch chaining, listParagraphs internal-resource invocation (CVE-2022-42351), queries-by-result reflected XSS (CVE-2022-42348), servlet definitions, fix details |
| [dispatcher-bypass.md](references/dispatcher-bypass.md) | form selector suffix-as-path forwarding (CVE-2024-26029), selector/path/matrix-param bypasses, extension confusion, selector chaining to re-trigger blocked bugs |
| [content-enumeration.md](references/content-enumeration.md) | `/bin/querybuilder.json` JCR search, querybuilder XML variant, DefaultGETServlet `.infinity.json`/`.N.json`/`.xml`, `/etc/packages` source+credential leak, 10k-node cap, traversal strategy |

### Post-Auth & Client-Side
| Reference | Covers |
|-----------|--------|
| [aem-xss-gadgets.md](references/aem-xss-gadgets.md) | JSP (not XSS-safe) vs HTL/Sightly (`@context=unsafe`), author→admin component gadgets, clientlib sink hunting, moment.js format injection, jQuery `.text()`/`textContent` re-decode, `new URL()` hostname+pathname JS-URI |
| [write-path-rce.md](references/write-path-rce.md) | Arbitrary `sling:resourceType` node → JSP shell, `/apps`+`/libs` broken-ACL write, `crx-quickstart/install` ZIP auto-install, replication-agent credential abuse |

## Resources

**Fuzzing payloads** (`references/wordlists/`):
- `aem-selectors.txt` — selector wordlist for routing discovery
- `aem-internal-resourcetypes.txt` — `/libs` resource paths for the `itemResourceType` gadget
- `aem-sensitive-paths.txt` — querybuilder, CRX, Felix, infinity.json, package paths

## CVE Quick Reference

| CVE | Selector | Impact | AMS fix | CS fix | Bulletin |
|-----|----------|--------|---------|--------|----------|
| CVE-2022-30677 | `rawcontent` | Reflected + stored XSS (sanitization stripped) | 6.5.18 | 2022.4.0 | APSB22-40 |
| CVE-2022-42351 | `listParagraphs` | Internal-resource invocation → SSRF / info disclosure | 6.5.15 | 2022.10.0 | APSB22-59 |
| CVE-2022-42348 | `listParagraphs` | Reflected XSS via `path` to queries-by-result JSP | 6.5.15 | 2022.10.0 | APSB22-59 |
| CVE-2024-26029 | `form` | Dispatcher bypass (suffix forwarded as path) | 6.5.21 | 2024.5 | APSB24-28 |

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
