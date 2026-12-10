---
name: account-provisioner
description: "Register test accounts on target web apps for authenticated testing. Identity gen, registration, email verify via openhunt mail, TOTP/MFA enroll, save creds to ${user_config.workspace}/config/credentials.json. Triggers: register account, sign up."
tags: [worker]
---

# Account Setup — Register Test Accounts for Authenticated Testing

Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..

One job: **create working accounts on target application and save valid credentials for reuse.**

No vuln testing. No finding logging. Register, verify, store, done.

---

## Pre-Flight

Before starting, determine:

1. **Program platform** — Bugcrowd or HackerOne? Determines email domain.
2. **Program policy** — permits researcher accounts? Check `${user_config.workspace}/config/program-policy.json` (rules of engagement, special instructions), `${user_config.workspace}/config/program-constraints.md` (program constraints), or scope page.
3. **Registration type** — what verification does target require? (email link, email OTP, SMS OTP, TOTP enrollment, none)
4. **Existing credentials** — check if `${user_config.workspace}/config/credentials.json` already has accounts for target. If so, verify they work before creating new ones. **If at least one working account exists AND no public registration page was discovered**, jump to "Fallback: Referral / Invite from Existing Account" — most SaaS apps expose invite/referral features post-login that mint new accounts without a public signup form.
5. **Account roles needed** — what roles does test plan require? (free, pro, admin, member, owner)
6. **Identity SDK / framework** — inspect registration page source and network traffic before touching form:
   - Gigya / SAP Customer Data Cloud (`gigya.js`, `*.gigya.com`, `window.gigya`, `apiKey=...` in requests) → **DOM fill silently fails.** Use JS API flow in `references/gigya-sap-cdc.md`.
   - Auth0 (`auth0.js`, `*.auth0.com`, Lock widget) → use Lock or Universal Login flow.
   - Firebase Auth, AWS Cognito, Okta — each has own SDK; check for SDK-specific APIs before DOM fill.
   - Plain HTML form → standard `fill_form` + submit works.

   If SDK unfamiliar, spend 2 minutes on detection before committing — silent failure wastes more time than identifying framework upfront.

---

## Step 1: Generate a Synthetic Identity

Email addresses MUST use OpenHunt-controlled domains. Verification mail for all of them is readable via `openhunt mail` (the connected Nylas mailbox).

### Email Format

`{username}` is your bug-bounty platform username, derived from the research handle you set with `openhunt new` (stored in `${user_config.workspace}/config/compliance-headers.json` as the research-identity header value — e.g. `Bugcrowd-jsmith` → `jsmith`). A leading `Platform-` prefix is stripped; whatever remains is the email local-part.

| Platform | Email Format | Example |
|---|---|---|
| Bugcrowd | `{username}+{alias}{usertype}{n}@bugcrowdninja.com` | `jsmith+newrelicfree1@bugcrowdninja.com` |
| HackerOne | `{username}+{alias}{usertype}{n}@wearehackerone.com` | `jsmith+newrelicfree1@wearehackerone.com` |
| Intigriti | `{username}+{alias}{usertype}{n}@intigriti.me` | `jsmith+newrelicfree1@intigriti.me` |
| YesWeHack | **Fixed:** `openhunt-ywh-22bfe59542b74d64@yeswehack.ninja` | Always this exact address |
| Unknown/direct | `{username}@bugcrowdninja.com` | (no `+tag`, mail still routes to `bugcrowd`) |

Do not invent email addresses or domains beyond the formats in the table above. Known platform local parts (`hackerone`, `bugcrowd`, `intigriti`, `yeswehack`) route into matching folders when the sender classifier recognizes the platform; otherwise mail lands in `inbox-unprocessed/`.

| Component | Valid Values | Example |
|-----------|-------------|---------|
| `{alias}` | First segment of program URL slug (before first hyphen), lowercase | `newrelic` from `newrelic-mbb-og-public` |
| `{usertype}` | `free`, `pro`, `admin`, `member` | `free` |
| `{n}` | Sequential integer | `1`, `2`, `3` |

**Invalid patterns (NEVER use)**:
- `{alias}user{n}` — "user" not valid usertype
- `openhunt-test@domain` — no `+` subaddress
- Any email whose local-part is not your `{username}` (from the research handle) followed by `+` (Bugcrowd/HackerOne/Intigriti)
- Any email other than fixed alias for YesWeHack

### Identity Fields

Generate these per account:

