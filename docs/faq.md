<p>
  <strong>English</strong> ·
  <a href="faq.zh-CN.md">简体中文</a>
</p>

# FAQ & Troubleshooting

## General & Releases

### Are prebuilt installers already published?

Check [GitHub Releases](https://github.com/yuluo688/Botora/releases). When no release tag is published yet, you can build directly from source on Windows, macOS, and Linux in minutes—see the [Installation Guide](installation.md#build-from-source).

### Which platforms and architectures are tested in CI?

- **Windows `amd64`**: Unit tests, `go vet`, frontend checks, CLI smoke tests, and Chromium browser E2E tests run in CI.
- **Linux `amd64`**: Unit tests, `go vet`, frontend checks, and CLI smoke tests run in CI.
- **macOS `arm64`**: Unit tests, `go vet`, frontend checks, and CLI smoke tests (`CGO_ENABLED=1`) run in CI.
- **Cross-compiled targets (`windows-arm64`, `linux-arm64`, `darwin-amd64`)**: Compiled in CI but not executed on target hardware in CI.
- **Desktop GUI / H.264 takeover**: Requires an active interactive desktop session and OS permissions, so desktop streaming is verified manually outside headless CI.

### Can Botora run without an external database or Docker?

Yes. Botora uses pure-Go SQLite (`modernc.org/sqlite`) in WAL mode and embeds the built Vue frontend into a single executable—no PostgreSQL, Redis, or container runtime is required.

---

## Startup & Setup Issues

### The web panel fails to open

- **Linux systemd**: Check `sudo systemctl status botora.service` and `sudo journalctl -u botora.service -b -n 80 --no-pager`.
- **Standalone process**: Check terminal output for port conflicts (`:8787` in use) or invalid JSON fields (`DisallowUnknownFields`). Ensure `listen` and `public_origin` match the URL you open.
- **Chromium startup under Linux root** uses `--no-sandbox` by default. If the Bot selected `no_sandbox: false`, Chromium can refuse to start under that account. Omit the override to use the Linux root default on the next launch.

### Botora asks for initial administrator setup again after restarting

Confirm the service is running under the same OS user account and using the same `-config` file and `data_dir`. Changing the user account changes the default OS user data directory.

### I see a SQLite schema version error on startup

Current Botora uses SQLite schema `v2` (`internal/store/schema.go`). Databases created by earlier pre-release `v1` schemas are refused on startup instead of being silently modified; back up with the older build first and start the new build against a fresh `data_dir`.

---

## Remote Access & Reverse Proxy Issues

### Local access works, but remote access fails

- **Tailscale**: Verify both devices are signed in to the same Tailnet, Tailscale ACLs allow access, and **MagicDNS** + **HTTPS certificates** are enabled if using `https://*.ts.net`.
- **Custom domain**: Check DNS `A`/`AAAA` records, firewall rules (`80`/`443` open to Caddy, `8787` blocked externally), and verify the HTTPS URL is listed in **Application Settings → Remote Access → Allowed IPs or Domains**.

### Saving settings or logging in returns `403` (Invalid Origin)

Botora enforces strict `Origin` checks. Ensure:
1. You access the panel using the exact scheme, domain, and non-default port configured in `public_origin`, `allowed_origins`, or **Allowed IPs or Domains**.
2. Your reverse proxy preserves the original `Host` header and forwards `X-Forwarded-Proto: https` (Caddy does this automatically).

### Caddy returns `502 Bad Gateway`

Run `curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup` on the server. If it fails, Botora is either stopped or listening on a different port/interface than Caddy's `reverse_proxy` target.

---

## Models & ChatGPT OAuth

### Model requests fail or time out

1. Verify the protocol matches your provider (`OpenAI Responses` vs `OpenAI Chat Completions` vs `Anthropic Messages` vs `Google Gemini`) in **Application Settings → Models**.
2. Click **Test & Fetch Models** to verify connectivity and authentication.
3. For OpenAI Responses compatibility debugging, run [`rainprobe`](models.md#diagnostic-probe-rainprobe).

### How do I sign in with ChatGPT OAuth on a headless or remote server?

You can sign in directly from the remote Web UI: start **ChatGPT Sign-In**, open the authorization page in your browser, and paste the redirected `http://127.0.0.1:.../auth/callback?...` URL back into Botora. Alternatively, use SSH local port forwarding on port `1455` (`ssh -N -L 1455:127.0.0.1:1455 user@server`) with the Web UI or `botora chatgpt-oauth login`, or transfer credentials with `export` / `import`. See [Models & Providers](models.md#chatgpt-oauth).

---

## Browser & Desktop Takeover

### Browser automation or takeover fails to launch

- Ensure Chrome, Microsoft Edge, or Chromium is installed and executable by the Botora service user, or set `browser_executable` in `config.json`.
- Run `botora doctor -config <file>` (after stopping the server) to diagnose browser detection, egress proxy startup, and browser launch.
- Check host memory—each browser workspace reserves headroom (`224 MiB`) and scales concurrency dynamically.

### Desktop takeover shows an error or no H.264 stream

- **Windows**: Must run in an interactive logged-in desktop session (not Session 0) with `ffmpeg` (`ddagrab` + `libx264`) in `PATH`.
- **macOS**: Requires a `CGO_ENABLED=1` build and **Screen Recording** + **Accessibility** permissions under **System Settings → Privacy & Security**.
- **Linux**: Requires a graphical X11 (`DISPLAY` + `x11grab` + XTEST) or Wayland (`ScreenCast`/`RemoteDesktop` portal + PipeWire + GStreamer `pipewiresrc` + `ffmpeg`) session.
- **Behind Cloudflare Tunnel / strict NAT**: Configure `BOTORA_CLOUDFLARE_TURN_KEY_ID` and `BOTORA_CLOUDFLARE_TURN_API_TOKEN`, or set `desktop_video_ip` when connecting over a direct interface/Tailscale IP.
