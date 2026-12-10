---
name: utilities-browser
description: Visual verification + browser automation via chrome-devtools CLI. Headless or headed Chrome. USE WHEN browser, screenshot, debug web, verify UI, troubleshoot frontend, browse website, review stories, run stories, web automation.
version: 4.0.0
---

## MANDATORY: Voice Notification (REQUIRED BEFORE ANY ACTION)

**Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..**

**Send notification BEFORE doing anything else when skill invoked.**

1. **Send voice notification** (localhost target — exempt from ccurl chokepoint, raw `curl` here):
   ```bash
   curl -s -X POST http://localhost:8888/notify \
     -H "Content-Type: application/json" \
     -d '{"message": "Running the WORKFLOWNAME workflow in the Browser skill to ACTION"}' \
     > /dev/null 2>&1 &
   ```

2. **Output text notification**:
   ```
   Running the **WorkflowName** workflow in the **Browser** skill to ACTION...
   ```

**Not optional. Run curl immediately on skill invocation.**

# Browser v4.0.0 — CLI-First Browser Automation

**`chrome-devtools` CLI first. Agents only when reasoning needed. Stories and Recipes for composable automation.**

The `chrome-devtools` binary is provided by the `chrome-devtools-mcp` npm package, used here as a daemon (NOT as a Claude Code MCP plugin). All commands run via the `Bash` tool. See `${CLAUDE_PLUGIN_ROOT}/skills/chrome-devtools-cli/SKILL.md` for the full command reference.

---

## Workflow Routing (READ FIRST)

| Trigger Words | Workflow | What It Does |
|--------------|----------|-------------|
| "review stories", "run stories", "ui review", "validate stories" | `procedures/ReviewStories.md` | Fan out YAML stories to parallel UIReviewers |
| "automate", "recipe", "template", or recipe name | `procedures/Automate.md` | Load and execute parameterized recipe template |
| "update", "check version" | `procedures/Update.md` | Verify browser tools current and working |

If request matches trigger, route to workflow. Else, use decision tree below.

---

## CLI-First Decision Tree

Every browser task enters tree. Pick FIRST match:

| Task | Tool | Time | Tokens | Cost |
|------|------|------|--------|------|
| **Multi-step interaction** (navigate, click, fill, assert) | `chrome-devtools` CLI | ~3s | 0 | Free |
| **Screenshot URL** | `chrome-devtools new_page <url>` + `chrome-devtools take_screenshot --filePath <file>` | ~2s | 0 | Free |
| **Save page as PDF** | Headless Chrome `--print-to-pdf` (chrome-devtools has no PDF tool) | ~2s | 0 | Free |
| **Dump page HTML** | Headless Chrome `--dump-dom <url>` | ~1s | 0 | Free |
| **Check if page loads** | `ccurl recon HEAD <url>` (parse `status` from JSON) | <1s | 0 | Free |
| **Verify after code change** | `chrome-devtools take_screenshot --filePath <file>` + Read | ~3s | 0 | Free |
| **Extract text content** | `chrome-devtools take_snapshot` | ~2s | 0 | Free |
| **AI-driven multi-step interaction** (needs reasoning) | BrowserAgent | ~30s | ~30K | ~$0.09 |
| **Structured test validation** (user stories with assertions) | UIReviewer | ~30s | ~30K | ~$0.09 |
| **Parallel page checks** (8+ pages) | Multiple BrowserAgents | ~30s | ~30K each | Scales |
| **Authenticated session** (SSO, cookies, extensions) | Headed Chrome via `claude --chrome` | ~6s | 0 | Free |

**Rule:** `chrome-devtools` handles most multi-step work FREE. BrowserAgent costs 30K tokens — pay only when needing AI decision-making about what to click/type next.

---

## Philosophy

Browser automation should use standard CLI tools, not custom code. The `chrome-devtools` CLI provides a persistent daemon, accessibility snapshots with element UIDs, and tool sub-commands for every interaction primitive. BrowserAgent provides AI reasoning for complex tasks. No custom code to maintain.

**Headless by default.** All automation runs headless. When user says "show me", open the URL in their preferred browser:

```bash
open -a "$BROWSER" "<url>"  # BROWSER from tech stack prefs
```

---

## Tier 1: chrome-devtools CLI (Primary Tool — Zero Tokens)

The `chrome-devtools` daemon launches once and survives across commands. All commands share state (selected page, snapshot UIDs, console buffer). Single-daemon-per-user; multiple pages via `new_page` / `select_page`.

