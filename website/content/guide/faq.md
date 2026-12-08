# FAQ & Troubleshooting

## Releases & Platform Status

### Are prebuilt installers available yet?

Release assets are published to [GitHub Releases](https://github.com/yuluo688/Botora/releases) when version tags are cut. Until a tag is published—or whenever you prefer building locally—follow [Build from Source](./installation#source).

### What is verified by CI?

- **Windows `amd64`**: Unit tests, `go vet`, frontend checks, CLI smoke tests, and Chromium E2E tests run in CI.
- **Linux `amd64`**: Unit tests, `go vet`, frontend checks, and CLI smoke tests run in CI.
- **macOS `arm64`**: Unit tests, `go vet`, frontend checks, and `CGO_ENABLED=1` CLI smoke tests run in CI.
- **Cross-compiled targets (`windows-arm64`, `linux-arm64`, `darwin-amd64`)**: Compiled in CI; not executed on target hardware in CI.
- **Desktop GUI & H.264 takeover**: Requires a real graphical session and OS permissions; verified manually outside headless CI.

### Do I need Docker, PostgreSQL, or Redis?

No. Botora runs as a single executable with embedded Vue assets and pure-Go SQLite (`modernc.org/sqlite` WAL mode).

---

## Common Issues

| Symptom | What to Check |
| --- | --- |
| **Panel fails to open** | On Linux, inspect `systemctl status botora.service` and `journalctl -u botora.service -b -n 80`. For standalone runs, check for port `:8787` conflicts and unknown config JSON keys. |
| **Local works, remote fails** | Check Tailscale ACLs, MagicDNS/HTTPS certs, domain DNS, Caddy config, and firewall rules (`80`/`443` open, `8787` blocked publicly). Verify the exact origin in **Application Settings → Remote Access**. |
| **Login or saving settings returns `403`** | Ensure the browser URL's scheme, hostname, and port exactly match `public_origin`, `allowed_origins`, or **Allowed IPs or Domains**, and confirm your reverse proxy preserves `Host` and sends `X-Forwarded-Proto: https`. |
| **Caddy returns `502`** | Run `curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup` on the server to confirm Botora is listening where Caddy expects. |
| **Setup prompt reappears after restart** | Verify the OS user account, `-config` flag, and `data_dir` haven't changed. |
| **Model requests fail** | Check that the protocol (`responses`, `chat_completions`, `anthropic`, `gemini`), endpoint URL, API key, and model ID match upstream in **Models**. Use [`rainprobe`](./models#rainprobe) for Responses endpoints. |
| **Browser fails to launch** | Confirm sandbox-capable Chrome, Edge, or Chromium is installed for the service account, or set `browser_executable`. Run `botora doctor` while stopped. |
| **Desktop takeover fails or shows no video** | Check [Browser & Host Control](./host-control#desktop-streaming) platform requirements (interactive session, FFmpeg/`ddagrab`, macOS permissions, Linux X11/Wayland Portal + PipeWire + GStreamer). Behind Cloudflare Tunnel or strict NAT, configure Cloudflare TURN env vars or `desktop_video_ip`. |

### How do I sign in with ChatGPT OAuth on a headless or remote server?

You can sign in directly from the remote Web UI by pasting the redirected `http://127.0.0.1:.../auth/callback?...` URL back into Botora. Alternatively, use SSH local port forwarding (`ssh -N -L 1455:127.0.0.1:1455 user@server`) and `botora chatgpt-oauth login`, or export and import credentials via `botora chatgpt-oauth export` / `import`. See [Models & Providers](./models#chatgpt-oauth).
