---
name: account-takeover
description: "Test account takeover: password reset flaws, session hijacking, identity manipulation, SSO/OAuth binding failures, cross-account linking. ATO, password reset poisoning, token leakage, session fixation, pre-account hijacking, email verify bypass."
tags: [worker]
---

# Account Takeover

Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed..

ATO = unauthorized access to user account without victim's credentials. Successful exploitation gives attacker full account control — email, profile, linked payment methods, org access. Achieved via password reset flaws, session fixation, IdP misconfig, CSRF chains, IDOR, token disclosure.

## Reconnaissance & Detection

- **Auth surface indicators:** login, register, forgot-password, SSO login, MFA enrollment, email verification, account recovery, invitation, admin impersonation endpoints
- **Technology signals:** OAuth/OIDC discovery (`/.well-known/openid-configuration`), SAML metadata, JWT tokens (`eyJ…`) in responses, AWS Cognito user pool IDs, Okta/Azure AD redirects
- **Weak session signals:** non-`__Host-` cookies, wildcard `Domain=.target.example.com` cookie scoping, long-lived session tokens, no `Secure`/`HttpOnly` flags
- **Reset flow signals:** token in GET param, reset URL in Referer, token in JSON response, host header reflected in email link, multiple `email=` params accepted
- **API signals:** user object returns internal fields (`passwordResetToken`, `emailVerificationToken`, `password` hash), team/workspace endpoints expose other users' documents

## Caido HTTPQL Presets

