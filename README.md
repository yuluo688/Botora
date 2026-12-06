<div align="center">

<img src="web/src/assets/botora-logo.png" width="96" alt="Botora Logo" />

<h1>Botora</h1>

<p><strong>Self-hosted multi-Bot AI collaboration, persistent browser takeover, and controllable host execution workspace</strong></p>

<p>
  <strong>English</strong> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="https://yuluo688.github.io/Botora/en/">Docs &amp; Live Workspace Preview</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.4" />
  <img src="https://img.shields.io/badge/Vue-3.5%20%7C%20TS%206-4FC08D?style=flat-square&logo=vue.js&logoColor=white" alt="Vue 3.5 | TypeScript 6" />
  <img src="https://img.shields.io/badge/SQLite-WAL%20(modernc)-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite WAL" />
  <img src="https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-475569?style=flat-square" alt="Windows | macOS | Linux" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat-square" alt="MIT License" /></a>
</p>

<p>
  <a href="#core-capabilities">Core Capabilities</a> ·
  <a href="#getting-started">Getting Started</a> ·
  <a href="#configuration-and-environment">Configuration</a> ·
  <a href="#cli-and-operations">CLI &amp; Ops</a> ·
  <a href="#deployment-and-remote-access">Remote Access</a> ·
  <a href="#security-model">Security</a> ·
  <a href="#related-documentation">Docs</a> · <a href="LICENSE">MIT License</a>
</p>

</div>

**Botora** (`1.0.0-dev`) is a ready-to-use, self-hosted AI workspace. The backend is written in **Go + pure-Go SQLite (`modernc.org/sqlite`) + Eino ADK**, and the frontend is built with **Vue 3 + TypeScript + layered vanilla CSS** and embedded directly into a single executable. It supports **Simplified Chinese, Traditional Chinese, English, and Japanese**, delivering multi-Bot chats, group collaboration, persistent browser takeover, host & desktop control, structured long-term memory, routines, and an extensible plugin ecosystem across desktop and mobile browsers.

