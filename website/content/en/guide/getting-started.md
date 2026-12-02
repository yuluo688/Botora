# Getting started

Botora is a self-hosted AI automation workspace. This guide describes the current development version; features depend on the version you run.

## Requirements

- Windows, macOS or Linux.
- Chrome, Edge or Chromium with sandbox support.
- Run as a regular user; do not disable the browser sandbox.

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