Pre-imported preset aliases surface this skill's attack surface, detection signals, and exploitability markers in Caido HTTP history. See [references/caido-httpql-presets.md](references/caido-httpql-presets.md) for alias inventory. Query with `preset:"<alias>"` in Caido HTTPQL panel.

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| Token/link/OTP returned in HTTP response body or header | Capture token directly from response | [token-disclosed-in-response.md](references/token-disclosed-in-response.md) |
| `Host` header reflected in password reset email link | Host header poisoning via `X-Forwarded-Host` | [password-reset-link-poisoning.md](references/password-reset-link-poisoning.md) |
| Multiple `email=` params accepted; CC/BCC or array syntax | HTTP parameter pollution on reset email delivery | [password-reset-parameter-pollution.md](references/password-reset-parameter-pollution.md) |
| JSON body reset request — test array or object for email | JSON array email parameter pollution | [password-reset-json-array-email-parameter-pollution-ato.md](references/password-reset-json-array-email-parameter-pollution-ato.md) |
| Token not bound to session, reusable, or cross-account | Token binding failure — swap tokens between sessions | [password-reset-token-binding-failures.md](references/password-reset-token-binding-failures.md) |
| Reset flow logic errors (IDOR, no expiry, wrong account bound) | Password reset logic exploitation | [password-reset-logic-flaws.md](references/password-reset-logic-flaws.md) |
| Gmail dots or unicode in username changes identity | Unicode/dot normalization account confusion | [input-normalization-ato.md](references/input-normalization-ato.md) |
| Login accepts typo-similar email, case-insensitive lookup | Typo-tolerant login account confusion | [account-confusion-typo-tolerant-login.md](references/account-confusion-typo-tolerant-login.md) |
| SSO login trusts email claim without verification | OAuth/SSO identity binding flaw | [oauth-sso-identity-binding-flaws.md](references/oauth-sso-identity-binding-flaws.md) |
| PKCE flow with attacker-controllable codeChallenge | PKCE bypass via attacker-controlled challenge | [pkce-bypass-ato.md](references/pkce-bypass-ato.md) |
| postMessage handlers missing origin check on OAuth flow | postMessage OAuth token exfiltration | [postmessage-oauth-token-exfiltration.md](references/postmessage-oauth-token-exfiltration.md) |
| Session cookie valid after logout, or shareable cross-account | Session management failure exploitation | [session-management-failures.md](references/session-management-failures.md) |
| SSO login can be forced to attacker's session | SSO session fixation chain | [sso-login-session-fixation.md](references/sso-login-session-fixation.md) |
| Persistent push connection not terminated on session revoke | Session invalidation bypass on push channel | [session-invalidation-bypass-persistent-connection-leak.md](references/session-invalidation-bypass-persistent-connection-leak.md) |
| Registration with existing email accepted without verification | Pre-account hijacking | [account-pre-hijacking.md](references/account-pre-hijacking.md) |
| Email verification link auto-clicked by corporate security bots | Bot auto-click verification bypass | [email-verification-bypass.md](references/email-verification-bypass.md) |
| Unsanitized `emailBody` or `subject` in reset email template | HTML injection → token exfiltration via img tag | [email-html-injection-token-exfiltration.md](references/email-html-injection-token-exfiltration.md) |
| Self-XSS vector exists on authenticated page | Self-XSS escalation via CSRF/login fixation | [self-xss-escalation-ato.md](references/self-xss-escalation-ato.md) |
| XSS on domain sharing parent session cookie | XSS to ATO escalation chain | [xss-to-ato-escalation.md](references/xss-to-ato-escalation.md) |
| CSRF token absent or bypassable on email/password change | CSRF account takeover chain | [csrf-account-takeover-chains.md](references/csrf-account-takeover-chains.md) |
| Invitation token not bound to invited email address | Invitation system business logic flaw | [invitation-system-vulnerabilities.md](references/invitation-system-vulnerabilities.md) |
| SCIM provisioning email field not domain-validated | SCIM email change for silent account takeover | [scim-provisioning-ato.md](references/scim-provisioning-ato.md) |
| Support/helpdesk email can be used to bypass verification | Helpdesk ticket trick email verification bypass | [helpdesk-ticket-trick-ato.md](references/helpdesk-ticket-trick-ato.md) |
| AWS Cognito user pool — unknown `ForceAliasCreation` setting | Cognito alias takeover; token manipulation | [cloud-identity-token-manipulation.md](references/cloud-identity-token-manipulation.md) |
| Okta AD/LDAP sync agents present; SMS/email cross-tenant | CrossTalk phishing; Secret Agent credential theft | [identity-provider-platform-attacks.md](references/identity-provider-platform-attacks.md) |
| Exchange/OWA autodiscover, NTLM auth, ProxyOracle path | Exchange credential leak / padding oracle | [exchange-auth-attacks.md](references/exchange-auth-attacks.md) |
| SAML assertions with XML signature transforms | SAML XSLT injection / signature bypass | [saml-xslt-injection-xmlsec-rce.md](references/saml-xslt-injection-xmlsec-rce.md) |
| Android app with exported content providers or deep links | Android content provider / deeplink ATO | [android-mobile-auth-bypass.md](references/android-mobile-auth-bypass.md) |
| API returns full user document including internal fields | API data over-exposure token extraction | [api-data-overexposure-ato.md](references/api-data-overexposure-ato.md) |
| Sequential/predictable user IDs in recovery URL | Sequential IDOR on account recovery pages | [sequential-idor-unauthenticated-account-recovery.md](references/sequential-idor-unauthenticated-account-recovery.md) |
| Identity-aware proxy (IAP, Cloudflare Access) protecting API | IAP bypass — backend lacks independent auth | [identity-aware-proxy-bypass-zero-interaction-ato.md](references/identity-aware-proxy-bypass-zero-interaction-ato.md) |
| OTP validated against shared device_id not account_id | Birthday attack on OTP via shared device key | [birthday-attack-otp-shared-device-id.md](references/birthday-attack-otp-shared-device-id.md) |
| mTLS/client cert auth with LDAP backend | mTLS impersonation / LDAP injection | [mtls-certificate-auth-impersonation-ldap-injection-credential-leak.md](references/mtls-certificate-auth-impersonation-ldap-injection-credential-leak.md) |
| Wildcard domain cookie + dangling CNAME subdomain | Wildcard cookie exfiltration via subdomain takeover | [wildcard-cookie-subdomain-takeover-ato.md](references/wildcard-cookie-subdomain-takeover-ato.md) |
| Cookie missing `__Host-` prefix, path-specificity exploitable | Cookie counterfeiting via path-specific shadowing | [cookie-counterfeiting-ato.md](references/cookie-counterfeiting-ato.md) |
| Known CVE in auth filter (Jira Seraph, WooCommerce, etc.) | Auth filter bypass via known CVE | [auth-filter-bypass-cves.md](references/auth-filter-bypass-cves.md) |
| Hidden JS URL or client-side auth check for admin/internal | Client-side hidden endpoint auth bypass | [hidden-endpoint-client-side-auth-bypass.md](references/hidden-endpoint-client-side-auth-bypass.md) |
| Remember-me cookie with predictable or replayable value | Remember-me cookie auth bypass | [remember-me-cookie-auth-bypass.md](references/remember-me-cookie-auth-bypass.md) |
| GraphQL SSO flow with insufficient binding | GraphQL SSO bypass zero-click ATO | [zero-click-ato-graphql-sso-bypass.md](references/zero-click-ato-graphql-sso-bypass.md) |
| Analytics/tracking script loads auth tokens in URL | Token theft via analytics script referrer leak | [token-theft-via-analytics-login-csrf-referrer-leak-chain.md](references/token-theft-via-analytics-login-csrf-referrer-leak-chain.md) |

