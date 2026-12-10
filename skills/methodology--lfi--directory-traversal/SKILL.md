---
name: directory-traversal
description: "Test directory/path traversal — path params read/write files via ../, encoding variants, OS/framework bypasses. Use when params (file=, path=, template=) accept input, reverse proxy normalization (Nginx/Apache/IIS), 403 bypassable ACLs, chain to RCE."
tags: [worker]
---

# Directory Traversal

**Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..**

Exploit user-controlled path params to read/write arbitrary files via `../` sequences, encoding variants, OS/framework bypasses.

## Reconnaissance & Detection

- Spot file-serving params: `file=`, `path=`, `doc=`, `template=`, `filename=`, `page=`, `include=` in query strings, path segments, JSON bodies, headers, cookies
- 403 on sensitive path (not 404) = endpoint exists behind ACL — test proxy normalization bypasses
- Verbose error disclosing filesystem path confirms param used in path construction
- **Object-store backend caveat (S3 / GCS / Azure Blob)**: flat namespaces — `.` and `..` carry NO path semantics, treated as literal key characters. `../` traversal against S3-backed endpoint returns `404 NoSuchKey` regardless of IAM scope — NOT cross-tenant data. Before claiming traversal on file-download endpoint, fingerprint backend (response headers `x-amz-request-id` / `x-goog-generation` / `x-ms-request-id`, error bodies `<Code>NoSuchKey</Code>`, redirect to `*.s3.amazonaws.com` / `storage.googleapis.com` / `*.blob.core.windows.net`) and verify resolver location via `ccurl recon GET --path-as-is`. Exploitable only when (a) backend is filesystem behind proxy, or (b) server normalizes `../` server-side BEFORE constructing object key. See [object-store-backend-traversal-caveat.md](references/object-store-backend-traversal-caveat.md).

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| URL/query parameter accepts filename or path (file=, path=, doc=) | Basic `../` traversal — try raw, then wordlists | [directory-traversal-overview.md](references/directory-traversal-overview.md) |
| File-download endpoint backed by S3 / GCS / Azure Blob (presigned URL, `x-amz-*` headers, `<NoSuchKey>` errors) | Pre-flight backend fingerprint + resolver-location probe; `../` in object key = literal char, returns 404 unless server normalizes first | [object-store-backend-traversal-caveat.md](references/object-store-backend-traversal-caveat.md) |
| Basic `../` is blocked; different status codes with encoded variants | URL-encoding bypass (`%2f`, `%252f`, `%c0%af`, `....//`) | [url-encoded-path-traversal.md](references/url-encoded-path-traversal.md) |
| Path parameter is inside a JSON request body | JSON body traversal with mixed separator + null byte | [path-traversal-json-encoded-param-crm.md](references/path-traversal-json-encoded-param-crm.md) |
| Path parameter appears base64-encoded | Decode → modify → re-encode; chain with file upload for RCE | [base64-path-traversal-to-rce.md](references/base64-path-traversal-to-rce.md) |
| Java servlet behind reverse proxy (Nginx/Apache), 403 on admin paths | `..;/` and `/a/../` proxy–backend normalization bypass | [proxy-acl-path-normalization-bypass.md](references/proxy-acl-path-normalization-bypass.md) |
| F5 BIG-IP TMUI, Nginx alias route, Jolokia endpoint, or Cisco ASA | Alternative separator bypass (`!`, `..;/`, device-name UNC) | [alternative-separator-traversal-bypass.md](references/alternative-separator-traversal-bypass.md) |
| IIS + ASP.NET download endpoint; `..` filter present | `.+.` / `.+./` Windows normalization filter bypass | [iis-aspnet-traversal-filter-bypass.md](references/iis-aspnet-traversal-filter-bypass.md) |
| IIS + ASP.NET; tilde (`~`) in error responses or 8.3 filename hints | Cookieless session path + 8.3 filename static file bypass | [aspnet-cookieless-session-source-disclosure.md](references/aspnet-cookieless-session-source-disclosure.md) |
| Java EE app server (Payara, JBoss, GlassFish) in response headers | Leading `../` bypasses `startsWith("/WEB-INF/")` check | [java-webinf-protected-file-disclosure.md](references/java-webinf-protected-file-disclosure.md) |
| .NET WCF / SOAP service with file download/upload methods | `Path.Combine()` absolute path injection; null-byte DLL load | [dotnet-path-handling-traversal.md](references/dotnet-path-handling-traversal.md) |
| File write primitive confirmed + Linux target (running as root) | Write to crontab, udev, `ld.so.preload`, Python `.pth` | [file-write-traversal-rce-autoload.md](references/file-write-traversal-rce-autoload.md) |
| File write primitive + web framework identified (Rails, Laravel, Django, Express…) | Write template/controller to framework auto-load path | [write-path-traversal-to-rce-cheatsheet.md](references/write-path-traversal-to-rce-cheatsheet.md) |
| ZIP, tar, or other archive upload feature | Archive extraction traversal (Zip Slip); Windows backslash bypass | [archive-extraction-path-traversal.md](references/archive-extraction-path-traversal.md) |
| Android app accepting attachments or handling file URIs | Android attachment write traversal; `Uri.getLastPathSegment()` RCE | [android-path-traversal.md](references/android-path-traversal.md) |
| AI/ML model creation or training API with a `path` parameter | Model API path traversal; exfiltrate via training logs | [ai-ml-platform-path-traversal.md](references/ai-ml-platform-path-traversal.md) |
| Multi-language validation pipeline (YAML/devfile, SVG XInclude) | Dual parser inconsistency — validation parser vs execution parser differ | [dual-parser-inconsistency-traversal.md](references/dual-parser-inconsistency-traversal.md) |
| WebDAV endpoint with short numeric PIN, no rate limiting | Brute-force PIN + WebDAV path traversal to PUT webshell | [webdav-pin-bruteforce-traversal-webshell-rce.md](references/webdav-pin-bruteforce-traversal-webshell-rce.md) |
| Desktop/endpoint management agent API, service runs as SYSTEM | Two-step upload-then-place traversal + DLL hijacking | [desktop-agent-file-write-traversal-rce.md](references/desktop-agent-file-write-traversal-rce.md) |
| CDN/WAF in front; Censys/Shodan may reveal origin IP | Bypass WAF via origin IP, exploit admin LFI via error template | [waf-bypass-origin-ip-lucee-error-mapping-lfi.md](references/waf-bypass-origin-ip-lucee-error-mapping-lfi.md) |
| Multi-tenant SaaS, write API uses tenant-controlled path segment | Write traversal crosses tenant boundary; overwrites CDN JS | [multitenant-write-traversal-cdn-js-overwrite.md](references/multitenant-write-traversal-cdn-js-overwrite.md) |
| API gateway passes URL path segment to internal microservice | Path segment traversal redirects to internal endpoint; token in response | [microservice-api-path-traversal-oauth-token-theft.md](references/microservice-api-path-traversal-oauth-token-theft.md) |
| Windows target; image/file parameter may accept UNC paths (`\\`) | UNC path → outbound SMB → NTLMv2 hash capture | [unauthenticated-image-param-lfi-smb-coercion.md](references/unauthenticated-image-param-lfi-smb-coercion.md) |
| ColdFusion detected (`.cfm`, `.cfc`, `/CFIDE/`, `_cfclient` params) | Deserialization classname traversal → `password.properties` | [coldfusion-cfclient-deserialization-lfi-rce.md](references/coldfusion-cfclient-deserialization-lfi-rce.md) |
| App redirects most paths to login, but sub-paths may be unprotected | Directory brute force filtering redirect codes → hidden LFI | [redirect-auth-bypass-dirbrute-lfi.md](references/redirect-auth-bypass-dirbrute-lfi.md) |
| Document generation server (LibreOffice, GWT renderer) detected | Traversal read + auth bypass + UNC config field RCE | [document-generation-traversal-unc-rce-auth-bypass.md](references/document-generation-traversal-unc-rce-auth-bypass.md) |
| YAML-driven document assembly / interview platform | YAML path traversal → Jinja2 SSTI RCE via `# use jinja` | [document-assembly-yaml-traversal-ssti-rce.md](references/document-assembly-yaml-traversal-ssti-rce.md) |
| Embedded firmware / IoT CGI management interface | CGI parameter fuzzing, ZIP symlink, Ghidra static analysis | [embedded-firmware-cgi-path-traversal.md](references/embedded-firmware-cgi-path-traversal.md) |
| VMware ESXi management interface detected (port 443, `/ui/`) | `/eam/vib?id=` unauthenticated absolute-path file read | [vmware-esxi-unauthenticated-absolute-path-lfi.md](references/vmware-esxi-unauthenticated-absolute-path-lfi.md) |
| Extension-constrained traversal + import/upload feature with error messages | Chain constrained traversal + symlink persistence via import | [constrained-traversal-import-symlink-lfi-chain.md](references/constrained-traversal-import-symlink-lfi-chain.md) |
| PHP application, `readfile()` or `include()` with user path; error shows server path | Error path disclosure + `waymore` config file discovery | [php-pdf-viewer-traversal-to-db-takeover.md](references/php-pdf-viewer-traversal-to-db-takeover.md) |
| Wiki platform with REST plugin endpoints (authenticated) | REST endpoint move/traversal → AdminGroup displacement → RCE | [wiki-rest-endpoint-traversal-admin-escalation-rce.md](references/wiki-rest-endpoint-traversal-admin-escalation-rce.md) |
| Application uses libcurl for SFTP or URL fetching; user controls path/URL | SFTP QUOTE traversal or `file://` scheme abuse | [libcurl-sftp-and-file-scheme-traversal.md](references/libcurl-sftp-and-file-scheme-traversal.md) |
| IIS + ASP.NET; have arbitrary file write, want stealthy persistence | Write backdoor DLL + `.compiled` file to ASP.NET cache | [iis-aspx-cache-hijack-stealthy-webshell-apppool-escape.md](references/iis-aspx-cache-hijack-stealthy-webshell-apppool-escape.md) |
| Mobile app cloud backend with `method=readFile`/`writeFile` + `path=` | Pivot read→write same endpoint; upload PHP webshell | [path-traversal-to-rce-via-file-api-shell-upload.md](references/path-traversal-to-rce-via-file-api-shell-upload.md) |
| Build tool, CI pipeline, or SAST platform processing schema/config files | Schema metadata → output path traversal; cross-repo SAST fetch | [developer-tooling-traversal.md](references/developer-tooling-traversal.md) |
| IPFS gateway serving user-controlled content via FUSE mount | Attacker-crafted IPFS node with symlink → arbitrary file read | [ipfs-fuse-mount-symlink-traversal-arbitrary-file-read.md](references/ipfs-fuse-mount-symlink-traversal-arbitrary-file-read.md) |
| Grafana instance; authenticated as VIEWER or higher | `GetPluginMarkdown` API `%2f` bypass; reads any `.md` on disk | [grafana-plugin-markdown-path-traversal-arbitrary-md-read.md](references/grafana-plugin-markdown-path-traversal-arbitrary-md-read.md) |

