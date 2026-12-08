# Getting Started

**Botora** is a self-hosted multi-Bot AI workspace compiled into a single Go binary with an embedded Vue 3 web interface and pure-Go SQLite storage. Before installing, you can explore the [Interactive Workspace Preview](/#workspace-preview) right in your browser.

## Prerequisites

- Install Google Chrome, Microsoft Edge, or Chromium for web automation and takeover.
- **Source build toolchain**: Go `1.27.4`, Node.js `24.15.0`+, and npm.
- Botora supports `root` (`euid == 0`). Chromium defaults to disabling its sandbox when Botora runs as Linux root.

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

1. **Create the administrator account**. Open the setup link from the Linux one-click installer, or use `http://127.0.0.1:8787` on the host. Set an administrator password with uppercase and lowercase letters, a digit, and a symbol (at least 8 characters and at most 72 bytes).
2. **Add a model provider**. Open **Application Settings → Models → Add Provider**. Pick the protocol matching your upstream endpoint (`OpenAI Responses`, `OpenAI Chat Completions`, `Anthropic Messages`, or `Google Gemini`), enter the API endpoint and key, click **Test & Fetch Models**, and select at least one model.
   To connect a ChatGPT subscription, select **ChatGPT Sign-In** (from a remote browser you can paste the redirected callback URL back into Botora, or follow the [headless CLI OAuth guide](./models#chatgpt-oauth)).
3. **Create your first Bot**. Click **New Bot** in the sidebar, describe its role, select a model in the chat header, and send a task such as `"Organize these notes into an action list."`

## Next Steps

- Learn Bot workflows, groups, files, memory, and routines in the [Workspace Guide](./workbench).
- Set up browser and desktop takeover permissions in [Browser & Host Control](./host-control).
- Configure Tailscale or an HTTPS reverse proxy in [Remote Access](./remote-access).
