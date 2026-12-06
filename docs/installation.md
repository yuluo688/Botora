<p>
  <strong>English</strong> ·
  <a href="installation.zh-CN.md">简体中文</a>
</p>

# Installation Guide

Botora runs on **Windows**, **macOS**, and **Linux** as an unprivileged user (it refuses to start as `root` / `euid == 0` so Chromium always keeps its standard sandbox enabled).

> **Release vs. Source Availability:** Building from source works immediately across all supported platforms. Prebuilt installers, archives, and Ed25519-signed manifests are produced by [`.github/workflows/build.yml`](../.github/workflows/build.yml) when version tags are published on [GitHub Releases](https://github.com/yuluo688/Botora/releases).

## Prerequisites

- **Browser (required for web automation & browser takeover)**: Google Chrome, Microsoft Edge, or Chromium with standard sandbox support. Botora never disables `--no-sandbox`.
- **Build-from-source toolchain**: Go `1.27.4`, Node.js `24.15.0`+ (recommended), and npm.

---

## Windows

### Installer (When Released)

1. Download the installer matching your CPU architecture from [GitHub Releases](https://github.com/yuluo688/Botora/releases):
   - **64-bit Intel / AMD**: `botora-setup-windows-amd64.exe`
   - **ARM64**: `botora-setup-windows-arm64.exe`
2. Run the installer under the Windows user account that will run Botora (installs per-user by default under `%LOCALAPPDATA%\Programs\Botora`, with data stored separately in `%LOCALAPPDATA%\Botora`).
3. Launch **Botora** from the Start menu or system tray (`botora-tray.exe`). Use **Open Botora** in the tray menu to reopen the web panel, or **Quit Botora** to stop the service cleanly.

Portable ZIP archives (`botora-windows-amd64.zip`, `botora-windows-arm64.zip`) are also packaged for standalone execution (`botora.exe` + `botora-tray.exe`).

> **Platform status:** Windows `amd64` is verified in CI with unit tests, build smoke tests, and Chromium E2E tests. Windows `arm64` is cross-compiled in CI and has not been executed on ARM64 hardware in CI.

---

## macOS

### Universal DMG (When Released)

1. Download `botora-macos.dmg` from [GitHub Releases](https://github.com/yuluo688/Botora/releases) (universal Apple silicon + Intel binary, requires **macOS 12 or later**).
2. Open the DMG and drag `Botora.app` into **Applications**.
3. Double-click **Botora** to start the background service, launch the menu bar item, and open the web panel. Data is stored in `~/Library/Application Support/Botora`.

> **Signing & Permission Notes:**
> - Release DMGs use **ad hoc signing** (`codesign --force --sign -`). On first launch after downloading from a browser, macOS Gatekeeper may require manual approval under **System Settings → Privacy & Security**.
> - Desktop takeover requires **Screen Recording** and **Accessibility** permissions for `Botora.app` in **System Settings → Privacy & Security**.
> - Apple silicon (`arm64`) builds are verified in CI via unit tests and CLI smoke tests; `amd64` builds are cross-compiled in CI. Interactive `.app` bundle launch and desktop permissions require manual verification on a physical Mac.

---

## Linux

Supports **x86-64 (`amd64`)** and **ARM64 (`arm64`)** Linux distributions running `systemd`.

> **Platform status:** Linux `amd64` is verified in CI via unit tests and CLI smoke tests. Linux `arm64` is cross-compiled in CI. Graphical desktop takeover (X11 / Wayland) requires an active desktop session and host dependencies (see [Remote Access & Desktop Control](remote-access.md#desktop-takeover--streaming-requirements)).

### Option A: Online Release Installer (When Released)

Requires `curl`, Python 3, OpenSSL 3, and `sudo`. Download [`install.sh`](../install.sh) from a trusted copy of the repository and export the official 64-hex-character Ed25519 release public key:

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

To install a specific release tag:

```bash
bash install.sh v1.2.3
```

What `install.sh` does:
1. Downloads `manifest.json` and `manifest.json.sig` over HTTPS and verifies the Ed25519 signature against `BOTORA_UPDATE_PUBLIC_KEY`.
2. Downloads `botora-linux-<arch>.tar.gz` and validates its SHA-256 checksum.
3. Invokes `deploy/linux/install.sh`, which creates an unprivileged `botora` system user, installs `/opt/botora/botora` and `/usr/local/bin/botora`, registers `botora.service`, and stores data in `/var/lib/botora`.
4. Reuses existing active swap (including `zram`), or creates and activates a 2 GiB swap file at `/var/lib/botora-swap/swapfile` (on Btrfs, requires `btrfs-progs` 6.1+).

### Option B: Install Systemd Service from Source

If no release binaries are published yet, build locally as a regular user and install the `systemd` service:

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

> **Firewall notice:** The default systemd unit listens on `:8787` across all interfaces so it is reachable over SSH or reverse proxies. Before opening `botora.service` on a public host, block inbound TCP `8787` at your firewall or cloud security group and initialize over an SSH tunnel (see [Remote Access](remote-access.md#first-access--headless-initialization)).

### Verify Service Status

```bash
systemctl is-active botora.service
systemctl is-enabled botora.service
curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup
```

Check service logs with:

```bash
sudo journalctl -u botora.service -b -n 80 --no-pager
```

---

## Build from Source

Clone the repository with Go `1.27.4` and Node.js `24.15.0`+ installed:

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### Development Mode (Hot-Reload Frontend)

1. Start the Vite dev server:

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. In another terminal, start the Go preview server:

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. Open **`http://localhost:5173`** (use `localhost`, not `127.0.0.1`, to match [`web/vite.config.ts`](../web/vite.config.ts) proxy and Origin rules). Preview data is stored under `./data/ui-dev-preview`.

### Production Single Binary

**Linux & macOS** (on macOS, `Makefile` sets `CGO_ENABLED=1` and `MACOSX_DEPLOYMENT_TARGET=12.0` so ScreenCaptureKit/VideoToolbox and AppKit desktop integration compile; requires a C compiler):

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
go build -trimpath -ldflags="-s -w" -o bin/rainprobe.exe ./cmd/rainprobe
go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/botora-tray.exe ./cmd/botora-tray
```

Run diagnostics and start the server with a loopback configuration (`config.json`):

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

---

## First Launch

1. **Create the administrator account**: Open `http://127.0.0.1:8787` on the host machine (or use an SSH tunnel / startup setup token remotely) and set a password (8+ characters, max 72 bytes, containing uppercase, lowercase, digit, and symbol).
2. **Add a model provider**: Open **Application Settings → Models → Add Provider**. Choose a protocol (`OpenAI Responses`, `OpenAI Chat Completions`, `Anthropic Messages`, or `Google Gemini`), enter your API endpoint and key, click **Test & Fetch Models**, and select at least one model. For ChatGPT subscriptions, select **Sign in with ChatGPT (Plus / Pro)** (see [Models & Providers](models.md)).
3. **Start your first Bot**: Click **New Bot** in the sidebar, define a role, select a model in the chat header, and send a task.

---

## Upgrading

Always stop Botora and run [`botora backup`](configuration.md#backup--restore-procedures) before upgrading:

- **Windows installer**: Exit Botora from the system tray and run the new installer targeting the same directory.
- **macOS DMG**: Quit Botora from the menu bar and replace `Botora.app` in **Applications**.
- **Linux systemd**: Re-run `install.sh` (or `sudo bash deploy/linux/install.sh ./bin/botora` for source builds). `deploy/linux/install.sh` validates readiness and rolls back the binary if startup fails.
- **In-app self-update**: Supported non-dev, writable installations (or systemd services configured with `RestartForceExitStatus=42`) can check and apply Ed25519-signed updates in **Application Settings → Updates** or via `botora update`.