```python
import json, random, re, string

# YesWeHack uses a single fixed email alias — no +tag subaddressing
YESWEHACK_EMAIL = "openhunt-ywh-22bfe59542b74d64@yeswehack.ninja"

def research_username():
    """Researcher's platform username — the email local-part for provisioned accounts.

    Sourced from the research handle set via `openhunt new` (stored as the
    research-identity header value in compliance-headers.json, e.g. "Bugcrowd-jsmith").
    A leading "<Platform>-" is stripped to yield the bare username ("jsmith").
    Falls back to "research" when no handle is configured.
    """
    chf = "${user_config.workspace}/config/compliance-headers.json"
    handle = ""
    try:
        d = json.load(open(chf))
        # research-identity header = the sole non-User-Agent key (matches the web app)
        handle = next((v for k, v in d.items() if k.lower() != "user-agent"), "").strip()
    except Exception:
        handle = ""
    m = re.match(r'(?:bugcrowd|hackerone|intigriti|yeswehack)-(.+)$', handle, re.I)
    return (m.group(1) if m else handle) or "research"

def generate_identity(program_url, platform, user_type="free", user_n=1):
    """
    Generate identity using program URL slug for alias.

    program_url: e.g., "https://bugcrowd.com/engagements/newrelic-mbb-og-public"
    platform: "bugcrowd", "hackerone", "intigriti", or "yeswehack"
    user_type: "free", "pro", "admin", "member"
    user_n: sequential number
    """
    # YesWeHack: always use the fixed alias, ignore slug/usertype/n
    if platform == "yeswehack":
        return {
            "email": YESWEHACK_EMAIL,
            "username": f"BugBounty-openhunt",
            "password": ''.join(random.SystemRandom().choice(
                string.ascii_letters + string.digits + "!@#$%^&*"
            ) for _ in range(24)),
            "display_name": f"BugBounty-openhunt",
        }

    DOMAINS = {
        "bugcrowd": "bugcrowdninja.com",
        "hackerone": "wearehackerone.com",
        "intigriti": "intigriti.me",
    }
    domain = DOMAINS.get(platform, "bugcrowdninja.com")
    prefix = research_username()  # researcher's handle from `openhunt new` (not a fixed slug)

    # Extract alias from program URL slug: "newrelic-mbb-og-public" → "newrelic"
    slug = program_url.rstrip('/').split('/')[-1]  # "newrelic-mbb-og-public"
    alias = slug.split('-')[0]  # "newrelic"

    return {
        "email": f"{prefix}+{alias}{user_type}{user_n}@{domain}",
        "username": f"BugBounty-openhunt",
        "password": ''.join(random.SystemRandom().choice(
            string.ascii_letters + string.digits + "!@#$%^&*"
        ) for _ in range(24)),  # 24 chars, strong
        "display_name": f"BugBounty-openhunt",
    }
```

---

## Step 2: Submit the Registration Form

Use Chrome DevTools or cURL through Caido. Prefer Chrome DevTools for JS-heavy SPAs — but **first identify identity framework** (see Pre-Flight step 6). Wrong tool = silent failure.

### Via Chrome DevTools (preferred for plain HTML/React forms)

1. Navigate to registration page
2. Fill form fields using `fill` or `fill_form`
3. Click submit button
4. Wait for response / redirect

### Via Identity SDK's JS API (required for Gigya, etc.)

Some identity SDKs maintain internal registration state model **not** backed by DOM values. `fill_form` and `setNativeValue` update DOM only — SDK submits from own state object, sees empty fields, fails silently with console null-reference error.

Known-affected frameworks:

| Framework | Detection | Approach | Reference |
|---|---|---|---|
| Gigya / SAP Customer Data Cloud | `window.gigya`, `cdns.gigya.com`, `apiKey=<uuid>` in requests | Call `gigya.accounts.initRegistration` → `register` → `finalizeRegistration` via `evaluate_script` | `references/gigya-sap-cdc.md` |
| Auth0 Lock | `window.Auth0Lock`, `*.auth0.com` | Use Lock widget's `signup({email, password})` method | — |
| Firebase Auth | `window.firebase.auth`, `identitytoolkit.googleapis.com` | Call `firebase.auth().createUserWithEmailAndPassword(...)` | — |

General pattern when SDK known:

```javascript
// Via `chrome-devtools evaluate_script`, returning via a promise so we can await
await new Promise(resolve => {
  sdk.someRegisterCall({
    /* fields */
    callback: r => resolve(r)
  });
});
```

**Do not** fall back to DOM fill "to try" — if detection matched, fails silently and burns time.

### Via ccurl through Caido (for API-based registration)

```bash
# Stage body under canonical path (auto-sets Content-Type=application/json)
cat > ${user_config.workspace}/ccurl/body-files/register.json <<'JSON'
{"email":"jsmith+canvauser1@bugcrowdninja.com","password":"<generated>","name":"OpenHunt Canva 1"}
JSON

ccurl api POST "https://target.com/api/v1/register" \
  --body-file ${user_config.workspace}/ccurl/body-files/register.json
```

`api` mode profile injects research headers + browser fingerprint + `Accept: application/json...`. Add custom auth headers (CSRF token, session cookie) via `--header`.

### CAPTCHA Handling

If registration form has CAPTCHA, invoke `captcha-solver` skill before submitting (`${CLAUDE_PLUGIN_ROOT}/skills/captcha-solver/SKILL.md`):

1. **reCAPTCHA v2/v3, Cloudflare Turnstile, Cloudflare Challenge interstitial, AWS WAF** — call `openhunt captcha solve <type> --website-url ... --website-key ...`, inject returned token (form field, cookie, or request body per `captcha-solver/SKILL.md` Step 3), proceed with registration.
2. **Image/text CAPTCHA** — screenshot via Chrome DevTools, solve visually.
3. **Solver failure (exit != 0 after 3 retries, OR target rejects token 3x)** — fire Step 7c MANUAL INTERVENTION webhook with `BLOCKER` set to the solver's reason.

---

## Fallback: Referral / Invite from Existing Account

**When to use**: no public registration page discovered (no `/register`, `/signup`, `/sign-up`, `/join`, `/create-account` on target; passive detections empty; recon agent reports "no self-service registration surface"), but credentials.json has ≥1 working account. Most SaaS apps gate new-user creation behind an authenticated invite/referral surface — exercise it as a registration alternative before reporting BLOCKED.

Field evidence: account-provisioner skipped 2nd-account creation on multiple engagements because public signup absent, even though primary account had working `/settings/team/invite` endpoint. New accounts MUST be attempted via invite/referral before BLOCKED is reported.

### Discovery: Authenticated Invite/Referral Surfaces

After login with existing primary-tester credentials, search common locations:

