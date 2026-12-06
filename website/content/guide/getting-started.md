# Getting Started

**Botora** is a self-hosted multi-Bot AI workspace compiled into a single Go binary with an embedded Vue 3 web interface and pure-Go SQLite storage. Before installing, you can explore the [Interactive Workspace Preview](/#workspace-preview) right in your browser.

## Prerequisites

- **Browser (for web automation & takeover)**: Google Chrome, Microsoft Edge, or Chromium with standard sandboxing intact (Botora never disables `--no-sandbox`).
- **Source build toolchain**: Go `1.27.4`, Node.js `24.15.0`+, and npm.
- **Unprivileged user**: Botora refuses to start as `root` (`euid == 0`) to preserve Chromium sandbox boundaries.

## Quick Installation Paths

> **Release status:** Building from source works immediately on Windows, macOS, and Linux. Prebuilt installers and release archives appear on [GitHub Releases](https://github.com/yuluo688/Botora/releases) when version tags are published.

- **Windows / macOS / Linux installers**: See the complete [Installation Guide](./installation) for `botora-setup-windows-*.exe`, `botora-macos.dmg`, and Linux one-line `botora-install-linux.sh` (`systemd`).
- **Build from source (single binary)**:

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
./bin/botora doctor
./bin/botora serve
```

On Windows PowerShell:

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
.\bin\botora.exe doctor
.\bin\botora.exe serve
```

For hot-reload frontend development, see [Build from Source](./installation#source).

## First Launch {#first-run}

1. **Create the administrator account**. Open `http://127.0.0.1:8787` on the host machine (or forward port `8787` over SSH on a headless server) and set an administrator password (8+ characters, max 72 bytes, containing uppercase, lowercase, a digit, and a symbol).
2. **Add a model provider**. Open **Application Settings → Models → Add Provider**. Pick the protocol matching your upstream endpoint (`OpenAI Responses`, `OpenAI Chat Completions`, `Anthropic Messages`, or `Google Gemini`), enter the API endpoint and key, click **Test & Fetch Models**, and select at least one model.
   To connect a ChatGPT subscription, select **Sign in with ChatGPT (Plus / Pro)** on a loopback address or follow the [headless CLI OAuth guide](./models#chatgpt-oauth).
3. **Create your first Bot**. Click **New Bot** in the sidebar, describe its role, select a model in the chat header, and send a task such as `"Organize these notes into an action list."`

## Next Steps

- Learn Bot workflows, groups, files, memory, and routines in the [Workspace Guide](./workbench).
- Set up browser and desktop takeover permissions in [Browser & Host Control](./host-control).
- Configure Tailscale or an HTTPS reverse proxy in [Remote Access](./remote-access).
