# Getting started

Botora runs on Windows, macOS, and Linux. Installation packages appear on [GitHub Releases](https://github.com/yuluo688/Botora/releases) when published. You can also [build from source](#source) or [try the interactive preview](/en/#workspace-preview).

Run Botora as a regular user. Browser automation requires Chrome, Edge, or Chromium with standard sandbox support.

## Install on Windows {#windows}

1. Choose the installer for your device on [GitHub Releases](https://github.com/yuluo688/Botora/releases). Use `botora-setup-windows-amd64.exe` for 64-bit Intel or AMD devices and `botora-setup-windows-arm64.exe` for ARM64 devices.
2. Run the installer and open Botora from the Start menu. The panel is also available from the system tray.

## Install on macOS {#macos}

1. Download `botora-macos.dmg` from [GitHub Releases](https://github.com/yuluo688/Botora/releases). The universal package supports Apple silicon and Intel Macs running macOS 12 or later.
2. Open the disk image, drag Botora to Applications, and double-click it. Botora starts the service and opens the panel in your browser.

The current build uses ad hoc signing. macOS may require confirmation in System Settings → Privacy & Security when you first open the downloaded app.

## Install on Linux {#linux}

The installer supports x86-64 and ARM64 Linux with systemd and requires `curl`, Python 3, and OpenSSL 3. Obtain `install.sh` from a trusted copy of the project source and export the official 64-hex-character Ed25519 release public key as `BOTORA_UPDATE_PUBLIC_KEY`:

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

The installer verifies the signed manifest and the archive digest for your architecture before starting Botora and enabling it at boot. It defaults to the latest stable release. Run `bash install.sh v1.2.3` to select a specific tag. The installer uses any active swap or creates and enables a persistent 2 GiB swap file.

If the release assets or verification key are unavailable, you can [install the systemd service from source](./deployment#linux-source).

## Build from source {#source}

Install Go 1.27.4 and Node.js 24.15.0 or later, then download the source:

```sh
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### Linux and macOS

Install Make. On macOS, the desktop takeover build also requires a C compiler.

```sh
npm --prefix web ci
make build
./bin/botora serve -config deploy/botora.example.json
```

### Windows

Run these commands in PowerShell:

```powershell
npm.cmd --prefix web ci
npm.cmd --prefix web run build
go build -trimpath -o .\bin\botora.exe ./cmd/botora
.\bin\botora.exe serve -config deploy/botora.example.json
```

## First launch {#first-run}

1. **Set up the administrator**. On the computer running Botora, open `http://127.0.0.1:8787` and set an administrator password. It must have at least eight characters and at most 72 bytes, including uppercase and lowercase letters, a digit, and a symbol. When setting up remotely, use the initialization code or one-time link in the startup log.
2. **Add a model**. Go to **Application Settings → Models → Add Provider**. Choose the protocol that matches your provider and enter the API endpoint and key. Test the connection and fetch models, then select at least one model or add its ID manually. Save the provider and set a model as the global default if desired.
3. **Start a conversation**. Create a Bot from the sidebar and assign it a role. Open its conversation and select a model at the top. Send a sample request such as “Turn these notes into an action list.”

To use a ChatGPT Plus or Pro account, choose **Sign in with ChatGPT (Plus / Pro)** when adding a provider. Open the loopback panel on the Botora host to complete authorization, then sync and select available models.

Read [Using the workspace](./workbench) for takeover, files, and routines, or open [Deployment and maintenance](./deployment) for remote access and backups.
