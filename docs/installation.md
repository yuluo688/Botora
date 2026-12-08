<p>
  <strong>English</strong> ·
  <a href="installation.zh-CN.md">简体中文</a>
</p>

# Installation Guide

Botora runs on **Windows**, **macOS**, and **Linux**. Chromium defaults to disabling its sandbox when Botora runs as Linux root. The systemd installer uses the dedicated `botora` account.

> **Availability:** Building from source works today. Prebuilt installers appear on [GitHub Releases](https://github.com/yuluo688/Botora/releases) once version tags are published.

## Prerequisites

- **Browser**: Google Chrome, Microsoft Edge, or Chromium (install `chromium` on Linux ARM64).
- **Source build only**: Go `1.27.4`, Node.js `24.15.0`+, and npm.

---

## Windows

1. Download `botora-setup-windows-amd64.exe` (x64) or `botora-setup-windows-arm64.exe` (ARM64) from [GitHub Releases](https://github.com/yuluo688/Botora/releases) (portable ZIPs are also provided).
2. Run the installer (installs per-user under `%LOCALAPPDATA%\Programs\Botora`; data stays in `%LOCALAPPDATA%\Botora`).
3. Launch **Botora** from the Start menu or system tray.

> **Status:** `amd64` is verified in CI by unit tests, build smoke tests, and Chromium E2E tests; `arm64` is cross-compiled only.

---

## macOS

1. Download the universal `botora-macos.dmg` from [GitHub Releases](https://github.com/yuluo688/Botora/releases) (**macOS 12+**).
2. Drag `Botora.app` into **Applications** and open it (data stays in `~/Library/Application Support/Botora`).

> **Status:** The DMG uses ad hoc signing, so first launch may require confirmation in **System Settings → Privacy & Security**. Desktop takeover requires **Screen Recording** and **Accessibility** permissions. `arm64` is CLI-verified in CI; `amd64` is cross-compiled; GUI launch requires a physical Mac.

---

## Linux

### Option A: Release Installer

On `systemd`-based Linux (`x86-64` or `ARM64`) with `curl` and `root` or `sudo` access, download and run the installer. It selects the latest Stable release by default.

```bash
curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 30 --retry 2 --retry-max-time 45 \
  https://raw.githubusercontent.com/yuluo688/Botora/master/install.sh -o botora-install-linux.sh &&
  bash ./botora-install-linux.sh
```

To choose another release, replace the last command with one of the following. If only Beta releases are available, use `--beta` or a published Beta tag.

```bash
bash ./botora-install-linux.sh --beta     # Latest Beta
bash ./botora-install-linux.sh v1.2.3     # Replace with a published version
```

The archive download shows size, speed and time remaining, with up to three attempts. To resume an interrupted download, rerun the installer as the same user with the version tag it displayed. Partial downloads are stored in `${XDG_CACHE_HOME:-$HOME/.cache}/botora`. The installer verifies SHA-256 before extraction and runs the service installer bundled with the selected release.

The systemd installer replaces the program in `/opt/botora`, keeps data in `/var/lib/botora`, and creates a 2 GiB swap file if none is active. If the new service fails to start or pass its health check, the installer restores the previous binary and service state. After a forced termination, rerun the installer to recover any pending replacement. On success, open `http://127.0.0.1:8787` on the host or use the SSH tunnel below. In-app updates and `botora update` verify Ed25519 signatures.

#### Keep the installation running over SSH

After saving `botora-install-linux.sh`, start it as a separate systemd service. Add `--beta` or a version after the script path to select a release.

```bash
sudo systemd-run --unit=botora-install --collect \
  --property="StandardOutput=append:$PWD/botora-install.log" --property=StandardError=inherit \
  /bin/bash "$PWD/botora-install-linux.sh"
tail -F botora-install.log
```

After reconnecting, run `tail -F botora-install.log` from the same directory to see live download progress and the result. If systemd cannot start the background job, run `sudo journalctl -u botora-install.service -n 50 --no-pager`.

> **Status:** `amd64` is verified in CI via unit tests and CLI smoke tests; `arm64` is cross-compiled only. Desktop takeover requires an active X11 or Wayland session (see [Remote Access & Desktop Control](remote-access.md#desktop-takeover--streaming-requirements)).

### Option B: Install Service from Source

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

> **Firewall notice:** The default unit binds `:8787`. On public servers, block inbound TCP `8787` and initialize over an [SSH tunnel](remote-access.md#first-access--headless-initialization).

Check service status and startup logs (including setup tokens):

```bash
systemctl status botora.service
sudo journalctl -u botora.service -b -n 50 --no-pager
```

---

## Build from Source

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

---

## First Launch

1. **Create the administrator account**: Open `http://127.0.0.1:8787` on the host machine (or use an SSH tunnel / startup setup token remotely).
2. **Add a model provider**: Open **Application Settings → Models → Add Provider**, configure your protocol, endpoint, and key, and select a model (for ChatGPT subscriptions, choose **Sign in with ChatGPT (Plus / Pro)**; see [Models & Providers](models.md)).
3. **Start your first Bot**: Click **New Bot** in the sidebar, define a role, and send a task.

---

## Upgrading

Always stop Botora and run [`botora backup`](configuration.md#backup--restore-procedures) before upgrading:

- **Windows**: Exit from the system tray and run the new installer targeting the same directory.
- **macOS**: Quit Botora from the menu bar and replace `Botora.app` in **Applications**.
- **Linux systemd**: Re-run the one-line installer command (or `sudo bash deploy/linux/install.sh ./bin/botora` for source builds); startup failures roll back automatically.
- **In-app self-update**: Check and apply signed updates in **Application Settings → Updates** or via `botora update`.