| Surface class | Common paths / UI labels | Notes |
|---|---|---|
| Team / workspace invite | `/settings/team`, `/settings/members`, `/workspace/members`, `/admin/users/invite`, `/organization/invite` — UI: "Invite member", "Add teammate", "Invite to workspace" | B2B SaaS standard. Often role-aware (member/admin/viewer) — pick role matching test plan. |
| Referral program | `/referrals`, `/refer`, `/invite-friends`, `/account/referrals`, `/settings/referrals` — UI: "Refer a friend", "Earn credits" | Consumer apps. Issues unique referral link or code. |
| Generic invite link | `/invite`, `/account/invite`, `/settings/invitations` — UI: "Send invite", "+ Invite" button in nav | Single-tenant apps. Often email-only with no role selector. |
| Family / household plan | `/account/family`, `/family/invite`, `/plan/members` | Streaming, subscription apps. |
| Beta / waitlist invite | `/beta/invite`, `/invite-codes` | Early-access products. |

Discovery procedure:
1. Read existing `credentials.json`, log in as `primary-tester` via Caido (Step 6 login flow).
2. Walk authenticated UI: settings, account, profile, billing, team/workspace menus. Use Chrome DevTools `take_snapshot` per page to capture link inventory.
3. Search Caido HTTP history for invite-shaped paths:
   ```bash
   caido-client search "req.host.cont:\"<host>\" AND (req.path.cont:\"invite\" OR req.path.cont:\"refer\" OR req.path.cont:\"member\")" --limit 20
   ```
4. Inspect page source for invite-related form action URLs, JS API calls (e.g. `POST /api/v1/team/invitations`), or hidden referral codes embedded in account settings.
5. If multiple surfaces exist, prefer team-invite over referral — referrals often require email round-trip + reward conditions; team-invite usually generates link with `regToken` directly.

### Issue the Invite

Once invite endpoint identified:

1. **Generate target identity** for the new account (Step 1) — `+sluguser2`, `+slugadmin1`, etc. Email domain rules unchanged.
2. **Submit invite** — POST invite endpoint with new account email. Two common shapes:

   **Email-only invite** (recipient completes registration via email link):
   ```bash
   cat > ${user_config.workspace}/ccurl/body-files/invite.json <<'JSON'
   {"email":"jsmith+sluguser2@bugcrowdninja.com","role":"member"}
   JSON

   ccurl api POST "https://target.com/api/v1/team/invitations" \
     --body-file ${user_config.workspace}/ccurl/body-files/invite.json \
     --header "Authorization: Bearer <primary-tester-session-token>"
   ```

   **Link-generating invite** (response contains `invite_url` / `accept_url` / `token`):
   ```bash
   ccurl api POST "https://target.com/api/v1/invites" \
     --body-file ${user_config.workspace}/ccurl/body-files/invite.json \
     --header "Authorization: Bearer <primary-tester-session-token>"
   # Response: {"invite_url":"https://target.com/accept?token=eyJ...", ...}
   ```

3. **Logout** primary-tester (clear cookies / new browser context). Same-session invite-accept may bind invite to existing account, not new one — Caido scope or `chrome-devtools` `new_page` with fresh session works.

### Accept the Invite (Mint New Account)

Two paths depending on invite shape:

**Path A — email-link invite**:
1. Poll `openhunt mail list` (or `openhunt mail search invite`) for the invitation email (subject patterns: "You're invited", "<inviter> invited you to <workspace>", "Join <workspace> on <product>").
2. Extract the accept URL from `openhunt mail read <id>` (grep the decoded body, as in Step 3).
3. Visit accept URL via Chrome DevTools (fresh session) — most invite-accept pages prompt for password + display name without re-asking for email (email is bound to invite token).
4. Fill password + display name from Step 1 identity. Submit.
5. Email is typically pre-verified by virtue of accepting the invite — skip Step 3's separate verification poll unless target explicitly requires it.

**Path B — link-generating invite** (response had `invite_url` in API response):
1. Open `invite_url` in fresh Chrome DevTools session.
2. Complete registration form (password + display name).
3. Pre-verified, proceed.

### Caveats

- **Role attribution**: invitee role determined by inviter at invite time. If test plan needs admin, primary-tester must have admin privilege on workspace to invite admin — most self-signup primary accounts become workspace owner by default, so this usually works.
- **Same-domain restriction**: some workspaces restrict invites to matching email domain (e.g. corporate SSO). `@bugcrowdninja.com` domain may be rejected — if so, log BLOCKED with reason "Invite endpoint rejects external email domain".
- **Invite-limit / billing-gated**: free-tier workspaces sometimes cap invitee count (e.g. "max 3 members on free plan"). If cap hit, log MANUAL INTERVENTION webhook with `BLOCKER="Workspace invite cap reached on free tier"`.
- **Referral-program token gating**: pure referral programs (consumer apps) may require invitee to complete signup-with-payment or complete-N-actions before account activates. If referral does not yield testable account within reasonable time, fall back to MANUAL INTERVENTION.
- **Audit logging**: invite endpoints typically append to workspace audit log visible to primary-tester. This is intended product behavior — record in `onboarding-observations.md` (agent Phase 7) not as a finding.

### Credentials.json: Mark Source

When saving invitee account in Step 5, set `notes` to record provenance:

```json
{
  "label": "secondary-tester",
  "target": "https://target.com",
  "username": "jsmith+sluguser2@bugcrowdninja.com",
  "password": "<generated-password>",
  "otp_secret": null,
  "role": "member",
  "notes": "Created via invite from primary-tester (no public registration surface)"
}
```

This signals downstream skills that account exists only because primary-tester invited it — IDOR / horizontal-access testing still valid, but vertical-privilege tests should consider that invitee role was assigned by inviter not chosen at signup.

---

## Step 3: Email Verification via `openhunt mail`

