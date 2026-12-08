<div align="center">

<img src="web/src/assets/botora-logo.png" width="96" alt="Botora Logo" />

<h1>Botora</h1>

<p><strong>Self-hosted multi-Bot AI workspace with persistent browser sessions and live human takeover.</strong></p>

<p>
  <strong>English</strong> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="https://yuluo688.github.io/Botora/">Documentation &amp; Live Preview</a>
</p>

<p>
  <a href="https://github.com/yuluo688/Botora/actions/workflows/build.yml"><img src="https://github.com/yuluo688/Botora/actions/workflows/build.yml/badge.svg" alt="Build &amp; Test" /></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.4" /></a>
  <a href="#supported-models-and-platforms"><img src="https://img.shields.io/badge/Platforms-Windows%20%7C%20macOS%20%7C%20Linux-475569?style=flat-square" alt="Windows | macOS | Linux" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat-square" alt="MIT License" /></a>
</p>

<p>
  <a href="#why-botora">Overview</a> ·
  <a href="#key-features">Features</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#supported-models-and-platforms">Models &amp; Platforms</a> ·
  <a href="#use-cases">Use Cases</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="#security">Security</a>
</p>

</div>

---

**Botora** is a self-hosted AI agent workspace compiled into a single Go binary with an embedded Vue 3 web interface and pure-Go SQLite storage. Instead of sharing one stateless chat thread, each Bot runs with its own conversation history, task queue, sandboxed file workspace, and persistent Chromium profile—and lets you step in live whenever a browser tab or host desktop needs human input.