## Methodology

1. **Map auth flows** — Enumerate all auth endpoints: login, register, forgot-password, OAuth/SSO redirects, email verification, MFA enrollment, session refresh. See [account-takeover-overview.md](references/account-takeover-overview.md).

2. **Test password reset thoroughly** — Check token disclosure in responses, host header poisoning, email param pollution, JSON array injection, token binding failures, expiry/reuse logic. See Decision Tree rows 1–6.

3. **Test identity normalization and pre-hijacking** — Register with unicode, dots, spaces, typo-similar variants of existing emails. Attempt registration with existing user's verified email. See rows 7–8 and [account-pre-hijacking.md](references/account-pre-hijacking.md).

4. **Test session management** — Reuse session cookies after logout, across accounts, after password change. Check SSO fixation and push connection session bypass. See rows 12–14.

5. **Test OAuth/SSO and PKCE** — Verify email claims are ownership-proven; test postMessage origin checks; test PKCE challenge controllability; audit SCIM provisioning and invitation binding. See rows 9–11, 21–22.

6. **Test client-side chains** — Look for CSRF on sensitive account actions, XSS on parent/sibling domains, self-XSS escalation, postMessage-based token exfiltration. See rows 19–20, 16–18.

7. **Fingerprint platform and apply targeted techniques** — Identify AWS Cognito, Okta, Exchange, SAML, Android apps, enterprise password managers, auth framework CVEs. Pick matching technique from Decision Tree, apply reference guide.

8. **Test IDOR and API over-exposure** — Call user profile/settings APIs and inspect all JSON fields; trigger password reset then re-call API; invite another account and check if their document exposes internal fields. See rows 29–30.

> **Adapt to context.** Methodology = starting framework, not rigid checklist. Target-specific knowledge (architecture, framework, observed behaviour, prior findings) overrides — re-prioritise, skip, or modify techniques. If documented techniques yield nothing, step back: what's target's specific tech stack, what unusual behaviours observed, what untested attack variations apply to this vuln class? Generate and test those hypotheses before concluding.
>
> **Return to your Application Model.** After working through decision tree and methodology, revisit Authentication Flow Model from Phase 0 (Tier 2b). All trust boundaries tested? Did exploitation reveal auth paths, session lifecycle gaps, or trust assumptions not in original model? If so, update model with new hypotheses and test before concluding. Report untested hypotheses as gaps.

## Technique Reference Index

### Overview
| Reference | Covers |
|-----------|--------|
| [account-takeover-overview.md](references/account-takeover-overview.md) | Attack surface, categories, terminology |

### Password Reset Attacks
| Reference | Covers |
|-----------|--------|
| [password-reset-link-poisoning.md](references/password-reset-link-poisoning.md) | Host header / X-Forwarded-Host poisoning |
| [password-reset-parameter-pollution.md](references/password-reset-parameter-pollution.md) | Email param pollution, CC/BCC injection, arrays |
| [password-reset-json-array-email-parameter-pollution-ato.md](references/password-reset-json-array-email-parameter-pollution-ato.md) | JSON array email param to multi-recipient |
| [password-reset-token-binding-failures.md](references/password-reset-token-binding-failures.md) | Token not bound to session or account |
| [password-reset-logic-flaws.md](references/password-reset-logic-flaws.md) | IDOR, no expiry, wrong account binding |
| [token-disclosed-in-response.md](references/token-disclosed-in-response.md) | Token/OTP/link in HTTP response |