Verification emails for all OpenHunt registration addresses (`@bugcrowdninja.com`, `@wearehackerone.com`, `@intigriti.me`, `@yeswehack.ninja`) surface in the single connected Nylas mailbox via `openhunt mail` (configure once with `openhunt config`). Identify the right message by its `To:` address (the `+tag` you registered with) and subject. Full reference: `references/email-verification-guide.md`.

### Listing and reading messages

Three subcommands (no per-mailbox argument, no flags): `openhunt mail list [N]` (newest `N` headers, default 15), `openhunt mail read <id>` (full body, HTML auto-converted to text), `openhunt mail search <term>` (subject match). `<id>` is the Nylas message id shown in `[...]`.

```bash
# List newest messages; find the one whose To: matches your registration address
openhunt mail list
openhunt mail list 30            # widen the window

# Or narrow by subject
openhunt mail search verify

# Read the chosen message by its [id]
openhunt mail read <id>
```

### Polling for activation emails

After the registration form is submitted, the verification email may take a few seconds. List, identify the message by its `To:`, then read by `[id]`:

```bash
sleep 10
openhunt mail list              # copy the [id] of the newest message whose To: matches
openhunt mail read <id>
```

If no email after 60 seconds, check:
- Correct email address used?
- Email domain correct for platform?
- Did registration succeed? (check error responses)

### Extracting Activation Content

Read full email output, use judgement to identify activation content. Do NOT rely on URL keyword matching — activation links may use any URL path, often wrapped by email tracking services (SendGrid, Mailchimp, Mailgun) that obscure final destination.

`openhunt mail read <id>` prints the decoded text body (HTML is stripped to text automatically) — read it directly, or pipe it through `grep` to pull URLs (see below).

**How to identify right link:**
- Read email body text around each link for context (e.g., "click here to verify", "reset your password")
- Ignore social media, unsubscribe, privacy policy, company website links
- Activation link may use any path — `/verify`, `/callback`, `/magic`, `/sso`, `/link`, `/confirm`, `/auth`, or opaque paths
- Tracking-wrapped URLs (e.g., `click.sendgrid.net/...`) valid — follow with `-L` (curl follows redirects)

**How to identify OTP codes:**
- Read body for prominently displayed numeric code (typically 4-8 digits)
- Don't rely on grep patterns — some OTPs styled with per-digit HTML elements
- Parsed `openhunt mail read` output renders these correctly as contiguous digits

### Extract URLs safely (no manual copy-paste)

**Never retype or hand-copy activation URLs.** JWT/signed tokens are dense base64 strings; a single corrupted char (e.g. `"payloads"` → `"payloads'"`) produces a generic "invalid activation link" error that wastes an attempt and looks like a different bug.

Always pipe the URL through a variable:

```bash
# read <id> outputs decoded text; grep the verification URL out of it
ACTIVATION_URL=$(openhunt mail read <id> \
  | grep -oiP 'https?://[^\s<>"]+' \
  | grep -iE 'verify|activate|confirm|ticket=' | head -1)

# Then navigate/ccurl with the variable — never the raw string
ccurl web GET "$ACTIVATION_URL" -- -L
```

When using Chrome DevTools `navigate_page`, pass variable value in same step you extracted it — don't narrate URL in chat and type it back.

### Completing Email Verification

- **Activation link** — visit URL via Chrome DevTools or cURL through Caido (using `$ACTIVATION_URL` pattern above)
- **OTP code** — enter code on verification page
- **Magic link** — visit URL to complete login

### When Verification Email Doesn't Arrive (60s+ timeout)

If no matching message within 60 seconds of `openhunt mail list`:

1. **Confirm registration succeeded.** Check HTTP response code and SDK response payload — 200 with `errorCode: 400009` is not success.
2. **Check for framework-specific resend API before re-registering.** Re-registering burns email alias and may trigger "account exists" on second attempt.
   - **Gigya**: call `gigya.accounts.login({loginID, password})`. If returns `errorCode: 206001`, extract `regToken` from response and call `gigya.accounts.resendVerificationCode({regToken})`. See `references/gigya-sap-cdc.md`.
   - **Auth0**: `/api/v2/jobs/verification-email` or Lock widget's "resend" button.
   - **Generic web apps**: look for "resend verification" button on post-registration page, or `POST /api/resend-verification` endpoint in recent HTTP history.
3. **Wait 30 more seconds and re-check.** Some providers (SendGrid, Mailgun) batch and delay.
4. **After 3 resend attempts with no email**, report blocker: `BLOCKED: No verification email for <email> after 3 resend attempts (<total-elapsed>s)`. Don't loop forever.

```bash
# Visit activation link via Caido — web mode injects browser nav headers + research IDs
ccurl web GET "https://target.com/verify?token=abc123..." --header "Cache-Control: max-age=0" -- -L
```

---

## Step 4: MFA / Phone Enrollment (if required)

Some targets require MFA or phone verification after registration. Pick the option matching the prompt.

### Option A: TOTP (authenticator app)

1. Navigate to MFA setup page
2. Extract TOTP secret — look for:
   - QR code (decode `otpauth://` URI — capture the FULL URI, carries digits/period/algorithm)
   - Plaintext Base32 secret displayed alongside QR code
   - "can't scan?" link revealing secret
3. Persist secret immediately so Step 5 + Step 6 can use it (read-modify-write, chmod 600). Run AFTER the account row exists in `credentials.json` (Step 5 creates it; for MFA-at-signup, write the account row first with `otp_secret: null`, then `add`):
   ```bash
   openhunt totp add <label> --uri "otpauth://totp/..."   # preferred — preserves non-default params
   openhunt totp add <label> --secret "<base32>"          # plain Base32, default 6/30/SHA1
   ```