> Explore the interactive workspace preview and read the illustrated guides at [Botora Docs & Interactive Preview](https://yuluo688.github.io/Botora/en/).

<p align="center">
  <img src="docs/images/workspace-en.png" alt="Botora Multi-Bot Workspace and Inline File Preview" width="100%" />
</p>

<table>
  <tr>
    <td width="50%" align="center"><strong>Multi-Bot Group Collaboration</strong></td>
    <td width="50%" align="center"><strong>Live Human Browser Takeover</strong></td>
  </tr>
  <tr>
    <td><img src="docs/images/group-chat-en.png" alt="Botora Multi-Bot Group Chat" /></td>
    <td><img src="docs/images/browser-takeover-en.png" alt="Botora Live Browser Takeover" /></td>
  </tr>
</table>

---

## Core Capabilities

### 1. Multi-Bot Workspace & Customizable Avatars

- **Per-Bot Isolation & Adaptive Scheduling**: Create independent Bots with isolated conversation histories, task queues, `workspace/` directories, and persistent `browser-workspace/` Chromium profiles. Tasks run **serially per Bot and concurrently across Bots**, with concurrency dynamically scaled to host CPU and free memory.
- **Dynamic SVG & Custom Avatars**: Built-in V2 avatar system supports **18 colors × 12 3D shapes × 2 styles (`flat` / `volume`) × 16 gaze expressions**, plus custom uploaded image avatars for both Bots and groups, state-driven animations, pinning, and archiving/restoring.
- **Smart Queuing & Direct Interjection**: Messages sent while a Bot is busy queue automatically with support for reordering, cancelling, or sending immediately via `Ctrl+Enter` (`Command+Enter` on macOS).
- **Structured Long-Term Memory & Compaction**: Automatic context compaction with history search; scoped memories (`fact`, `preference`, `episodic`, `procedural`, `lesson`) per Bot or group with manual editing, auto-extraction, and decay cleanup.

### 2. Multi-Protocol Model Routing, ChatGPT OAuth & Usage Tracking

- **Four Native Model Protocols + ChatGPT OAuth**: Manage multiple providers and models in **Application Settings → Models**:
  - **OpenAI Responses** (default)
  - **OpenAI Chat Completions**
  - **Anthropic Messages**
  - **Google Gemini**
  - **ChatGPT OAuth (Plus / Pro)**: Official loopback PKCE authorization flow with automatic token keep-alive, multi-account management, and model sync.
- **Reasoning Controls, Fallbacks & Telemetry**: Model probing, context limits, reasoning effort (`none` / `minimal` / `low` / `medium` / `high` / `xhigh` / `max`), per-Bot model selection, resilient fallback retries, and global/per-task token usage views.

### 3. Multi-Bot Group Chat & Cross-Bot Collaboration

- **Group Collaboration (2–64 Members)**: Supports **Free Discussion (`discuss`)** and **@-Mention Only (`mention`)** modes with configurable round limits, pause/resume, and manual termination.
- **Cross-Bot Consulting & Delegation**: In 1-on-1 chats, a Bot can query peers read-only (`ask_other_bot`) or delegate background work (`delegate_to_bot`).

### 4. Persistent Browser Workspace & CDP Takeover

- **Persistent Sessions & Controlled Egress Proxy**: Each Bot stores cookies and site state under `<data_dir>/bots/<bot_id>/browser-workspace` with a default `1440 × 810` viewport and a built-in public-web CONNECT egress proxy.
- **Live Human Takeover**: Take over any active or retained browser tab from the **Screen** inspector to complete sign-ins, 2FA, or forms (with safe same-origin password-vault autofill that never leaks secrets to the model), then return control so the Bot re-observes the page and resumes.
- **Idempotent Checkpoints**: Critical side-effecting tool calls persist checkpoints in `assistant_checkpoints` to prevent duplicate execution across restarts or approvals.

### 5. Host Control & Desktop H.264 Takeover

- **Three-Tier Host Permissions**: Configured per Bot via `host_control`: `standard` (confirmation cards for risky actions), `full` (allows host actions outside Botora's data directory; cannot be escalated by chat tools), or `off`.
- **Host & Desktop Tools**: System resource metrics, host file search/read/edit, shell command execution (PowerShell on Windows / `sh` on Unix, 30s default / 300s max timeout), background processes (`host_background`), and mouse/keyboard/window/clipboard/app tools.
- **Low-Latency Desktop Streaming**: WebRTC H.264 video with DataChannel cursor updates, falling back automatically to JPEG delta streaming when unavailable:

| Platform | Desktop Video & Control Requirements |
| --- | --- |
| **Windows** | Interactive desktop session with FFmpeg in `PATH` supporting `ddagrab` and `libx264` (optional NVENC / QSV / AMF) |
| **macOS** | macOS 12+ built with `CGO_ENABLED=1`; grant **Screen Recording** and **Accessibility** permissions (ScreenCaptureKit + VideoToolbox + CoreGraphics) |
| **Linux X11** | Graphical X11 session (or authorized Xvfb) preserving `DISPLAY` and X authority, FFmpeg with `x11grab` and `libx264`, plus XTEST |
| **Linux Wayland** | Desktop portal supporting ScreenCast / RemoteDesktop, PipeWire, GStreamer `pipewiresrc`, and FFmpeg |

### 6. Routines, Extensions, Workspaces & Attachments

- **Routines**: `once`, `interval`, `daily`, and `weekly` schedules with IANA time zones, supporting both `bot` execution tasks and `reminder` notifications.
- **Extensions & Rules**: `Stdio`, `SSE`, and `Streamable HTTP` MCP servers; `data_dir/skills/<id>/SKILL.md` management with chat-assisted drafting, sandboxed security checks, and publishing; internal event rules, hooks, and async event bus.
- **Workspace & Upload Limits**:
  - Per-Bot `workspace/` sandboxed with `os.Root`; single-file download limit **8 MiB**; inline UTF-8 `.txt`/`.md` editing up to **32 KiB**; `botora workspace-check` runs WASI-free WebAssembly checks.
  - Chat composer accepts up to **4 images** (≤ 4 MiB each) and **8 files** (≤ 8 MiB each) per turn; Bot replies can attach up to **4 files** (≤ 8 MiB each).

---

## Getting Started

### Prerequisites

- **Browser**: Google Chrome, Microsoft Edge, or Chromium with standard sandbox support (Botora never disables `--no-sandbox`).
- **Source Build Toolchain**: Go `1.27.4`, Node.js (`24.15.0`+ recommended), and npm.

### Linux CLI Installer

Supports x86-64 and ARM64 Linux distributions using systemd, requiring `curl`, Python 3, and OpenSSL 3. Obtain `install.sh` from a trusted copy of the repository and export the official 64-hex-character Ed25519 release verification key:

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

The installer verifies the signed release manifest and archive SHA-256 digest before setting up the `botora` systemd service (data in `/var/lib/botora`), creating a 2 GiB swap file if none is active. Pass a tag such as `bash install.sh v1.2.3` to install a specific release from [GitHub Releases](https://github.com/yuluo688/Botora/releases).

After building from source, you can also install as a systemd service with `sudo bash deploy/linux/install.sh ./bin/botora`.

### macOS Installer

Download `botora-macos.dmg` from [GitHub Releases](https://github.com/yuluo688/Botora/releases), drag `Botora.app` to Applications, and launch it. Supports Apple silicon and Intel Macs on macOS 12+.

### Option 1: Run from Source (Dev Mode)

1. **Install frontend dependencies and start the Vite dev server**:

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. **Start the backend preview server** (in another terminal):

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. Open **`http://localhost:5173`** in your browser (use `localhost`, not `127.0.0.1`, to match the Vite proxy and Origin rules) and complete administrator setup.

### Option 2: Build Production Single Binary

```bash
make build
```

On Windows PowerShell:

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
```

Run diagnostics and start the server:

```bash
./bin/botora doctor
./bin/botora serve
```

---

## Configuration and Environment

### JSON Config Fields

Config files use strict decoding (`DisallowUnknownFields`; see [deploy/botora.example.json](deploy/botora.example.json)):

| Field | Default | Description |
| --- | --- | --- |
| `listen` | `:8787` | Primary listen address (`:8787`, loopback IP, or Tailscale IP) |
| `public_origin` | `http://127.0.0.1:8787` | Local panel origin or public HTTPS reverse-proxy origin |
| `allowed_origins` | empty | Additional trusted origins (`https://`, loopback HTTP, Tailscale IP, `*.ts.net`) |
| `data_dir` | OS user data dir | Root directory for SQLite, encrypted vault, Bot workspaces, and Chromium profiles |
| `browser_executable` | auto-detected | Custom Chrome / Edge / Chromium executable path |
| `desktop_video_ip` | empty | Pin WebRTC ICE candidate IP (mutually exclusive with Cloudflare TURN) |
| `login_client_ip_header` | empty | Optional `X-Forwarded-For` or `CF-Connecting-IP` behind HTTPS proxies for login rate limiting |
| `tailscale` | empty | Optional Tailscale integration (`off` / `client` / `tsnet`); also hot-configurable in the Web UI |
| `remote_access` | empty | Initial remote access policy (`local_only`, `require_https`, direct `listen`, `origins`) |
| `limits` | memory-scaled | Optional capacity limit overrides (see [internal/limits/limits.go](internal/limits/limits.go)) |

### Environment Variables

See [.env.example](.env.example). Sensitive deployment variables are automatically stripped before spawning Chromium or host child processes.

- **Browser & Workspace Idle TTL**: `BOTORA_BROWSER_IDLE` (default `1m`), `BOTORA_WORKSPACE_IDLE`, `BOTORA_WORKSPACE_IDLE_MAX`
- **Desktop TURN Relay**: `BOTORA_CLOUDFLARE_TURN_KEY_ID`, `BOTORA_CLOUDFLARE_TURN_API_TOKEN`
- **Self-Update & Diagnostics**: `BOTORA_UPDATE_STARTUP_DELAY`, `BOTORA_UPDATE_CHECK_INTERVAL`, `BOTORA_UPDATE_MANIFEST_URL`, `BOTORA_UPDATE_PUBLIC_KEY`, `BOTORA_UPDATE_GITHUB_API_BASE`, `BOTORA_UPDATE_GITHUB_TOKEN`, `BOTORA_TRACE_TURNS`, `GOMEMLIMIT`
- **Probe CLI**: `RAINCPA_API_KEY` (used by `cmd/rainprobe`)

---

## CLI and Operations

- `botora serve [-config <file>] [-open]`: Start the Botora server (`-open` opens the browser in local HTTP mode).
- `botora doctor [-config <file>]`: Inspect user identity, verify/init SQLite (`v2` baseline), and probe Chromium & egress proxy.
- `botora backup [-config <file>] -to <dir>`: Create a consistent offline backup of SQLite, attachments, browser profiles, and `.application-key`.
- `botora workspace-check [-config <file>] -bot <id> -module <wasm> -input <file>`: Run a WASI-free WebAssembly check inside a Bot workspace as a regular user.
- `botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [options]`: Manage ChatGPT Plus / Pro OAuth accounts and credential migration from CLI.
- `botora update [check|download|apply|keygen|sign]`: Manage signed self-updates and Ed25519 manifest signing.
- `botora version`: Print build version (`internal/buildinfo.Version`).
- `rainprobe -config <file> [-key-file <path>] [-timeout 90s]`: Run a two-turn synthetic tool-calling probe against an OpenAI Responses endpoint.

---

## Deployment and Remote Access

- **Access Policies**: Configure `Only allow local access`, `Require HTTPS remotely`, or allowed IP/domain origins under **Application Settings → Remote Access**.
- **Built-in Tailscale Support (`client` / `tsnet`)**: Auto-detect local Tailscale or run Botora as a standalone `tsnet` node with WireGuard encryption, MagicDNS HTTPS, and WebRTC desktop bridging.
- **Reverse Proxy & Systemd**: Templates are provided in [deploy/Caddyfile.example](deploy/Caddyfile.example) and [deploy/botora.service.example](deploy/botora.service.example) (configured with `RestartForceExitStatus=42` for seamless self-updates).
- **Release Packaging**: Cross-platform archives, installers, and `THIRD_PARTY_NOTICES.txt` are generated by [deploy/package-release.py](deploy/package-release.py), [deploy/windows/build-installer.ps1](deploy/windows/build-installer.ps1), and [deploy/macos/build-dmg.py](deploy/macos/build-dmg.py).

---

## Security Model

- **Authentication & Sessions**: Single-administrator Bcrypt password hash, `HttpOnly` + `SameSite=Strict` cookies (`Secure` over HTTPS), strict `Origin` checks, and `X-CSRF-Token` validation on state-changing requests.
- **Security Headers**: Enforces `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, and a strict CSP (`default-src 'self'; object-src 'none'; frame-ancestors 'none'`).
- **Local Encrypted Vault**: Secrets (model keys, MCP env/headers, website logins, personal vault, ChatGPT OAuth tokens) are encrypted at rest with AES-GCM via `<data_dir>/.application-key`. Website login autofill injects credentials directly into matching origins without exposing plaintext to the AI model.
- **Taint Tracking & Human Confirmation**: Content from web pages, search, files, clipboard, MCP outputs, and cross-Bot messages is marked untrusted, forcing interactive human confirmation cards before privileged actions.

---

## Related Documentation

- [Botora Docs & Interactive Preview](https://yuluo688.github.io/Botora/en/) — Online workspace preview and illustrated user guides
- [Source Architecture Guide](docs/CODE_GUIDE.md) — Layered architecture, package responsibilities, execution chains, and state machines (Chinese)
- [Development Conventions](AGENTS.md) — Local dev environment, frontend/backend contracts, and engineering rules (Chinese)
- [Contributing](CONTRIBUTING.md), [Code of Conduct](CODE_OF_CONDUCT.md), and [Security Policy](SECURITY.md)
- [MIT License](LICENSE). Third-party components are distributed under their respective licenses.