### Identity and Normalization
| Reference | Covers |
|-----------|--------|
| [input-normalization-ato.md](references/input-normalization-ato.md) | Gmail dots, unicode, case mapping collisions |
| [account-confusion-typo-tolerant-login.md](references/account-confusion-typo-tolerant-login.md) | Typo/fuzzy login identity confusion |
| [account-pre-hijacking.md](references/account-pre-hijacking.md) | Register with existing email, pre-ATO patterns |

### OAuth, SSO and PKCE
| Reference | Covers |
|-----------|--------|
| [oauth-sso-identity-binding-flaws.md](references/oauth-sso-identity-binding-flaws.md) | Email claim without ownership proof |
| [pkce-bypass-ato.md](references/pkce-bypass-ato.md) | Attacker-controlled PKCE codeChallenge |
| [postmessage-oauth-token-exfiltration.md](references/postmessage-oauth-token-exfiltration.md) | postMessage origin bypass, OAuth token theft |
| [sso-login-session-fixation.md](references/sso-login-session-fixation.md) | Forced SSO session fixation chain |
| [sso-bypass-totp-oracle-ato.md](references/sso-bypass-totp-oracle-ato.md) | Unauthenticated TOTP oracle for SSO bypass |
| [zero-click-ato-graphql-sso-bypass.md](references/zero-click-ato-graphql-sso-bypass.md) | GraphQL SSO binding bypass |

### Session Management
| Reference | Covers |
|-----------|--------|
| [session-management-failures.md](references/session-management-failures.md) | Post-logout reuse, cross-account cookie sharing |
| [session-invalidation-bypass-persistent-connection-leak.md](references/session-invalidation-bypass-persistent-connection-leak.md) | Push channel continues after session revocation |
| [cookie-counterfeiting-ato.md](references/cookie-counterfeiting-ato.md) | Path-specific cookie shadowing (COOKIETOSSER) |
| [remember-me-cookie-auth-bypass.md](references/remember-me-cookie-auth-bypass.md) | Predictable/reusable remember-me token |

### Email and Verification
| Reference | Covers |
|-----------|--------|
| [email-verification-bypass.md](references/email-verification-bypass.md) | Bot auto-click, context trust chain bypass |
| [email-html-injection-token-exfiltration.md](references/email-html-injection-token-exfiltration.md) | HTML injection in email → token leak via img |

### Client-Side Chains
| Reference | Covers |
|-----------|--------|
| [self-xss-escalation-ato.md](references/self-xss-escalation-ato.md) | Self-XSS via login CSRF / session switch |
| [xss-to-ato-escalation.md](references/xss-to-ato-escalation.md) | XSS on sibling domain → session cookie theft |
| [csrf-account-takeover-chains.md](references/csrf-account-takeover-chains.md) | CSRF on email/password change endpoints |
| [wildcard-cookie-subdomain-takeover-ato.md](references/wildcard-cookie-subdomain-takeover-ato.md) | Wildcard cookie exfiltration via dangling CNAME |
| [token-theft-via-analytics-login-csrf-referrer-leak-chain.md](references/token-theft-via-analytics-login-csrf-referrer-leak-chain.md) | Analytics script referrer leaks auth token |

### Provisioning and Access Control
| Reference | Covers |
|-----------|--------|
| [invitation-system-vulnerabilities.md](references/invitation-system-vulnerabilities.md) | Token not bound to email, logic flaws |
| [scim-provisioning-ato.md](references/scim-provisioning-ato.md) | SCIM email change without domain validation |
| [helpdesk-ticket-trick-ato.md](references/helpdesk-ticket-trick-ato.md) | Support ticket email verification bypass |

