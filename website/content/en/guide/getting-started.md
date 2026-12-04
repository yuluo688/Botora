# Getting started

Botora is a self-hosted AI automation workspace. This guide describes the current development version; features depend on the version you run.

## Requirements

- Windows, macOS or Linux.
- Chrome, Edge or Chromium with sandbox support.
- Run as a regular user; do not disable the browser sandbox.

## Install on Linux

The installer supports x86-64 and ARM64 Linux with systemd and requires `curl`, Python 3 and OpenSSL 3. Obtain `install.sh` from a trusted copy of the project source. Export the maintainer's Ed25519 public key as `BOTORA_UPDATE_PUBLIC_KEY` after obtaining it through a trusted channel. The key uses 64 hexadecimal characters.

```bash
bash install.sh
```

The installer verifies the signed manifest and the archive digest for your architecture before starting Botora and enabling it at boot. It defaults to the latest stable release. Run `bash install.sh v1.2.3` to select a specific tag. The installer uses any active swap or creates and enables a persistent 2 GiB swap file. [GitHub Releases](https://github.com/yuluo688/Botora/releases)

## Build from source

Install Go 1.27.4 and Node.js 24.15.0 or newer. Users with repository access can build on Linux or macOS:

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
make build
cp deploy/botora.example.json config.json
./bin/botora serve -config config.json
```

The default address is `http://127.0.0.1:8787`.

See the repository README for Windows build instructions and release package information.

## First launch

1. Set an administrator password.
2. Configure a model provider, API endpoint and key in application settings, then test the connection and select a model.
3. Create a Bot and start a conversation.

Use HTTPS for external model endpoints. Keep API keys out of source control.

See [Features](./features) for more information.