> **OpenHunt VM:** daemon is already managed by `systemd` unit `openhunt-chrome-devtools` (launched by `setupOpenHunt.sh` with profile-aware flags: `--executablePath '/usr/bin/google-chrome'` + Caido proxy + Profile 1 + daemon `--headless`). DO NOT relaunch — issue tool commands against the running daemon. If you must restart, use the canonical launch in [browser-session SKILL.md](../browser-session/SKILL.md#launch-configuration); a bare `chrome-devtools start` drops profile + extensions and breaks confirmation workflows.

### Daemon Lifecycle (CRITICAL)

```bash
# 1. START the daemon (idempotent — `start` restarts if already running).
#    Dev-machine example ONLY (no Profile 1 — dev box has no hunt profile/proxy).
#    OpenHunt VM: NEVER run this — systemd owns the daemon with Profile 1 + Caido proxy + daemon --headless.
#    OpenHunt restart → canonical launch in browser-session SKILL.md, never bare start.
chrome-devtools start --headless false

# 2. WORK — navigate, snapshot, click, fill, screenshot, etc.
chrome-devtools new_page "https://example.com"
chrome-devtools take_snapshot
chrome-devtools click "1_4"
chrome-devtools fill "1_7" "hello"
chrome-devtools take_screenshot --filePath /tmp/shot.png

# 3. CLOSE PAGE when done with that page (the daemon stays alive).
chrome-devtools close_page 1

# 4. STOP the daemon at end of work session (optional — survives idle).
chrome-devtools stop
```

**No close_page = orphaned tab consuming memory. No stop = daemon stays in user runtime dir until reboot (usually fine).**

### Core Commands

```bash
# Navigation
chrome-devtools new_page <url>                          # Open URL in a new page
chrome-devtools navigate_page --url <url>               # Navigate the selected page
chrome-devtools list_pages                              # List open pages with index + selection
chrome-devtools select_page <idx>                       # Switch focus to a different page

# Inspection (zero tokens — machine-readable)
chrome-devtools take_snapshot                           # Accessibility tree with UIDs
chrome-devtools take_screenshot --filePath <path>       # Visual capture
chrome-devtools take_screenshot --fullPage true --filePath <path>  # Full-page capture
chrome-devtools list_console_messages                   # Console output
chrome-devtools list_network_requests                   # Network activity

# Interaction (use UIDs from snapshot, e.g. 1_4)
chrome-devtools click <uid>                             # Click element by UID
chrome-devtools fill <uid> "<value>"                    # Fill input or select option by UID
chrome-devtools type_text "<text>"                      # Type text into focused input
chrome-devtools press_key "<key>"                       # Press key (Enter, Tab, Control+A, etc.)
chrome-devtools hover <uid>                             # Hover over element
chrome-devtools handle_dialog accept                    # Accept JS dialog (alert/confirm/prompt)

# JavaScript
chrome-devtools evaluate_script "() => document.title"  # Execute JavaScript on the page

# Page lifecycle
chrome-devtools close_page <idx>                        # Close a single page
chrome-devtools stop                                    # Stop the daemon (terminates all pages)
```

### UID-Based Interaction Pattern

`take_snapshot` returns the accessibility tree where each interactive element has a UID (e.g. `1_4`, `1_12`). Use UIDs for reliable interaction:

```bash
# 1. Get page structure
chrome-devtools take_snapshot
# Output:
#   uid=1_0 RootWebArea "Login" url="https://example.com/login"
#     uid=1_3 textbox "Email"
#     uid=1_5 textbox "Password"
#     uid=1_7 button "Sign In"

# 2. Interact using UIDs
chrome-devtools fill "1_3" "user@example.com"
chrome-devtools fill "1_5" "password123"
chrome-devtools click "1_7"

# 3. Verify result
chrome-devtools take_snapshot  # Check new page state
```

### Multiple Pages, Single Daemon

The daemon manages many pages but only one is the active focus at a time. Use `new_page` for new tabs and `select_page` to switch:

```bash
chrome-devtools new_page "http://localhost:3000/page-a"   # opens and selects
chrome-devtools new_page "http://localhost:3000/page-b"   # opens and selects
chrome-devtools list_pages                                 # shows both, marks selected
chrome-devtools select_page 1                              # focus page index 1
```

For genuinely **isolated** parallel sessions (cookies, storage, JS state), spawn separate `BrowserAgent` invocations — each agent gets its own daemon scope through Task isolation.

### Daemon Launch Flags (set once at `chrome-devtools start`)

| Flag | Purpose |
|------|---------|
| `--executablePath '/usr/bin/google-chrome'` (daemon flag) | Pin the Chrome binary (OpenHunt: beta-149 symlink). Without it Puppeteer defaults to channel `stable` → `/opt/google/chrome/chrome` (not installed) → every navigate fails. |
| `--headless` (daemon flag) | mcp 1.1.1: sets headless; Puppeteer then injects `--headless=new` into Chrome. NEVER `--chromeArg='--headless=new'` — chromeArg headless leaves Puppeteer headful → "Missing X server", CDP nav fails. |
| `--categoryExtensions=true` (daemon flag) | REQUIRED to keep extensions. Puppeteer adds `--enable-unsafe-extension-debugging` when set, ELSE `--disable-extensions` unconditionally → CapSolver + emulation-helper ext off. |
| `--isolated` | Ephemeral user-data-dir. **MUTEX with `--userDataDir`** — using both silently drops the profile. OpenHunt omits `--isolated`. |
| `--userDataDir '<root>'` | Persistent profile root (OpenHunt: `${HOME}/.config/google-chrome-beta-hunt` — NON-default lean copy of Profile 1; Chrome 136+ blocks remote debugging on the channel's default dir → CDP pipe hang). Pair with `--chromeArg='--profile-directory=<name>'`. |
| `--proxyServer '<url>'` | Route Chrome traffic through a proxy (e.g. Caido at `http://127.0.0.1:8080`) |
| `--chromeArg='--<flag>=<value>'` | Forward ONE flag to Chrome per occurrence. Repeat for additional flags. **Must use `=` form**. Examples: `--chromeArg='--proxy-bypass-list=<-loopback>'`, `--chromeArg='--profile-directory=Profile 1'`. |
| `--no-usage-statistics` | Disable Google usage telemetry |

Canonical OpenHunt launch: see [browser-session SKILL.md](../browser-session/SKILL.md#launch-configuration).

### Viewport / Emulation (per-page, after start)

```bash
chrome-devtools resize_page 1440 900
chrome-devtools emulate --viewport "1920x1080"
chrome-devtools emulate --userAgent "Mozilla/5.0 ..."
chrome-devtools emulate --colorScheme "dark"
```

---

## Tier 1b: One-Shot Patterns

For simple one-shot ops where no follow-up interaction is needed:

```bash
# Screenshot a URL (open page, capture, close)
chrome-devtools new_page "https://example.com"
chrome-devtools take_screenshot --filePath /tmp/screenshot.png
chrome-devtools close_page 1

# Full-page capture
chrome-devtools new_page "https://example.com"
chrome-devtools take_screenshot --fullPage true --format jpeg --quality 80 --filePath /tmp/full.jpg
chrome-devtools close_page 1

# Wait briefly for network to settle, then capture
chrome-devtools new_page "https://example.com"
sleep 3
chrome-devtools take_screenshot --filePath /tmp/loaded.png
chrome-devtools close_page 1
```

### Chrome Headless CLI (PDF + DOM dump — gaps in chrome-devtools)

`chrome-devtools` has no built-in PDF print or raw DOM dump. For those, fall back to Chrome direct:

```bash
# Dump DOM (raw HTML)
google-chrome --headless=new --dump-dom "https://example.com"

# Print to PDF
google-chrome --headless=new --print-to-pdf=/tmp/page.pdf "https://example.com"

# Standalone screenshot (no daemon)
google-chrome --headless=new --screenshot=/tmp/chrome-shot.png "https://example.com"
```

On macOS the binary path is `"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"`.

### Quick Checks

```bash
# Does page load? Status code?
ccurl recon HEAD "https://example.com" \
  | python3 -c 'import json,sys; d=json.load(sys.stdin); s=int(d.get("status") or 0); print("UP" if 200<=s<400 else "DOWN", s)'

# Page title extraction (-i not needed — body of GET)
ccurl recon GET "https://example.com" -- -o - \
  | grep -o '<title>[^<]*</title>'
```

### VERIFY Phase (CLI-First Pattern)

Mandatory verification loop for web dev:

```
1. Make code change
2. Build
3. chrome-devtools new_page <url>
4. chrome-devtools take_screenshot --filePath /tmp/verify.png
5. Read /tmp/verify.png (visual inspection via Read tool)
6. If defect → fix → go to step 2
7. If clean → chrome-devtools close_page 1 → report with screenshot evidence
```

**Replaces old pattern of spawning BrowserAgent for every verification.** BrowserAgent verification only needed when agent must check console errors, network requests, AND interact with page — not for simple visual checks.

---

## Tier 2: BrowserAgent & UIReviewer (When AI Reasoning Needed)

For tasks needing AI decision-making about next action. Both agents use the `chrome-devtools` CLI internally.

**When to use BrowserAgent:**
- Complex flows needing page inspection to decide next action
- Combined check: screenshot + console errors + network requests + diagnosis
- Adaptive navigation (SPAs, dynamic content)

**When to use UIReviewer:**
- Structured user story validation with defined steps and assertions
- Parallel test execution (one UIReviewer per story)

**Agent definitions:** `~/.claude/agents/BrowserAgent.md` and `~/.claude/agents/UIReviewer.md`

**Usage:**

```
# Multi-step interaction needing AI reasoning (worth 30K token cost)
Task(subagent_type="BrowserAgent", prompt="
  Navigate to http://localhost:3000/login.
  Type 'admin' into username field.
  Type 'password' into password field.
  Click 'Sign In'.
  Wait for dashboard load.
  Take screenshot.
  Check console for errors.
  Report: screenshot path, errors, dashboard content summary.
")

# Structured test validation
Task(subagent_type="UIReviewer", prompt="
  URL: http://localhost:3000.
  Steps: 1. Click 'Blog'. 2. Assert: blog listing visible. 3. Click first article. 4. Assert: article content visible.
")

# Parallel verification (8 pages at once)
Task(subagent_type="BrowserAgent", prompt="Check http://localhost:3000/page1")
Task(subagent_type="BrowserAgent", prompt="Check http://localhost:3000/page2")
```

---

## Tier 3: Headed Chrome (Authenticated Sessions)

For tasks needing your logged-in browser state, extensions, or cookies.

**How it works:** Claude Code's `--chrome` flag connects to your actual Chrome browser. Single session, not parallelizable, but has access to all cookies, sessions, extensions.

**When to use:**
- Sites needing login you can't easily replicate (SSO, 2FA)
- Tasks needing browser extensions (Claude extension, password managers)
- Shopping, booking, account management
- Any task where "use my Chrome" makes sense

**Usage:**
```bash
# Proper way: launch Claude Code with Chrome integration
claude --chrome
```

**Mid-session workaround** (need headed Chrome without restart):
```bash
# Launch Chrome with remote debugging on your profile, then point chrome-devtools at it
google-chrome \
  --remote-debugging-port=9222 \
  --user-data-dir="$HOME/.config/google-chrome" \
  --profile-directory="Default" \
  --no-first-run \
  "<url>" &

chrome-devtools start --browserUrl http://127.0.0.1:9222
```

**Limits:**
- Single session only (bound to physical browser)
- NOT parallelizable
- Visible browser window required
- Dev/desktop ONLY (`claude --chrome` personal-browser path, `--profile-directory=Default`). NOT the OpenHunt hunt daemon — that path requires Profile 1 + Caido proxy + daemon `--headless` (see browser-session SKILL.md).

---

## Accessibility Snapshots (Token-Efficient Browsing)

`chrome-devtools take_snapshot` returns a structured accessibility tree. This is:
- **Zero tokens** — runs as CLI command, no AI needed
- **Machine-readable** — elements have UIDs you can click/fill directly
- **Better for content extraction** — structured text, not pixels

Use snapshots when reading page content or interacting with elements. Use screenshots for visual verification.

---

## Debugging Workflow

**Scenario: "Why isn't user list loading?"**

**Step 1 (CLI — free):**
```bash
# Quick check: does page load at all?
ccurl recon HEAD "http://myapp.com/users" | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"])'

# Visual + structural check
chrome-devtools new_page "http://myapp.com/users"
chrome-devtools take_screenshot --filePath /tmp/debug.png
chrome-devtools take_snapshot           # page structure
chrome-devtools list_console_messages   # JS errors
chrome-devtools list_network_requests   # failed XHR/fetch
chrome-devtools close_page 1
```

**Step 2 (only if CLI insufficient — 30K tokens):**
```
Task(subagent_type="BrowserAgent", prompt="
  Navigate to http://myapp.com/users.
  Take screenshot.
  Check console for errors.
  Check network requests for failed calls (4xx, 5xx).
  Summarize: working, broken.
")
```

---

---

## Stories — YAML User Story Validation

Define user stories in YAML and validate in parallel with UIReviewer agents.

**Directory:** `stories/`

```yaml
name: App Name
url: https://example.com
stories:
  - name: Story name
    steps:
      - action: click
        target: "LLM-readable description"
    assertions:
      - type: snapshot_contains
        text: "expected text"
```

Run: `"review stories"` or `"run stories in HackerNews.yaml"`

See `stories/README.md` for full format docs.

---

## Recipes — Parameterized Workflow Templates

Reusable Markdown templates with `{PROMPT}` injection and frontmatter defaults.

**Directory:** `recipes/`

| Recipe | Description | Tool |
|--------|-------------|------|
| `SummarizePage.md` | Navigate to URL, extract content summary | BrowserAgent |
| `ScreenshotCompare.md` | Before/after screenshot comparison | chrome-devtools |
| `FormFill.md` | Fill form fields with provided data | chrome-devtools |

Run: `"automate SummarizePage for https://example.com"`

See `recipes/README.md` for full format docs.

---

**Last Updated:** 2026-05-09

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