### IDOR and API Abuse
| Reference | Covers |
|-----------|--------|
| [api-data-overexposure-ato.md](references/api-data-overexposure-ato.md) | Full document serialization, cross-account token leak |
| [sequential-idor-unauthenticated-account-recovery.md](references/sequential-idor-unauthenticated-account-recovery.md) | IDOR on recovery checkpoint pages |
| [json-csrf-idor-api-key-ato-chain.md](references/json-csrf-idor-api-key-ato-chain.md) | JSON CSRF + IDOR API key chain |
| [jwt-idor-cors-account-deactivation.md](references/jwt-idor-cors-account-deactivation.md) | JWT uid claim IDOR + CORS deactivation |

### Platform-Specific Attacks
| Reference | Covers |
|-----------|--------|
| [cloud-identity-token-manipulation.md](references/cloud-identity-token-manipulation.md) | AWS Cognito alias takeover, token manipulation |
| [identity-provider-platform-attacks.md](references/identity-provider-platform-attacks.md) | Okta CrossTalk, Secret Agent, LDAP injection |
| [exchange-auth-attacks.md](references/exchange-auth-attacks.md) | Exchange autodiscover credential leak, ProxyOracle |
| [saml-xslt-injection-xmlsec-rce.md](references/saml-xslt-injection-xmlsec-rce.md) | SAML XSLT injection, signature bypass |
| [enterprise-password-manager-exploit-chain.md](references/enterprise-password-manager-exploit-chain.md) | Password manager auth bypass CVE chain |
| [android-mobile-auth-bypass.md](references/android-mobile-auth-bypass.md) | Android content provider, deeplink ATO |

### Miscellaneous and Advanced
| Reference | Covers |
|-----------|--------|
| [miscellaneous-auth-bypass.md](references/miscellaneous-auth-bypass.md) | Unusual auth bypass patterns |
| [unusual-authentication-bypass-techniques.md](references/unusual-authentication-bypass-techniques.md) | Refresh token misconfig, nil-match, method override |
| [hidden-endpoint-client-side-auth-bypass.md](references/hidden-endpoint-client-side-auth-bypass.md) | Hidden JS URLs, client-side admin bypass |
| [auth-filter-bypass-cves.md](references/auth-filter-bypass-cves.md) | Framework auth filter CVEs (Jira, WooCommerce) |
| [identity-aware-proxy-bypass-zero-interaction-ato.md](references/identity-aware-proxy-bypass-zero-interaction-ato.md) | IAP backend auth absent — zero-interaction ATO |
| [birthday-attack-otp-shared-device-id.md](references/birthday-attack-otp-shared-device-id.md) | Birthday attack on OTP shared device key |
| [mtls-certificate-auth-impersonation-ldap-injection-credential-leak.md](references/mtls-certificate-auth-impersonation-ldap-injection-credential-leak.md) | mTLS impersonation, LDAP injection |
| [dangling-tenant-domain-deprovisioned-account-ato.md](references/dangling-tenant-domain-deprovisioned-account-ato.md) | Deprovisioned account domain registration ATO |
| [e2ee-recovery-code-consumption-bypass.md](references/e2ee-recovery-code-consumption-bypass.md) | E2EE recovery code consumption bypass |
| [web-based-takeover.md](references/web-based-takeover.md) | XSS, HTTP smuggling, CSRF, JWT-based ATO |
| [uri-parameter-host-manipulation-jwt-theft-ato.md](references/uri-parameter-host-manipulation-jwt-theft-ato.md) | Host manipulation in JWT validation |

## Resources

- **Reporting:** use the `bug-report-writing` skill (`${CLAUDE_PLUGIN_ROOT}/skills/bug-report-writing/SKILL.md`) for ATO finding report structure and submission
- **Recommended external tools:**
  - [smuggler](https://github.com/defparam/smuggler) — HTTP request smuggling detection (see `references/web-based-takeover.md`)
  - [jwt_tool](https://github.com/ticarpi/jwt_tool) — JWT vulnerability testing (see `references/uri-parameter-host-manipulation-jwt-theft-ato.md`)
  - [unisub](https://github.com/tomnomnom/hacks/tree/master/unisub) — Unicode substitution character finder (see `references/input-normalization-ato.md`)

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
