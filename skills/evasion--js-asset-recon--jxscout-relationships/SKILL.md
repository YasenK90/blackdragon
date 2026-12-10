---
name: jxscout-relationships
description: "Query jxscout asset relationships — JS files + iframes page loads, lazy chunks, reversed source maps. Use for mapping client-side attack surface, tracing JS connections, finding pages loading script, asset dependency chains."
---

# jxscout Asset Relationships

> **Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed.**

jxscout tracks how web assets relate: which JS files an HTML page loads, which iframes embedded, which chunks discovered from a script, which source maps reversed. Use these commands to map attack surface of specific page or trace how assets connect.

## Prerequisites

`JXSCOUT_PROJECT_NAME` env var must be set. All commands use `jxscout-pro-v2 -c` (client mode).

## Commands

### Get JS files loaded by a page

```bash
jxscout-pro-v2 -c get-loaded-js-files <url_or_path> [--include-reversed-sources] [--json]
```

Lists all JS files loaded by HTML page. Pass either URL or local file path.

- `--include-reversed-sources` -- also include file paths of reversed source map files
- `--json` -- structured output with `js_files` and optionally `reversed_sources` arrays

Useful for scoping analysis to JS that runs on specific page, rather than searching entire project.

### Get loader page for a JS file

```bash
jxscout-pro-v2 -c get-js-file-loader-page <url_or_path> [--json]
```

Returns HTML page(s) that load given JS file. Reverse of `get-loaded-js-files`. Pass either URL or local file path of JS file.

Also works with reversed source files -- follows chain (reversed source -> source map -> JS file) to find pages loading original JS file the reversed source was extracted from.

- `--json` -- structured output with `loader_pages` array

Useful for impact assessment: given JS file with vuln or interesting code, find which pages affected.

### Get iframes loaded by a page

```bash
jxscout-pro-v2 -c get-loaded-iframes <url_or_path> [--json]
```

Lists all iframes embedded by HTML page. Relevant for:
- **postMessage analysis**: iframes are common postMessage targets and sources
- **Cross-origin interactions**: understanding which origins are framed
- **Clickjacking assessment**: identifying framed content

## Workflow

1. **Start with a page**: use `get-loaded-js-files` to see what JS runs on specific page
2. **Check iframes**: use `get-loaded-iframes` to understand cross-origin framing
3. **Follow the chain**: reversed sources often have more readable code -- check those for sensitive logic
4. **Trace back to pages**: use `get-js-file-loader-page` to find which pages load specific JS file or reversed source -- useful when finding something interesting and need to know affected pages

## Use cases

- **Scoping analysis to a page**: instead of searching entire project, find exactly which JS files power specific page and focus review there
- **Finding hidden code**: lazy-loaded chunks often contain admin panels, internal tools, feature-flagged code not loaded by default
- **postMessage research**: mapping which iframes a page loads helps ID cross-origin messaging patterns
- **Understanding dependencies**: tracing which pages load vulnerable script helps assess impact
- **Impact assessment**: given JS file or reversed source with finding, use `get-js-file-loader-page` to determine affected pages and prioritize accordingly

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