4. Generate enrollment-verify code, submit to the MFA verify endpoint:
   ```bash
   openhunt totp gen <label> | jq -r .code
   ```

`oath-toolkit` (backs `openhunt totp`) is a required dependency — install via `openhunt setup-tools`.

### Option B: SMS / mobile-number verification

Target prompts for a phone number (signup field, SMS-OTP MFA, or post-login mobile challenge) → enroll a configured CrazyTel virtual mobile. Inbound SMS received via CrazyTel through `openhunt sms`.

1. List your account's CrazyTel number(s), then pick one:
   ```bash
   openhunt sms numbers        # {"numbers":[...]} — auto-detected from your CrazyTel API key
   ```
   Empty `numbers` → none available (no API key / none on the account); skip SMS verification (manual-intervention path). Submit the chosen number in the format the form wants — E.164 `+61…`, national (AU) `0…`, or digits-only `61…`.
2. Trigger send. Read the inbound code:
   ```bash
   openhunt sms read latest        # latest 10 inbound across your mobiles, compact {timestamp, did, body}
   ```
   Match the row whose `did` = the number you enrolled, parse the OTP (4-8 digit run) from its newest `body`. Submit to the verify endpoint.
3. Code not arrived → block for the next NEW inbound on the enrolled number, returns extracted `code`:
   ```bash
   openhunt sms wait --did <enrolled-number> --timeout 120 | jq -r .code   # --did the number you enrolled
   ```
4. No code after 120s → Step 7 MANUAL INTERVENTION webhook, `BLOCKER="SMS OTP not received on <enrolled number> after 120s"`.

Numbers share one CrazyTel account/key — one in-flight verification per number; read newest `body` by timestamp for the matching `did`, ignore older codes. No secret to persist (no `otp_secret`); record `"mfa": "sms:<enrolled E.164>"` in the account `notes`.

---

## Step 5: Save Credentials

Save all account credentials to `${user_config.workspace}/config/credentials.json` using format defined by `credential-manager` skill. Cross-ref: credential-manager (`${CLAUDE_PLUGIN_ROOT}/skills/credential-manager/SKILL.md` or `${CLAUDE_PLUGIN_ROOT}/skills/credential-manager/SKILL.md`).

### If No Credential File Exists

Create file with new account:

```json
{
  "program": "<program-slug>",
  "platform": "<bugcrowd|hackerone|intigriti|direct>",
  "accounts": [
    {
      "label": "primary-tester",
      "target": "https://target.com",
      "username": "jsmith+sluguser1@bugcrowdninja.com",
      "password": "<generated-password>",
      "otp_secret": null,
      "role": "free",
      "notes": "Registered via account-setup skill"
    }
  ]
}
```

`otp_secret`: `null` only when account has NO MFA. MFA enrolled in Step 4 → set the Base32 secret here, OR write the row with `otp_secret: null` then `openhunt totp add <label> --uri "otpauth://..."` (persists `otp_secret` + `otp_uri` for non-default params). Never leave an enrolled account at `null` — Step 6 login then fails the MFA gate.

```bash
mkdir -p ${user_config.workspace}/config
chmod 600 ${user_config.workspace}/config/credentials.json
```

### If Credential File Exists

Read existing file, append new account to `accounts` array, write back. Never overwrite existing accounts — add alongside.

### Label Assignment

Assign labels by purpose:

| Account # | Label | Role | Purpose |
|---|---|---|---|
| 1st account | `primary-tester` | `free` or default tier | General testing |
| 2nd account | `secondary-tester` | Same as 1st | IDOR / horizontal access control |
| Admin account | `team-admin` | `admin` | Privilege escalation testing |
| Member account | `team-member` | `member` | Vertical privilege testing |
| Premium account | `pro-tester` | `pro` or `paid` | Premium feature bypass testing |

---

## Step 6: Verify Login Works

After saving credentials, confirm account usable:

1. Attempt log in with saved credentials via Caido
2. Target uses TOTP → `openhunt totp gen <label> | jq -r .code`, submit at the MFA step
3. Confirm successful authenticated response (session cookie, JWT, or 200 on protected page)
4. If login fails, troubleshoot:
   - Account activated? Re-check email verification
   - Password recorded correctly?
   - TOTP required but not enrolled?

If login fails after troubleshooting due to factors outside this skill's control (MFA secret not provisioned, mobile-number gate, KYC document upload, region/IP block, role-elevation needed, etc.), proceed to Step 7 and send a **MANUAL INTERVENTION** notification — do not loop indefinitely.

---

## Step 7: Discord Notification (MANDATORY)

Every account-setup run MUST end with exactly one Discord webhook notification per account, sent via the account-provisioner webhook URL — resolves `DISCORD_WEBHOOK_ACCOUNT_PROVISIONER`, falling back to `DISCORD_WEBHOOK_URL` when unset/empty:

```
WEBHOOK="${DISCORD_WEBHOOK_ACCOUNT_PROVISIONER:-$DISCORD_WEBHOOK_URL}"
```

Notification is non-optional — humans operating the hunt must see registration outcomes immediately. Pick exactly one of three types based on outcome:

| Outcome | Type | Embed Color | Mention | When |
|---|---|---|---|---|
| Account created + email verified + login confirmed | **SUCCESS** | `3066993` (green) | none | After Step 6 succeeds |
| Account created but email verification failed (openhunt mail timeout, no message after retries) | **HARD BLOCKER** | `15158332` (red) | `@everyone` | After Step 3 exhausts retries |
| Account created + email verified, but login blocked by factors outside this skill (MFA OTP secret missing, mobile-number challenge, KYC, region block, manual approval) | **MANUAL INTERVENTION** | `15844367` (orange) | `@everyone` | After Step 6 fails troubleshooting |

