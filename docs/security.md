<p>
  <strong>English</strong> ·
  <a href="security.zh-CN.md">简体中文</a>
</p>

# Security Architecture & Configuration

Botora is engineered for single-administrator self-hosting with local data ownership and explicit privilege boundaries.

## Authentication, Sessions & Web Hardening

- **Service account** permissions govern host-side actions. Botora accepts `root` (`euid == 0`).
- **Administrator Password**: Stored as a Bcrypt hash (cost `12`). Passwords require at least 8 characters, at most 72 bytes, and must contain uppercase, lowercase, digit, and symbol characters. Password changes revoke active takeover control leases.
- **Session Cookies**: Issued with `HttpOnly`, `SameSite=Strict`, and `Secure` over HTTPS requests (or HTTPS proxies via `X-Forwarded-Proto: https` from loopback).
- **Origin & CSRF Protection**: All mutating requests and WebSocket control connections enforce strict `Origin` matching against configured/dynamic allowed origins, plus constant-time validation of the `X-CSRF-Token` header for authenticated mutations.
- **HTTP Security Headers & Strict CSP**: Every response sets:
  - `X-Content-Type-Options: nosniff`
  - `Referrer-Policy: no-referrer`
  - `X-Frame-Options: DENY`
  - `Content-Security-Policy: default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; connect-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'`
  - `Cache-Control: no-store` on `/` and `/api/` endpoints.

---

## Local Encrypted Vault & Credential Isolation

Secrets never leave your host in plaintext via API reads:

- **Application Key**: A 256-bit key is generated at `<data_dir>/.application-key` (`0600` permissions) and encrypts sensitive settings with **AES-GCM**.
- **Protected Assets**: Model provider API keys, MCP environment variables and HTTP headers, Tailscale auth keys, ChatGPT OAuth tokens, website login vault entries, and personal vault profiles.
- **Redacted Reads**: `GET /api/settings` returns presence indicators (`has_key`, `has_env`, `has_headers`, `has_auth_key`) without secret values.
- **Website Login Autofill**: Saved website credentials are injected into matching origins (exact scheme/host/port/path policy) during browser automation without exposing plaintext passwords to the AI model context.
- **Child Process Sanitization**: Before spawning Chromium or host shell processes, Botora strips `RAINCPA_API_KEY`, `BOTORA_MODEL_API_KEY`, and `BOTORA_UPDATE_GITHUB_TOKEN` from child environments.

---

## Agent Tool Isolation, Taint Tracking & Host Permissions

### Three-Tier Host Control (`host_control`)

Configured per Bot under **Workspace → Manage**:

| Mode | Behavior |
| --- | --- |
| **`standard`** (default) | Allows read/safe host operations and requires interactive human confirmation cards before risky host writes, shell commands, or desktop input |
| **`full`** | Permits host operations outside Botora's `data_dir`; cannot be escalated by in-chat Bot management tools |
| **`off`** | Disables all host and desktop control tools for that Bot |

### Prompt-Injection Taint Tracking

Data entering the agent loop from external or untrusted sources—web pages, search results, host/workspace files, clipboard reads, MCP responses, and cross-Bot exchanges—marks the active run with taint flags (`taintedUntrusted` / `taintedExternal`). Subsequent privileged operations (such as scheduled tasks, Bot configuration, or high-impact host actions) require explicit human confirmation via interactive approval cards.

### Concurrency & Lease Fencing

Every tool invocation checks a generation counter (`r.gen`) protected by strict lock ordering (`r.gate.Lock()` → `s.mu.Lock()`). When you click **Take Over** or send a direct interjection, the generation advances immediately and fences off stale in-flight tool calls. Side-effecting actions record idempotent checkpoints in `assistant_checkpoints`.

---

## Browser, Workspace & Update Security

- **Chromium sandboxing.** Bots select `no_sandbox` through `open_browser_workspace` or `search_public_web`. `true` disables Chromium's OS sandbox and `false` enables it. Omitting the option keeps the live browser's mode. A new launch defaults to disabling the sandbox under Linux root and enabling it elsewhere. Changing mode restarts Chromium with the same Bot profile (`<data_dir>/bots/<bot_id>/browser-workspace`) and closes live tabs.
- **Chromium networking** disables non-proxied WebRTC UDP in headless mode. Browsers configured for public-web access use the controlled CONNECT egress proxy.
- **Filesystem Containment**: Bot file workspaces are confined using Go's `os.Root` (`internal/workspace`) to prevent symlink or path-traversal escapes.
- **WASI-Free Wasm Verification**: `botora workspace-check` runs user-supplied WebAssembly modules in `tetratelabs/wazero` without WASI host access.
- **Verified Releases & Signed Self-Updates**: `botora-install-linux.sh` verifies the archive against `SHA256SUMS` over HTTPS. GitHub is the default Release source. Configure only mirrors you trust to supply both files. `botora update` verifies Ed25519 manifest signatures (`manifest.json.sig`) and archive SHA-256 checksums before replacing binaries (refusing redirects to non-HTTPS URLs except loopback HTTP in tests).

---

## Hardening Checklist for Production

1. Keep Botora on `127.0.0.1:8787` when using Caddy/Nginx, or bind privately to Tailscale; never expose plain HTTP `:8787` directly to the public internet.
2. Enable **Require HTTPS for Remote Access** in **Application Settings → Remote Access** once your HTTPS endpoint is verified.
3. Keep `host_control` on `standard` or `off` unless a specific Bot explicitly needs unattended `full` access.
4. Store backups (`botora backup`) on encrypted or access-restricted storage since backups include `.application-key` and persistent Chromium sessions.

For vulnerability reporting, see [SECURITY.md](../SECURITY.md).