## Methodology

1. **Map entry points** — Spot all params accepting filenames/paths: URL segments, query strings, JSON body fields, headers, cookies, multipart `filename` fields
2. **Baseline probe** — Try `../../../etc/passwd` (Linux) or `..\..\..\windows\win.ini` (Windows); inspect response and errors for path disclosure
3. **Fingerprint stack** — Find OS, web server, language/framework, proxies; pick bypass via Decision Tree
4. **Bypass filters** — Cycle: URL-encoding (`%2f`), double-encoding (`%252f`), mixed separators (`..\\//`), null byte (`%00`), overlong UTF-8 (`%c0%ae`), mangled (`....//`), OS quirks (`;`, `+`, `!`); use Intruder wordlists for fuzzing
5. **Read high-value files** — See [directory-traversal-overview.md](references/directory-traversal-overview.md) for full target lists per OS
6. **Escalate impact** — Write primitive → RCE via OS auto-load paths or framework template engines; Windows → UNC paths for NTLMv2 hash capture; creds found → auth against adjacent services
7. **Document PoC** — Record exact param, payload (with encoding), HTTP req/resp, file contents or write confirmation

> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. Use target-specific knowledge — architecture, framework, observed behaviour, prior findings — to re-prioritise, skip steps, modify techniques. If documented techniques yield no results, step back: what is target's stack, what unusual behaviours observed, what untested variations apply? Generate and test those hypotheses before concluding.