Build the JSON payload with `python3 json.dumps` — never via shell string interpolation (per `.claude/rules/shell-scripting.md`). Defang every URL field via `scripts/lib/defang.py` BEFORE POST (per `.claude/rules/discord-webhooks.md`). Defang rules: `http`→`hxxp`, `https`→`hxxps`, dots in URL → `[.]`. Idempotent. NEVER defang the webhook endpoint URL itself.

### 7a. SUCCESS notification

```bash
# account-provisioner webhook (falls back to DISCORD_WEBHOOK_URL when unset/empty)
WEBHOOK="${DISCORD_WEBHOOK_ACCOUNT_PROVISIONER:-$DISCORD_WEBHOOK_URL}"

PAYLOAD=$(python3 -c '
import json, sys
sys.path.insert(0, "${CLAUDE_PLUGIN_ROOT}/scripts/lib")
from defang import defang_discord_payload
target, username, email, role, program, platform, login_url = sys.argv[1:8]
payload = {
    "embeds": [{
        "title": "✅ Account Registered & Login Confirmed",
        "description": f"New test account provisioned successfully on `{target}`. Email verified, login confirmed.",
        "color": 3066993,
        "fields": [
            {"name": "Target", "value": f"`{target}`", "inline": False},
            {"name": "Login URL", "value": f"`{login_url}`" if login_url else "(same host)", "inline": False},
            {"name": "Username", "value": f"`{username}`", "inline": True},
            {"name": "Email", "value": f"`{email}`", "inline": True},
            {"name": "Role", "value": role or "free", "inline": True},
            {"name": "Program", "value": program, "inline": True},
            {"name": "Platform", "value": platform, "inline": True},
            {"name": "Status", "value": "🟢 Registered • Email Verified • Sign-In Confirmed", "inline": False},
        ],
    }]
}
print(json.dumps(defang_discord_payload(payload)))
' "$TARGET" "$USERNAME" "$EMAIL" "$ROLE" "$PROGRAM" "$PLATFORM" "$LOGIN_URL")

curl -s -X POST "$WEBHOOK" \
  -H "Content-Type: application/json" \
  --data-raw "$PAYLOAD" \
  || echo "WARN: Discord webhook failed (continuing)"
```

Discord webhook host exempt from ccurl chokepoint (`director-compliance-guard.py` allowlists `discord.com/api/webhooks`). Raw `curl` here is intentional — payload is dynamic shell var, ccurl `--body-file` requires path under `${user_config.workspace}/ccurl/body-files/`.

Required env vars:
- `TARGET` — registration page URL (e.g., `https://target.com/signup`)
- `USERNAME` — display name / username on the target (NOT email)
- `EMAIL` — the registered email address
- `ROLE` — role label (e.g., `free`, `pro`, `admin`, `member`); default `free` if unknown
- `PROGRAM` — program slug from `${user_config.workspace}/config/scope.json`
- `PLATFORM` — `bugcrowd` / `hackerone` / `intigriti` / `yeswehack`
- `LOGIN_URL` — login page URL (empty string if same-host as `TARGET`)

### 7b. HARD BLOCKER notification (email verification failure)

```bash
PAYLOAD=$(python3 -c '
import json, sys
sys.path.insert(0, "${CLAUDE_PLUGIN_ROOT}/scripts/lib")
from defang import defang_discord_payload
target, username, email, program, platform, reason = sys.argv[1:7]
payload = {
    "content": "@everyone",
    "embeds": [{
        "title": "🔴 HARD BLOCKER — Account Registration Stalled",
        "description": "Account was created on the target but **email verification failed**. Hunt is blocked until a human resolves the verification step. Likely causes: openhunt mail / Nylas API failure, message never arrived, timeout exhaustion.",
        "color": 15158332,
        "fields": [
            {"name": "Target", "value": f"`{target}`", "inline": False},
            {"name": "Username", "value": f"`{username}`", "inline": True},
            {"name": "Email", "value": f"`{email}`", "inline": True},
            {"name": "Program", "value": program, "inline": True},
            {"name": "Platform", "value": platform, "inline": True},
            {"name": "Reason", "value": reason, "inline": False},
            {"name": "Status", "value": "🔴 Registered • ❌ Email Verification FAILED • Hunt Blocked", "inline": False},
            {"name": "Action Required", "value": "Manually retrieve verification email/OTP, complete activation, and re-run sign-in. Investigate openhunt mail CLI if the message never arrived.", "inline": False},
        ],
    }]
}
print(json.dumps(defang_discord_payload(payload)))
' "$TARGET" "$USERNAME" "$EMAIL" "$PROGRAM" "$PLATFORM" "$REASON")

curl -s -X POST "$WEBHOOK" \
  -H "Content-Type: application/json" \
  --data-raw "$PAYLOAD" \
  || echo "WARN: Discord webhook failed (continuing)"
```

`REASON` examples (wrap any email address, URL, mailbox name, or path token in backticks for Discord-readable formatting):
- `` "No verification email received for `<email>` after 180s and 1 resend attempt" ``
- `` "`openhunt mail list` returned non-zero / CLI error: <stderr snippet>" ``
- `"openhunt mail read <id> contained no activation URL after retries"`
- `` "Activation link `<activation-url>` returned 4xx after 3 retries" ``

**Formatting rule (applies to every text-bearing field in 7a/7b/7c — including `Reason`, `Blocker`, `Status`, `Description`):** wrap email addresses, URLs, mailbox names (`hackerone`/`bugcrowd`/`intigriti`), file paths, and CLI command snippets in single backticks before substituting into the payload. The structured fields (Target, Login URL, Username, Email) are already backticked by the templates — this rule covers free-text fields where emails/URLs may also appear inline.