> **Try the UI in your browser:** Explore the [Interactive Workspace Preview](https://yuluo688.github.io/Botora/#workspace-preview) with sample Bots, group chats, files, and routines before installing anything.

### Workspace & Inline File Preview

![Botora Multi-Bot Workspace and Inline File Preview](docs/images/workspace-en.png)

### Multi-Bot Group Collaboration

![Botora Multi-Bot Group Chat](docs/images/group-chat-en.png)

### Live Human Browser Takeover

![Botora Live Browser Takeover](docs/images/browser-takeover-en.png)

---

## Why Botora

Most self-hosted AI UIs wrap a single stateless prompt loop. Botora is built for practical, multi-step tasks that span authenticated web apps, local files, scheduled jobs, and multiple specialized agents:

- **Multi-Agent Collaboration & Delegation**: Run multiple Bots side by side (serial per Bot, adaptive concurrency across Bots), coordinate 2–64 Bots in group chats, or let Bots consult (`ask_other_bot`) and delegate background tasks (`delegate_to_bot`) to peers.
- **Isolated Persistent Browser Workspaces**: Each Bot keeps its own Chromium profile (`browser-workspace/`) with preserved cookies and site state, routed through a controlled public-web egress proxy.
- **Live Browser & Host Takeover**: Take over an active browser tab or host desktop stream (WebRTC H.264 with automatic JPEG delta fallback) to handle sign-ins, 2FA, or reviews, then hand control back so the Bot re-observes the screen and continues.
- **Multi-Protocol Model Routing**: Connect OpenAI Responses, OpenAI Chat Completions, Anthropic Messages, Google Gemini, or ChatGPT OAuth (Plus/Pro), with per-Bot model selection, reasoning effort controls, fallback models, and token usage tracking.
- **Single-Binary Self-Hosting**: Pure-Go SQLite (`modernc.org/sqlite` in WAL mode) and an embedded frontend compile into one executable with zero external database dependencies.
- **Cross-Device Remote Access**: Responsive desktop and mobile web UI with built-in Tailscale integration (`client` or embedded `tsnet`) and HTTPS reverse-proxy support.
- **Long-Term Memory, Routines & Extensions**: Scoped structured memory, automatic context compaction, scheduled routines and reminders, MCP servers, and sandbox-verified Skills.

---

## Key Features

### Multi-Bot Workspace & Avatars

- **Per-Bot Isolation**: Separate chat histories, task queues, `workspace/` folders (`os.Root`-confined), and `browser-workspace/` Chromium directories.
- **Smart Queuing & Direct Interjection**: Messages sent while a Bot is busy queue automatically for cancellation or reordering, or interject immediately via `Ctrl+Enter` (`Command+Enter` on macOS).
- **Custom & Dynamic Avatars**: Built-in V2 SVG avatar system (`18 colors × 12 shapes × 2 styles × 9 expressions`) plus custom image uploads, pinning, and archiving/restoring.

### Group Chat & Cross-Bot Workflows

- **Group Collaboration (2–64 Members)**: Choose **Free Discussion (`discuss`)** or **@-Mention Only (`mention`)** modes with configurable round limits, pause/resume, and stop controls.
- **Peer Consulting & Delegation**: In 1-on-1 chats, Bots can ask peers read-only questions (`ask_other_bot`) or delegate queued work (`delegate_to_bot`).

### Persistent Browser & Host Control

- **Browser Automation & Takeover**: Default `1440 × 810` viewport, multi-tab inspection in the **Screen** panel, idempotent action checkpoints (`assistant_checkpoints`), and same-origin password-vault autofill that never exposes plaintext credentials to the model.
- **Three-Tier Host Permissions (`host_control`)**: Configure per Bot as `standard` (interactive confirmation cards for risky actions), `full` (allows host actions outside Botora's data directory; cannot be escalated by chat tools), or `off`.
- **Host & Desktop Tools**: System metrics, file search/read/edit, bounded shell execution (PowerShell on Windows / `sh` on Unix, 30s default / 300s max timeout), background jobs (`host_background`), and low-latency desktop takeover.

### Memory, Routines, Files & Extensions

- **Long-Term Memory & Compaction**: Automatic context compaction with history search, plus scoped structured memories (`fact`, `preference`, `episodic`, `procedural`, `lesson`) with auto-extraction and decay cleanup.
- **Routines**: `once`, `interval`, `daily`, and `weekly` schedules with IANA time zones, supporting both `bot` tasks and `reminder` notifications.
- **Extensions**: Connect `Stdio`, `SSE`, and `Streamable HTTP` MCP servers; create, draft, test in sandbox, and publish `SKILL.md` skills; bind internal event rules and hooks.
- **Files & Attachments**: Default limits support up to **20 files** (≤ 128 MiB each) and **10 images** (≤ 16 MiB each) per chat turn (512 MiB total), **2 GiB** workspace file transfers, **4 MiB** inline text editing, and up to **10 attachments** (≤ 256 MiB each) per Bot reply—all customizable in `limits` (see [Configuration & CLI](docs/configuration.md)).
- **UI Languages**: English, Simplified Chinese, Traditional Chinese, and Japanese.

---

## Quick Start

### Prerequisites

- Install Chrome, Microsoft Edge, or Chromium for web automation.
- **Source build toolchain**: Go `1.27.4`, Node.js `24.15.0`+ and npm.

> **Release status:** Building from source works immediately on Windows, macOS, and Linux. Prebuilt installers and archives (`botora-setup-windows-*.exe`, `botora-macos.dmg`, `botora-linux-*.tar.gz`, `botora-install-linux.sh`, and `botora-uninstall-linux.sh`) are generated when release tags are published on [GitHub Releases](https://github.com/yuluo688/Botora/releases).

### Option 1: Run from Source (Dev Mode)

1. Install frontend dependencies and start the Vite dev server:

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. In a second terminal, start the backend preview server:

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. Open **`http://localhost:5173`** in your browser (use `localhost`, not `127.0.0.1`, to match the Vite proxy and Origin rules) and create your administrator password.

### Option 2: Build a Single Binary

On **Linux and macOS** (requires `make`; macOS desktop capture requires Xcode Command Line Tools / C compiler):

```bash
npm --prefix web ci
make build
./bin/botora doctor
./bin/botora serve
```

On **Windows (PowerShell)**:

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
.\bin\botora.exe doctor
.\bin\botora.exe serve
```

### Option 3: Installers & Linux Systemd Service

Use the short URL on the Botora website to install the latest Stable release on `systemd`-based Linux (`x86-64` or `ARM64`) with `root` or `sudo` access.

```bash
curl -fsSL --proto '=https' -o botora.sh https://yuluo688.github.io/Botora/install.sh && bash botora.sh
```

For the latest Beta, use `--beta`.

```bash
curl -fsSL --proto '=https' -o botora.sh https://yuluo688.github.io/Botora/install.sh && bash botora.sh --beta
```

If the website is unavailable, use the jsDelivr command below or replace the short URL with the GitHub Raw URL. Append `--beta` for the Beta release. [GitHub Raw](https://raw.githubusercontent.com/yuluo688/Botora/master/install.sh)

```bash
curl -fsSL --proto '=https' -o botora.sh https://cdn.jsdelivr.net/gh/yuluo688/Botora@master/install.sh && bash botora.sh
```

To pin a published version, run `bash botora.sh v1.2.3` with its tag.

jsDelivr serves the installer script. Release metadata, archives, and checksum files still come from GitHub Releases by default. jsDelivr caches the `@master` branch for up to 12 hours. For a known revision, replace `@master` with its full commit SHA. [jsDelivr caching policy](https://github.com/jsdelivr/jsdelivr#caching)

Use `--add-mirror` to include a trusted HTTPS Release mirror in automatic selection or `--mirror` to use one source directly and skip speed tests. See the installation guide below for the mirror layout.

For a background install, run only the `curl` part before `&&` in an install command above, then start the service. Append `--beta`, a tag, or mirror options to the script path.

```bash
log=$(mktemp "$PWD/botora.XXXXXX.log") &&
sudo systemd-run --unit=botora-install --collect \
  -p "StandardOutput=append:$log" -p StandardError=inherit /bin/bash "$PWD/botora.sh" &&
tail -F "$log"
```

To uninstall the Linux systemd service while keeping user data (`/var/lib/botora`) and Botora-created swap:

```bash
curl -fsSL --proto '=https' -o botora-uninstall.sh https://yuluo688.github.io/Botora/uninstall.sh && bash botora-uninstall.sh
```

Add `--purge` to delete user data, backups, download cache, and the `botora` service account, and add `--remove-swap` to also remove `/var/lib/botora-swap`.

For Windows, macOS, Linux source builds, upgrades, and full uninstall details (including jsDelivr/GitHub Raw URLs), see the [Installation Guide](docs/installation.md).

### First Launch

1. After the Linux one-click install, open the printed setup link to set the administrator password. The installer detects the public address and opens TCP `8787` in the host firewall when supported. Cloud security groups also need that port. For local access, open `http://127.0.0.1:8787`.
2. Go to **Application Settings → Models → Add Provider**, pick a protocol (or choose **ChatGPT Sign-In**), test the connection, and select a model.
3. Create a Bot from the sidebar, assign a role, and send your first task.

---

## Supported Models and Platforms

### Model Protocols & Auth

| Protocol / Auth | Notes |
| --- | --- |
| **OpenAI Responses** | Default protocol for OpenAI and compatible endpoints |
| **OpenAI Chat Completions** | Standard `/v1/chat/completions` compatible providers |
| **Anthropic Messages** | Native `/v1/messages` support with thinking config |
| **Google Gemini** | Native `generateContent` endpoints |
| **ChatGPT OAuth (Plus / Pro)** | Official loopback PKCE flow, token keep-alive, multi-account & CLI migration |

All protocols support per-Bot model selection, reasoning effort (`none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`), configurable context limits, fallback/backup models, and token usage views. See **[Models & Providers](docs/models.md)**.

### Platforms & Verification Status

| Platform | Artifacts | Desktop Takeover | CI / Verification Status |
| --- | --- | --- | --- |
| **Windows** (`amd64`, `arm64`) | Inno Setup installer, portable ZIP, tray app | DXGI (`ddagrab`) + FFmpeg (`libx264` / NVENC / QSV / AMF) | `amd64` verified by unit tests, build smoke, and Chromium E2E in CI; `arm64` cross-compiled in CI (not executed on ARM64 hardware in CI) |
| **Linux** (`amd64`, `arm64`) | Binary / `.tar.gz`, systemd (`botora-install-linux.sh`) | X11 (`x11grab` + XTEST) or Wayland (Portal + PipeWire + GStreamer + FFmpeg) | `amd64` verified by unit tests and build smoke in CI; `arm64` cross-compiled in CI; graphical desktop takeover requires local manual setup |
| **macOS 12+** (`arm64`, `amd64`) | Universal `Botora.app` DMG (ad hoc signed) | Native `CGO_ENABLED=1` ScreenCaptureKit + VideoToolbox + CoreGraphics | `arm64` verified by unit tests and CLI smoke in CI; `amd64` cross-compiled in CI; GUI bundle & permissions require verification on a physical Mac |

---

## Use Cases

- **Authenticated Web Operations**: Let a Bot navigate multi-step web portals while you step in via **Screen** takeover for login, MFA, or final submit approval.
- **Multi-Bot Research & Writing Teams**: Pair a research Bot, writing Bot, and code/review Bot in a group chat or via background task delegation.
- **Always-On Home Server / VPS Assistant**: Run Botora as a systemd service, connect securely from laptop or phone over Tailscale or Caddy HTTPS, and schedule daily workspace summaries.
- **Controlled Local Automation**: Keep host actions behind `standard` confirmation cards while Bots inspect logs, edit workspace drafts, or run bounded shell commands.

---

## Documentation

Visit the online docs and interactive preview at **[yuluo688.github.io/Botora](https://yuluo688.github.io/Botora/)**, or read the guides directly in the repository:

| Guide | Topics Covered |
| --- | --- |
| [Installation Guide](docs/installation.md) | Windows, macOS, Linux (`botora-install-linux.sh` / `uninstall.sh` & systemd), source builds, upgrades, uninstall |
| [Models & Providers](docs/models.md) | Protocols, ChatGPT OAuth (web & headless CLI), reasoning, fallback models, `rainprobe` |
| [Configuration & CLI](docs/configuration.md) | JSON config fields, `limits` overrides, environment variables, CLI commands, backup & restore |
| [Remote Access & Desktop Control](docs/remote-access.md) | Access policies, Tailscale (`client` / `tsnet`), Caddy HTTPS, TURN, desktop streaming deps |
| [Security Guide](docs/security.md) | Auth/CSRF/CSP, AES-GCM vault, taint tracking, `host_control`, sandboxing, signed updates |
| [FAQ & Troubleshooting](docs/faq.md) | Common setup, remote access (`403`/`502`), browser, desktop takeover, and SQLite `v2` questions |
| [Source Architecture Guide](docs/CODE_GUIDE.md) | Layered architecture, package map, execution chains, and task state machines |

---

## Security

Botora can run as `root` (`euid == 0`). Bots choose the Chromium sandbox mode through `no_sandbox` when opening or searching the web. A new browser defaults to disabling its sandbox under Linux root and enabling it elsewhere.

- **Web & Session Hardening**: Bcrypt administrator password, `HttpOnly` + `SameSite=Strict` cookies (`Secure` over HTTPS), `Origin` and `X-CSRF-Token` checks on mutations, and strict CSP (`default-src 'self'; object-src 'none'; frame-ancestors 'none'`).
- **Encrypted Local Vault**: Model API keys, MCP env/headers, website logins, personal vault entries, and OAuth tokens are encrypted at rest with AES-GCM using `<data_dir>/.application-key`. Website autofill injects matching-origin credentials directly into the browser without exposing plaintext to the model.
- **Prompt-Injection Isolation**: Data from web pages, search, files, clipboard, MCP tools, and cross-Bot messages is tainted as untrusted, forcing interactive human approval cards before privileged actions.
- **Workspace & Update Safety**: Bot workspaces use `os.Root` path confinement and WASI-free `wazero` checks; release binaries and manifests support Ed25519 signature verification.

See the **[Security Guide](docs/security.md)** for full details. To report a vulnerability privately, please follow **[SECURITY.md](SECURITY.md)**.

---

## Contributing

Contributions are welcome. Please read **[CONTRIBUTING.md](CONTRIBUTING.md)** for local setup, validation commands, and PR guidelines, and follow our **[Code of Conduct](CODE_OF_CONDUCT.md)**.

For codebase navigation before making changes, start with the **[Source Architecture Guide](docs/CODE_GUIDE.md)**.

---

## License

Botora is open-source software licensed under the **[MIT License](LICENSE)**. Third-party components are distributed under their respective licenses (`THIRD_PARTY_NOTICES.txt` is generated with release builds).
