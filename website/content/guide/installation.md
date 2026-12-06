# Installation Guide

Botora runs on **Windows**, **macOS**, and **Linux** as a regular unprivileged user (it refuses to start as `root` / `euid == 0` so Chromium always keeps standard sandboxing enabled).

> **Release vs. Source Availability:** Building from source works immediately on all supported platforms. Prebuilt installers, archives, and Ed25519-signed manifests are produced by [`.github/workflows/build.yml`](https://github.com/yuluo688/Botora/blob/master/.github/workflows/build.yml) when release tags are published on [GitHub Releases](https://github.com/yuluo688/Botora/releases).

## Prerequisites

- **Browser**: Google Chrome, Microsoft Edge, or Chromium with standard sandbox support.
- **Build-from-source toolchain**: Go `1.27.4`, Node.js `24.15.0`+, and npm.

---

## Windows {#windows}

1. Download the installer matching your architecture from [GitHub Releases](https://github.com/yuluo688/Botora/releases):
   - **64-bit Intel / AMD**: `botora-setup-windows-amd64.exe`
   - **ARM64**: `botora-setup-windows-arm64.exe`
2. Run the installer under the Windows user account that will run Botora. By default it installs per-user under `%LOCALAPPDATA%\Programs\Botora` and stores data in `%LOCALAPPDATA%\Botora`.
3. Launch **Botora** from the Start menu or system tray (`botora-tray.exe`). Use **Open Botora** in the tray menu to return to the panel, or **Quit Botora** to stop the service.

Portable ZIP archives (`botora-windows-amd64.zip`, `botora-windows-arm64.zip`) are also built for standalone usage.

> **Verification status:** Windows `amd64` is verified in CI by unit tests, build smoke tests, and Chromium E2E tests. Windows `arm64` is cross-compiled in CI and not executed on ARM64 hardware in CI.

---

## macOS {#macos}

1. Download `botora-macos.dmg` from [GitHub Releases](https://github.com/yuluo688/Botora/releases) (universal Apple silicon + Intel package, requires **macOS 12 or later**).
2. Open the DMG and drag `Botora.app` into **Applications**.
3. Double-click **Botora** to start the background service, menu bar app, and browser panel. Data is saved in `~/Library/Application Support/Botora`.

> **Signing & permissions:**
> - Release DMGs use **ad hoc signing** (`codesign --force --sign -`). On first launch, macOS Gatekeeper may require confirmation in **System Settings → Privacy & Security**.
> - Desktop takeover requires **Screen Recording** and **Accessibility** permissions for `Botora.app`.
> - Apple silicon (`arm64`) is verified in CI via unit tests and CLI smoke tests; `amd64` is cross-compiled in CI. Interactive `.app` bundle launch and macOS permissions require verification on a physical Mac.

---

## Linux {#linux}

Supports **x86-64 (`amd64`)** and **ARM64 (`arm64`)** distributions with `systemd`.

> **Verification status:** Linux `amd64` is verified in CI via unit tests and CLI smoke tests; Linux `arm64` is cross-compiled in CI. Graphical desktop takeover requires a local X11 or Wayland session (see [Browser & Host Control](./host-control#desktop-streaming)).

### Online Release Installer (When Released)

Requires `curl`, Python 3, OpenSSL 3, and `sudo`. Download [`install.sh`](https://github.com/yuluo688/Botora/blob/master/install.sh) from a trusted copy of the repository and export the official 64-hex Ed25519 verification key:

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

Pass a tag such as `bash install.sh v1.2.3` to pin a specific release. The installer verifies `manifest.json.sig` and the archive SHA-256 digest, sets up `/opt/botora/botora` and `/usr/local/bin/botora` running as an unprivileged `botora` user, stores data in `/var/lib/botora`, and creates a 2 GiB swap file at `/var/lib/botora-swap/swapfile` if no swap is active (Btrfs requires `btrfs-progs` 6.1+).

### Install Systemd Service from Source {#linux-source}

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

> **Firewall notice:** The default systemd unit binds `:8787` across all interfaces. On a public server, block inbound TCP `8787` at your firewall before installing and initialize over an [SSH tunnel](./remote-access#first-access).

Verify the service:

```bash
systemctl is-active botora.service
systemctl is-enabled botora.service
curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup
```

View startup logs (and any remote setup token):

```bash
sudo journalctl -u botora.service -b -n 80 --no-pager
```

---

## Build from Source {#source}

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### Development Mode (Vite + Go)

1. Start the frontend dev server:

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. In another terminal, start the backend preview instance:

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. Open **`http://localhost:5173`** (use `localhost`, not `127.0.0.1`).

### Production Single Binary

**Linux & macOS** (requires `make`; macOS desktop capture requires Xcode Command Line Tools / C compiler because `Makefile` enables `CGO_ENABLED=1` and `MACOSX_DEPLOYMENT_TARGET=12.0`):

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

Run diagnostics and start with a local config (`config.json`):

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