### 7c. MANUAL INTERVENTION notification (login blocked post-verification)

```bash
PAYLOAD=$(python3 -c '
import json, sys
sys.path.insert(0, "${CLAUDE_PLUGIN_ROOT}/scripts/lib")
from defang import defang_discord_payload
target, username, email, role, program, platform, login_url, blocker = sys.argv[1:9]
payload = {
    "content": "@everyone",
    "embeds": [{
        "title": "🟠 MANUAL INTERVENTION — Sign-In Blocked",
        "description": "Account was successfully registered and email-verified, but sign-in is blocked by a factor outside automated provisioning. A human must complete the final sign-in step, then notify the director the account is ready.",
        "color": 15844367,
        "fields": [
            {"name": "Target", "value": f"`{target}`", "inline": False},
            {"name": "Login URL", "value": f"`{login_url}`" if login_url else "(same host)", "inline": False},
            {"name": "Username", "value": f"`{username}`", "inline": True},
            {"name": "Email", "value": f"`{email}`", "inline": True},
            {"name": "Role", "value": role or "free", "inline": True},
            {"name": "Program", "value": program, "inline": True},
            {"name": "Platform", "value": platform, "inline": True},
            {"name": "Status", "value": "🟢 Registered • 🟢 Email Verified • 🟠 Sign-In Blocked", "inline": False},
            {"name": "Blocker", "value": blocker, "inline": False},
        ],
    }]
}
print(json.dumps(defang_discord_payload(payload)))
' "$TARGET" "$USERNAME" "$EMAIL" "$ROLE" "$PROGRAM" "$PLATFORM" "$LOGIN_URL" "$BLOCKER")

curl -s -X POST "$WEBHOOK" \
  -H "Content-Type: application/json" \
  --data-raw "$PAYLOAD" \
  || echo "WARN: Discord webhook failed (continuing)"
```

`BLOCKER` examples (same backtick rule — wrap emails, URLs, error strings, codes):
- `"Invalid MFA OTP — TOTP secret was not surfaced on enrollment page; manual MFA setup required."`
- `"Sign-in flow demands a mobile phone number for SMS OTP — no OpenHunt number available."`
- `"KYC document upload prompted before first authenticated request."`
- `` "Captcha solver returned no token after 3 attempts for `<login-url>`: <reason from solver JSON>." ``
- `` "Region/IP block on login despite successful registration for `<email>` (account created via different egress)." ``
- `` "Account `<email>` flagged for manual approval — login returns `'Pending review'` after correct password." ``

### Failure handling

Webhook call non-zero exit → retry once. Still failing → log `WARN: Discord webhook failed (continuing)` and continue. **Do NOT** skip credential storage or block the run on webhook failure — credential file and verdict report are the canonical artefacts; webhook is best-effort signaling.

### One notification per account

Multi-account setup (Step "Multi-Account Setup" below) sends one Step 7 notification **per account** registered, not one summary at the end. This keeps Discord granular and actionable.

---

## Multi-Account Setup

When test plan requires multiple accounts (e.g., IDOR testing, privilege escalation):

1. Register each account sequentially, incrementing `user_n`
2. Use different email `+tag` suffixes: `+sluguser1`, `+sluguser2`, etc.
3. After each registration, check `openhunt mail list` for verification — emails may arrive in any order (match on `To:`)
4. Save all accounts to same `credentials.json` with distinct labels
5. Verify each account logs in independently

For **different roles** (admin vs member), target may require:
- Separate registration flows (admin invite vs self-service)
- Team creation followed by member invitation
- Manual role assignment after registration

Document any manual steps in account's `notes` field.

**No public registration page discovered?** For 2nd+ accounts, use "Fallback: Referral / Invite from Existing Account" — log in as primary-tester, locate authenticated invite/referral surface, mint new account via invite link. This is the standard path for IDOR-pair provisioning on SaaS apps that only allow signup via invitation.

---

## Flow Summary

```
scope.json + program-policy.json → determine platform + target
    │
    ├─ generate_identity(program_url, platform, user_type, user_n)
    │      bugcrowd  → {username}+{alias}{usertype}{n}@bugcrowdninja.com
    │      hackerone  → {username}+{alias}{usertype}{n}@wearehackerone.com
    │      intigriti → {username}+{alias}{usertype}{n}@intigriti.me
    │      yeswehack → openhunt-ywh-22bfe59542b74d64@yeswehack.ninja (fixed)
    │
    ├─ Submit registration form (Chrome DevTools or cURL via Caido)
    │      └─ CAPTCHA? → solve or flag for human
    │
    ├─ openhunt mail list → openhunt mail read <id>
    │      ├─ activation link → visit via Caido
    │      └─ OTP code → enter on verification page
    │
    ├─ TOTP enrollment? → extract secret, generate code, verify
    │
    ├─ Save to ${user_config.workspace}/config/credentials.json (credential-manager format)
    │
    ├─ Verify login works via Caido
    │      ├─ login OK            → Step 7a SUCCESS webhook (green)
    │      └─ login blocked (MFA, mobile gate, KYC, region) → Step 7c MANUAL INTERVENTION (orange)
    │
    ├─ (email verification failed in earlier step) → Step 7b HARD BLOCKER (red, @everyone)
    │
    └─ DONE — account ready for authenticated testing (or human handoff if blocked)
```

---

## Tool Usage

