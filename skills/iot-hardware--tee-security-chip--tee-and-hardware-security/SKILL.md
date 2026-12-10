---
name: tee-and-hardware-security
description: "TEE + hardware chip vuln research on Android. ARM TrustZone, Titan M/StrongBox Keymaster, trusted app fuzzing, secure enclave key extraction, trusted app downgrade, TEEC_Operation type confusion, payment key theft. Use when TEE/TrustZone."
tags: [worker]
---

# TEE and Hardware Security

> Before concluding a path is impossible, search first: web search, writeups, PoC/exploit repos, CVE/NVD, vendor docs — and your own knowledge of the technology. Record what you searched and what you found; only then may a hypothesis be deferred or killed.

Android devices protect crypto keys, biometric data, payment creds via dedicated security hardware: TEEs running trusted apps, discrete security chips implementing StrongBox Keymaster. Vulns in these allow extraction of hardware-bound key material otherwise guaranteed never to leave the secure enclave — defeats Android's highest tier of key protection.

## Reconnaissance & Detection

- **ID TEE implementation**: `getprop ro.hardware.keystore` and `getprop ro.treble.enabled`; check `/vendor/thh/ta/` (MediaTek Beanpod), `/vendor/app/teeservice/` (Qualcomm QSEE), or equivalent vendor paths for `.ta` binaries
- **Security chip presence**: Pixel 3+ devices use Titan M (citadel); check `fastboot oem citadel suzyq on` response
- **Unprotected TEE proxy services**: `adb shell dumpsys package | grep -i soter` or enum exported services in system apps; any `SoterService`-style binder with no `android:permission` is unprivileged ingress
- **Downgrade feasibility**: Pull `.ta` binaries, compare headers across firmware versions — no version counter field means any historically-signed `.ta` can load
- **No-ASLR confirmation**: Analyze extracted `.ta` firmware image; if heap/stack addresses hardcoded or identical across firmware builds, ASLR absent
- **Emulation-based fuzzing setup**: Titan M / HSM firmware images load into Unicorn for AFL++ emulation-mode fuzzing; black-box SPI fuzzing low coverage for deep IPC handlers

## Exploitation Decision Tree

| Observation / Indicator | Technique | Reference |
|------------------------|-----------|-----------|
| Dedicated security chip (Titan M / HSM) implements StrongBox Keymaster; firmware extractable or emulatable | OOB write in `ImportKey` handler → ROP chain → memcpy key to SPI response | [secure-enclave-oob-write-rop-key-extraction.md](references/secure-enclave-oob-write-rop-key-extraction.md) |
| Integer-parameterized IPC tag field uses partial validation (low-byte only) before indexing into fixed-size buffer | 1-byte OOB write at controlled offset → pointer corruption → stack overflow | [secure-enclave-oob-write-rop-key-extraction.md](references/secure-enclave-oob-write-rop-key-extraction.md) |
| W^X on security processor; static memory layout (no ASLR, static allocation only) | ROP chain using firmware gadgets to pivot stack and reach memcpy | [secure-enclave-oob-write-rop-key-extraction.md](references/secure-enclave-oob-write-rop-key-extraction.md) |
| MediaTek Beanpod TEE; `/vendor/thh/ta/` contains UUID-named `.ta` files; no version field in `.ta` format | Trusted app downgrade to re-introduce patched arbitrary read vuln | [tee-trusted-app-downgrade-arbitrary-read-key-extraction.md](references/tee-trusted-app-downgrade-arbitrary-read-key-extraction.md) |
| System service proxies `TEEC_InvokeCommand` to payment TA with no Android permission on service binding | Unprivileged app → SoterService → TEEC → arbitrary read → ATTK/ASK key extraction | [tee-trusted-app-downgrade-arbitrary-read-key-extraction.md](references/tee-trusted-app-downgrade-arbitrary-read-key-extraction.md) |
| `TEEC_Operation` command handler does not validate parameter types (MEMREF vs VALUE) | Pass `TEEC_VALUE` integer where `TEEC_MEMREF` expected → integer treated as virtual address → arbitrary read | [tee-trusted-app-downgrade-arbitrary-read-key-extraction.md](references/tee-trusted-app-downgrade-arbitrary-read-key-extraction.md) |
| Payment TA `EXPORT_ASK_KEY` handler frees key memory without zeroing; no ASLR → deterministic heap layout | Load key into heap, free without zero, then arbitrary-read from known address | [tee-trusted-app-downgrade-arbitrary-read-key-extraction.md](references/tee-trusted-app-downgrade-arbitrary-read-key-extraction.md) |

## Methodology

1. **ID TEE/HSM architecture**: Determine security chip or TEE vendor (Titan M, Beanpod, QSEE, etc.), extract firmware if accessible, enum trusted apps on device
2. **Enum attack surface**: Check unprotected system service proxies exposing TEE commands, list available `TEEC_InvokeCommand` command IDs, ID `.ta` binaries with historical versions in older firmware images
3. **Assess downgrade feasibility**: Compare `.ta` file format headers across firmware versions; if no version counter enforced by TEE loader, downgrade attack viable — stage older vulnerable `.ta`
4. **Fingerprint memory safety properties**: Confirm ASLR absence (static heap/stack addresses), W^X policy, ID allocation strategy (static vs dynamic) via firmware analysis or emulation
5. **Pick technique from Decision Tree**: For hardware security chips — emulation-fuzz `ImportKey`-class handlers for OOB writes, build ROP chain using firmware gadgets; for software TEE trusted apps — exploit type confusion or heap overflow in command handlers
6. **Execute key extraction**: Trigger key loading into memory, exploit write/read primitive to leak key material from TEE working memory to accessible buffer (SPI response, log output, BINDER response)
7. **Demonstrate impact**: Parse extracted key material (RSA raw format or AES bytes), produce valid signature or decryption op using extracted key — proves full compromise of hardware-bound key guarantee

> **Adapt to context.** Methodology is preferred starting framework, not rigid checklist. Use target-specific knowledge — architecture, framework, observed behaviour, prior findings — to re-prioritise, skip steps, modify techniques. If documented techniques yield nothing, step back: target's tech stack, unusual behaviours, untested attack variations applicable to this vuln class? Generate and test hypotheses before concluding.

## Technique Reference Index

### Secure Enclave / Hardware Security Chip Attacks

| Reference | Covers |
|-----------|--------|
| [secure-enclave-oob-write-rop-key-extraction.md](references/secure-enclave-oob-write-rop-key-extraction.md) | 1-byte OOB write in HSM Keymaster → ROP chain → StrongBox key extraction |

### TEE Trusted App Attacks

| Reference | Covers |
|-----------|--------|
| [tee-trusted-app-downgrade-arbitrary-read-key-extraction.md](references/tee-trusted-app-downgrade-arbitrary-read-key-extraction.md) | Trusted app downgrade + TEEC_Operation type confusion → payment key extraction |

<!-- imported from razor-ai/openhunt (AGPL-3.0) -->
