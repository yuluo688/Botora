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

#### Release mirrors

Add a trusted HTTPS mirror with `--add-mirror`. You can repeat the option to add more. The installer tests GitHub and the configured mirrors in parallel in about five seconds, measuring response time and speed with a small archive download. It prefers GitHub's version information and SHA-256 when available.

```bash
bash botora.sh --add-mirror https://mirror.example.com/Botora/releases --beta
```

Use `--mirror` to select one Release source directly and skip speed tests.

```bash
bash botora.sh --mirror https://mirror.example.com/Botora/releases v1.2.3
```

Replace the example with your mirror's base URL. The mirror serves `/download/<tag>/SHA256SUMS` and `/download/<tag>/botora-linux-<arch>.tar.gz`. To resolve the latest Stable release, `/latest` redirects to a URL ending in `/tag/<tag>`. The latest Beta uses `/download/channel-beta/manifest.json`. For an asset-only mirror, pass a tag or use `--add-mirror` when another source can resolve the version.

Automatic selection can switch sources after a failed transfer or 30 seconds below 1 KiB/s. Before resuming on another source, the installer rechecks that its SHA-256 matches for the selected tag. Remove the mirror options to use GitHub directly. Each source supplies its archive and checksum, so only configure mirrors you trust.

The archive download shows size, speed and time remaining, with up to three attempts. To resume an interrupted download, rerun the installer as the same user with the version tag it displayed. Partial downloads are stored in `${XDG_CACHE_HOME:-$HOME/.cache}/botora`. The installer verifies SHA-256 before extraction and runs the service installer bundled with the selected release.

The systemd installer replaces the program in `/opt/botora`, keeps data in `/var/lib/botora`, and creates a 2 GiB swap file if none is active. If the new service fails to start or pass its health check, the installer restores the previous binary and service state. After a forced termination, rerun the installer to recover any pending replacement. In-app updates and `botora update` verify Ed25519 signatures.

The one-click installer prints the detected public URL after checking that Botora accepts direct HTTP at that address. It opens TCP `8787` in an active UFW or firewalld firewall and prints the setup code and link for a new instance. Open the printed link to create the administrator password. Cloud security groups also need inbound TCP `8787`. If public access is unavailable, the installer prints `http://127.0.0.1:8787` for local access or SSH forwarding.

#### Keep the installation running over SSH

For a background install, run only the `curl` part before `&&` in an install command above, then start the service. Append `--beta`, a tag, or mirror options to the script path.

```bash
log=$(mktemp "$PWD/botora.XXXXXX.log") &&
sudo systemd-run --unit=botora-install --collect \
  -p "StandardOutput=append:$log" -p StandardError=inherit /bin/bash "$PWD/botora.sh" &&
tail -F "$log"
```

The download progress and setup link appear in the private `botora.*.log` file created by the command. After reconnecting, follow that same file with `tail -F`. If systemd cannot start the job, run `sudo journalctl -u botora-install.service -n 50 --no-pager`.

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
2. **Add a model provider**: Open **Application Settings → Models → Add Provider**, configure your protocol, endpoint, and key, and select a model (for ChatGPT subscriptions, choose **ChatGPT Sign-In**; see [Models & Providers](models.md)).
3. **Start your first Bot**: Click **New Bot** in the sidebar, define a role, and send a task.

---

## Upgrading

Always stop Botora and run [`botora backup`](configuration.md#backup--restore-procedures) before upgrading:

- **Windows**: Exit from the system tray and run the new installer targeting the same directory.
- **macOS**: Quit Botora from the menu bar and replace `Botora.app` in **Applications**.
- **Linux systemd**: Re-run the release installer or use `sudo bash deploy/linux/install.sh ./bin/botora` for a source build. Startup failures roll back automatically.
- **In-app self-update**: Check and apply signed updates in **Application Settings → Updates** or via `botora update`.

---

## Uninstalling

- **Windows**: Uninstall **Botora** from Windows **Settings → Apps**. The uninstaller keeps `%LOCALAPPDATA%\Botora` by default unless you choose to remove local data.
- **macOS**: Quit **Botora** from the menu bar and move `Botora.app` from **Applications** to the Trash. Data remains in `~/Library/Application Support/Botora` unless you delete it manually.
- **Linux systemd**:

  Run the official uninstaller to stop and remove `botora.service`, `/opt/botora`, and `/usr/local/bin/botora` while preserving user data (`/var/lib/botora`), backups (`/var/lib/botora-backups`), and Botora-created swap (`/var/lib/botora-swap`):

  ```bash
  curl -fsSL --proto '=https' -o botora-uninstall.sh https://yuluo688.github.io/Botora/uninstall.sh && bash botora-uninstall.sh
  ```

  If the website is unavailable, use jsDelivr or [GitHub Raw](https://raw.githubusercontent.com/yuluo688/Botora/master/uninstall.sh), or run `bash uninstall.sh` directly from a cloned repository or extracted Linux release archive:

  ```bash
  curl -fsSL --proto '=https' -o botora-uninstall.sh https://cdn.jsdelivr.net/gh/yuluo688/Botora@master/uninstall.sh && bash botora-uninstall.sh
  ```

  > **Data removal (`--purge`):** Back up any data you want to keep with [`botora backup`](configuration.md#backup--restore-procedures) first. Passing `--purge` permanently deletes `/var/lib/botora`, `/var/lib/botora-backups`, the installer download cache (`${XDG_CACHE_HOME:-$HOME/.cache}/botora`), and the `botora` system account.

  ```bash
  bash botora-uninstall.sh --purge
  ```

  Botora-created swap (`/var/lib/botora-swap` and its systemd swap unit) remains preserved by default—even with `--purge`—to avoid OOM failures on low-memory hosts. Pass `--remove-swap` (alone or with `--purge`) if you also want to deactivate and delete it:

  ```bash
  bash botora-uninstall.sh --purge --remove-swap
  ```

  Any UFW or firewalld rule opened for TCP `8787` is left untouched; the uninstaller reports detected rules so you can remove them manually if no longer needed.