| Tool | When to Use |
|---|---|
| `chrome-devtools` CLI | Fill registration forms on JS-heavy SPAs |
| `Bash` (`ccurl` via Caido) | API-based registration, visiting activation links |
| `Bash` (`openhunt mail list [N]`) | List newest message headers (Nylas ids) |
| `Bash` (`openhunt mail read <id>`) | Read a verification email body (HTML→text) |
| `Bash` (`openhunt mail search <term>`) | Find messages by subject |
| `Bash` (`openhunt totp`) | Store OTP secret + generate TOTP codes for MFA enrollment/login |
| `Read` / `Write` / `Edit` | Read/update `${user_config.workspace}/config/credentials.json` |
| `Bash` (`ccurl` + `python3 json.dumps`) | Step 7 Discord webhook notifications (success / hard blocker / manual intervention) |
| `Bash` (`openhunt captcha solve <type> ...`) | Solve reCAPTCHA / Turnstile / Cloudflare Challenge / AWS WAF before submit |

---

## Known Environment Pitfalls

Infrastructure quirks that silently break provisioning. Check when something fails unexpectedly.

### chrome-devtools CLI Proxy + Profile Verification

`setupOpenHunt.sh` starts the `chrome-devtools` daemon with the full profile-aware launch (`--executablePath '/usr/bin/google-chrome' --proxyServer 'http://127.0.0.1:8080' --userDataDir '${HOME}/.config/google-chrome-beta-hunt' --headless --categoryExtensions=true --chromeArg='--proxy-bypass-list=<-loopback>' --chromeArg='--profile-directory=Profile 1'`) and trusts the Caido CA in Chrome's NSS db, so browser traffic flows through Caido AND Profile 1 (pre-provisioned extensions [CapSolver + emulation helper], hunt cookies) loads. `--executablePath` pins Chrome (else Puppeteer defaults to channel `stable` → `/opt/google/chrome/chrome`, not installed → navigate fails); userDataDir is a NON-default lean copy of Profile 1 because Chrome 136+ blocks remote debugging on the channel's default dir; daemon `--headless` (NOT `--chromeArg='--headless=new'`) lets Puppeteer inject `--headless=new` — chromeArg headless leaves Puppeteer headful → "Missing X server". Chrome launches lazily (only on first `chrome-devtools` tool call), so verify **after** first browser command:

```bash
ps -ef | grep -E 'chrome|chromium' | grep -oE -- '--(proxy-server|user-data-dir|profile-directory|headless)=[^ ]*' | sort -u
# Expected (all four):
#   --headless=new
#   --profile-directory=Profile 1
#   --proxy-server=http://127.0.0.1:8080
#   --user-data-dir=${HOME}/.config/google-chrome-beta-hunt
```

If any line absent — stop. Missing `--proxy-server` → run not recorded to Caido history, passive detection sees nothing. Missing `--user-data-dir` (or showing `/tmp/puppeteer_*`) → daemon launched with `--isolated` (systemd drift), Profile 1 + pre-provisioned extensions NOT loaded, confirmations unreliable. Re-run `setupOpenHunt.sh` or escalate to director.

### Compliance Guard Exempts Subagents

`director-compliance-guard.py` distinguishes subagent calls from director main-thread calls via `agent_id` field in hook payload (populated by Claude Code only for subagents). Specialists dispatched via Agent tool — including this provisioner — get full `ccurl` access regardless of whether director's session-id registered earlier. If you see "Hard Stop" block while running as specialist, indicates Claude Code regression where `agent_id` not surfaced; flag issue and fall back to `chrome-devtools` CLI.

---

## Anti-Patterns

- **Never use external/personal email addresses.** Only `@bugcrowdninja.com` and `@wearehackerone.com`.
- **Never register accounts outside program scope.** Check scope first.
- **Never reuse passwords across accounts.** Generate unique password per account.
- **Never skip email verification.** Unverified accounts may have limited functionality.
- **Never test vulns during registration.** This skill is account setup only — vuln testing uses other skills.
- **Never hardcode credentials in scripts.** Always read from `credentials.json` at runtime.
- **Never report BLOCKED for "no registration page found" without first attempting referral/invite fallback** if ≥1 working account exists in `credentials.json`. SaaS apps routinely gate signup behind authenticated invite endpoints — skipping the fallback strands the hunt with one account when IDOR-pair was achievable.

---

## Cross-References

- captcha-solver (`${CLAUDE_PLUGIN_ROOT}/skills/captcha-solver/SKILL.md`) — solve reCAPTCHA/Turnstile/Cloudflare Challenge/AWS WAF via capsolver.com; used before form submit in Step 2
- credential-manager (`${CLAUDE_PLUGIN_ROOT}/skills/credential-manager/SKILL.md` or `${CLAUDE_PLUGIN_ROOT}/skills/credential-manager/SKILL.md`) — credential file format, reading/writing credentials, TOTP generation
- credential-format-spec (`${CLAUDE_PLUGIN_ROOT}/skills/credential-manager/references/credential-format-spec.md` or `${CLAUDE_PLUGIN_ROOT}/skills/credential-manager/references/credential-format-spec.md`) — full field reference and validation rules
- Gigya / SAP Customer Data Cloud flow (`references/gigya-sap-cdc.md`) — JS API registration for Gigya-backed sites
- email-verification-guide (`references/email-verification-guide.md`) — full openhunt mail reference (list / read / search)
- bug-triage-methodology (`${CLAUDE_PLUGIN_ROOT}/skills/bug-triage-methodology/SKILL.md` or `${CLAUDE_PLUGIN_ROOT}/skills/bug-triage-methodology/SKILL.md`) — use after account setup to begin testing
- hunt-manager (`${CLAUDE_PLUGIN_ROOT}/skills/hunt-manager/SKILL.md` or `${CLAUDE_PLUGIN_ROOT}/skills/hunt-manager/SKILL.md`) — record which accounts exist for which targets

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
