# Security Configuration

Botora is built for single-administrator self-hosting with strict process isolation, encrypted local secret storage, and prompt-injection defenses.

## Authentication, Sessions & HTTP Hardening

- **Unprivileged Execution**: Botora refuses to start as `root` (`euid == 0`), keeping Chromium's standard sandbox active.
- **Administrator Password**: Bcrypt hash (cost `12`), requiring at least 8 characters, at most 72 bytes, and uppercase, lowercase, digit, and symbol characters. Changing the password revokes active takeover control leases.
- **Session Cookies**: `HttpOnly` + `SameSite=Strict`, automatically adding `Secure` on HTTPS requests.
- **Origin & CSRF Validation**: Mutating endpoints and WebSocket control channels enforce strict `Origin` matching plus constant-time `X-CSRF-Token` validation.
- **Strict HTTP Headers & CSP**:
  - `X-Content-Type-Options: nosniff`
  - `Referrer-Policy: no-referrer`
  - `X-Frame-Options: DENY`
  - `Content-Security-Policy: default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; connect-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'`
  - `Cache-Control: no-store` on `/` and `/api/`.

## Encrypted Local Vault

- A 256-bit key at `<data_dir>/.application-key` (`0600`) encrypts settings and credentials with **AES-GCM**.
- **Protected items**: Model API keys, MCP env vars and headers, Tailscale auth keys, ChatGPT OAuth tokens, website login vault entries, and personal vault profiles.
- **Redacted settings reads**: Settings GET responses expose presence flags (`has_key`, `has_env`, `has_headers`, `has_auth_key`) rather than plaintext secrets.
- **Website login autofill**: Saved website credentials are injected directly into matching-origin login forms (scheme, host, port, and path) without exposing plaintext passwords to the AI model.
- **Child environment sanitization**: Strips `RAINCPA_API_KEY`, `BOTORA_MODEL_API_KEY`, and `BOTORA_UPDATE_GITHUB_TOKEN` before spawning Chromium or shell processes.

## Taint Tracking, Tool Fencing & Isolation

- **Prompt-Injection Taint Tracking**: Content entering from web pages, search results, files, clipboard, MCP servers, and cross-Bot messages sets untrusted taint flags (`taintedUntrusted` / `taintedExternal`), forcing interactive human approval cards before privileged operations.
- **Dual-Lock & Lease Fencing**: Tool execution checks a generation counter (`r.gen`) under `r.gate.Lock()` → `s.mu.Lock()`. Clicking **Take Over** or sending a direct interjection increments `r.gen` and fences off stale tool calls immediately.
- **Host Control Levels (`host_control`)**: Keep Bots at `standard` (human approvals for risky actions) or `off` unless unattended `full` access outside `data_dir` is explicitly needed.
- **Workspace & Update Verification**: Bot `workspace/` paths are confined with Go's `os.Root`; `botora workspace-check` runs WASI-free WebAssembly checks via `wazero`; updates verify Ed25519 manifest signatures and SHA-256 checksums.

## Hardening Checklist

1. Bind Botora to `127.0.0.1:8787` behind Caddy/Nginx, or use Tailscale; do not expose plain HTTP `:8787` to the public internet.
2. Enable **Require HTTPS for Remote Access** in **Application Settings → Remote Access**.
3. Store offline backups (`botora backup`) on restricted storage since backups include `.application-key` and persistent browser profiles.

Report vulnerabilities privately following [SECURITY.md](https://github.com/yuluo688/Botora/blob/master/SECURITY.md).
