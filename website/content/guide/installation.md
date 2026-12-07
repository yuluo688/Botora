# Installation Guide

Botora runs on **Windows**, **macOS**, and **Linux**. Chromium defaults to disabling its sandbox when Botora runs as Linux root. The systemd installer uses the dedicated `botora` account.

> **Availability:** Building from source works today. Prebuilt installers appear on [GitHub Releases](https://github.com/yuluo688/Botora/releases) once version tags are published.

## Prerequisites

- **Browser**: Google Chrome, Microsoft Edge, or Chromium (install `chromium` on Linux ARM64).
- **Source build only**: Go `1.27.4`, Node.js `24.15.0`+, and npm.

---

## Windows {#windows}

1. Download `botora-setup-windows-amd64.exe` (x64) or `botora-setup-windows-arm64.exe` (ARM64) from [GitHub Releases](https://github.com/yuluo688/Botora/releases) (portable ZIPs are also provided).
2. Run the installer (installs per-user under `%LOCALAPPDATA%\Programs\Botora`; data stays in `%LOCALAPPDATA%\Botora`).
3. Launch **Botora** from the Start menu or system tray.

> **Status:** `amd64` is verified in CI by unit tests, build smoke tests, and Chromium E2E tests; `arm64` is cross-compiled only.

---

## macOS {#macos}

1. Download the universal `botora-macos.dmg` from [GitHub Releases](https://github.com/yuluo688/Botora/releases) (**macOS 12+**).
2. Drag `Botora.app` into **Applications** and open it (data stays in `~/Library/Application Support/Botora`).

> **Status:** The DMG uses ad hoc signing, so first launch may require confirmation in **System Settings → Privacy & Security**. Desktop takeover requires **Screen Recording** and **Accessibility** permissions. `arm64` is CLI-verified in CI; `amd64` is cross-compiled; GUI launch requires a physical Mac.

---

## Linux {#linux}

### One-Line Installer (When Released)

For `systemd`-based Linux (`x86-64` / `ARM64`) with `curl` and `root` or `sudo` access:

```bash
curl -fsSL https://github.com/yuluo688/Botora/releases/latest/download/botora-install-linux.sh | bash
```

- Pin a version: pass a tag at the end (`... | bash -s -- v1.2.3`).
- Automatically verifies SHA-256, installs to `/opt/botora`, and enables `botora.service` (data in `/var/lib/botora`; creates a 2 GiB swap file if none is active).
- Subsequent in-app or `botora update` upgrades verify Ed25519 signatures automatically.

> **Status:** `amd64` is verified in CI via unit tests and CLI smoke tests; `arm64` is cross-compiled only. Desktop takeover requires an active X11 or Wayland session (see [Browser & Host Control](./host-control#desktop-streaming)).

### Install Service from Source {#linux-source}

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

> **Firewall notice:** The default unit binds `:8787`. On public servers, block inbound TCP `8787` and initialize over an [SSH tunnel](./remote-access#first-access).

Check service status and startup logs (including setup tokens):

```bash
systemctl status botora.service
sudo journalctl -u botora.service -b -n 50 --no-pager
```

---

## Build from Source {#source}

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### Development Mode

1. Start the frontend:

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. In a second terminal, start the backend:

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. Open **`http://localhost:5173`** (use `localhost`, not `127.0.0.1`).

### Production Single Binary

**Linux & macOS** (requires `make`; macOS requires Xcode Command Line Tools):

```bash
npm --prefix web ci
make build
```

**Windows (PowerShell)**:

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/botora-tray.exe ./cmd/botora-tray
```

Run checks and start with a loopback `config.json`:

```json
{
  "listen": "127.0.0.1:8787",
  "public_origin": "http://127.0.0.1:8787"
}
```

```bash
./bin/botora doctor -config ./config.json
./bin/botora serve -config ./config.json
```

Continue to [Models & Providers](./models) or [First Launch](./getting-started#first-run).