## Technique Reference Index

### Core References
| Reference | Covers |
|-----------|--------|
| [directory-traversal-overview.md](references/directory-traversal-overview.md) | Encoding table, bypass payloads, target file lists, tools |
| [object-store-backend-traversal-caveat.md](references/object-store-backend-traversal-caveat.md) | S3 / GCS / Azure Blob flat namespace — `..` literal; pre-flight backend fingerprint + resolver-location probe |
| [path-traversal-techniques-collection.md](references/path-traversal-techniques-collection.md) | Multi-stack technique survey: absolute path, double-encode, Spring Boot |
| [url-encoded-path-traversal.md](references/url-encoded-path-traversal.md) | Six encoding variants (%2f, %252f, %c0%af, ....//); platform target files |
| [write-path-traversal-to-rce-cheatsheet.md](references/write-path-traversal-to-rce-cheatsheet.md) | Framework-by-framework write-to-RCE decision tree (7 frameworks) |

### Encoding and Parameter Bypasses
| Reference | Covers |
|-----------|--------|
| [path-traversal-json-encoded-param-crm.md](references/path-traversal-json-encoded-param-crm.md) | JSON body traversal; mixed-separator + null byte winning payload |
| [base64-path-traversal-to-rce.md](references/base64-path-traversal-to-rce.md) | Base64-obfuscated path → confirm LFI → chain with upload for RCE |

### Proxy / ACL / Filter Bypasses
| Reference | Covers |
|-----------|--------|
| [proxy-acl-path-normalization-bypass.md](references/proxy-acl-path-normalization-bypass.md) | `..;/` Nginx→Tomcat, Jira prefix bypass, GoAnywhere /a/../ bypass |
| [alternative-separator-traversal-bypass.md](references/alternative-separator-traversal-bypass.md) | F5 BIG-IP ..;/, Nginx alias, Node UNC device-name, Jolokia !, Cisco ASA |
| [iis-aspnet-traversal-filter-bypass.md](references/iis-aspnet-traversal-filter-bypass.md) | IIS .+. filter bypass → web.config → Azure Key Vault credential chain |
| [waf-bypass-origin-ip-lucee-error-mapping-lfi.md](references/waf-bypass-origin-ip-lucee-error-mapping-lfi.md) | Censys origin IP discovery → Lucee admin LFI via error template field |

### Platform-Specific Read Techniques
| Reference | Covers |
|-----------|--------|
| [aspnet-cookieless-session-source-disclosure.md](references/aspnet-cookieless-session-source-disclosure.md) | IIS 8.3 short filename + cookieless session → .aspx source/DLL read |
| [java-webinf-protected-file-disclosure.md](references/java-webinf-protected-file-disclosure.md) | Payara ../WEB-INF/ bypass, triple-slash normalization, mobile file API RCE |
| [dotnet-path-handling-traversal.md](references/dotnet-path-handling-traversal.md) | Path.Combine() absolute path injection; CSLA.NET null-byte DLL load |
| [coldfusion-cfclient-deserialization-lfi-rce.md](references/coldfusion-cfclient-deserialization-lfi-rce.md) | ColdFusion CVE-2023-26360 _cfclient classname traversal → password.properties |
| [vmware-esxi-unauthenticated-absolute-path-lfi.md](references/vmware-esxi-unauthenticated-absolute-path-lfi.md) | ESXi /eam/vib unauthenticated absolute-path LFI; rui.key / shadow |
| [grafana-plugin-markdown-path-traversal-arbitrary-md-read.md](references/grafana-plugin-markdown-path-traversal-arbitrary-md-read.md) | Grafana %2f bypass of filepath.Join; viewer-role .md file read |
| [libcurl-sftp-and-file-scheme-traversal.md](references/libcurl-sftp-and-file-scheme-traversal.md) | libcurl SFTP QUOTE path traversal; file:// scheme LFI/SSRF |
| [redirect-auth-bypass-dirbrute-lfi.md](references/redirect-auth-bypass-dirbrute-lfi.md) | ffuf redirect-code filtering to discover auth-exempt paths with LFI |
| [embedded-firmware-cgi-path-traversal.md](references/embedded-firmware-cgi-path-traversal.md) | Firmware CGI traversal: black-box fuzzing, ZIP symlink, Ghidra static analysis |

### File Write to RCE Chains
| Reference | Covers |
|-----------|--------|
| [file-write-traversal-rce-autoload.md](references/file-write-traversal-rce-autoload.md) | OS auto-load RCE: crontab, udev, ld.so.preload, Python .pth, Windows LNK |
| [archive-extraction-path-traversal.md](references/archive-extraction-path-traversal.md) | Zip Slip; Windows backslash bypass; PHP Path::clean() misconception |
| [desktop-agent-file-write-traversal-rce.md](references/desktop-agent-file-write-traversal-rce.md) | Two-step upload-then-place → SYSTEM file write → DLL hijacking |
| [webdav-pin-bruteforce-traversal-webshell-rce.md](references/webdav-pin-bruteforce-traversal-webshell-rce.md) | WebDAV 6-digit PIN brute + traversal + JSP webshell; Cloudflare symlink variant |
| [document-generation-traversal-unc-rce-auth-bypass.md](references/document-generation-traversal-unc-rce-auth-bypass.md) | Document server traversal + getRequestURI() auth bypass + UNC/LibreOffice RCE |
| [document-assembly-yaml-traversal-ssti-rce.md](references/document-assembly-yaml-traversal-ssti-rce.md) | YAML interview path traversal → upload → Jinja2 SSTI RCE (CVE-2024-27292) |
| [iis-aspx-cache-hijack-stealthy-webshell-apppool-escape.md](references/iis-aspx-cache-hijack-stealthy-webshell-apppool-escape.md) | ASP.NET cache backdoor DLL; evades webshell scanners and file monitoring |
| [path-traversal-to-rce-via-file-api-shell-upload.md](references/path-traversal-to-rce-via-file-api-shell-upload.md) | Mobile cloud file API read→write pivot; PHP webshell upload |
| [wiki-rest-endpoint-traversal-admin-escalation-rce.md](references/wiki-rest-endpoint-traversal-admin-escalation-rce.md) | Wiki REST traversal → AdminGroup displacement → mail program RCE |
| [php-pdf-viewer-traversal-to-db-takeover.md](references/php-pdf-viewer-traversal-to-db-takeover.md) | PHP readfile() traversal; error path disclosure + waymore → DB creds |

### Advanced Chains and Specialized Contexts
| Reference | Covers |
|-----------|--------|
| [dual-parser-inconsistency-traversal.md](references/dual-parser-inconsistency-traversal.md) | YAML !binary tag differential (Ruby/Go); SVG XInclude URL parser mismatch |
| [constrained-traversal-import-symlink-lfi-chain.md](references/constrained-traversal-import-symlink-lfi-chain.md) | Extension-constrained traversal + import symlink persistence two-bug chain |
| [android-path-traversal.md](references/android-path-traversal.md) | Android attachment write traversal; Uri.getLastPathSegment() → Play Core RCE |
| [ai-ml-platform-path-traversal.md](references/ai-ml-platform-path-traversal.md) | AI/ML model API path parameter; training log exfiltration channel |
| [microservice-api-path-traversal-oauth-token-theft.md](references/microservice-api-path-traversal-oauth-token-theft.md) | API gateway path traversal to internal endpoint; %23 fragment truncation |
| [unauthenticated-image-param-lfi-smb-coercion.md](references/unauthenticated-image-param-lfi-smb-coercion.md) | Dual-mode: LFI + UNC path SMB coercion for NTLMv2 hash theft |
| [multitenant-write-traversal-cdn-js-overwrite.md](references/multitenant-write-traversal-cdn-js-overwrite.md) | SaaS tenant isolation bypass; overwrite CDN JS → supply chain XSS |
| [developer-tooling-traversal.md](references/developer-tooling-traversal.md) | Schema/code-generator output path traversal; SAST API cross-repo leak |
| [ipfs-fuse-mount-symlink-traversal-arbitrary-file-read.md](references/ipfs-fuse-mount-symlink-traversal-arbitrary-file-read.md) | Supply-side IPFS symlink traversal via FUSE mount |

### Standards & Specifications

| Reference | Covers |
|-----------|--------|
| [rfc3986-uri-syntax.md](references/rfc3986-uri-syntax.md) | URI Generic Syntax — dot-segment normalization, percent-encoding, path parsing rules |

## Resources

- **Payload wordlists:** `references/wordlists/` — 4 wordlists: standard traversal payloads, deep traversal sequences, DotDotPwn payloads, exotic encoding variants (8-level deep)

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
