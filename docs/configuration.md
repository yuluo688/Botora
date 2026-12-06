<p>
  <strong>English</strong> ·
  <a href="configuration.zh-CN.md">简体中文</a>
</p>

# Configuration, Limits & CLI Reference

Botora can run with zero configuration file (`botora serve`), or load a JSON configuration file via `-config <path>`.

## JSON Configuration Fields

Configuration files are decoded strictly (`DisallowUnknownFields`—any unknown field causes startup failure). See [`deploy/botora.example.json`](../deploy/botora.example.json) for a starter template.

| Field | Default | Description |
| --- | --- | --- |
| `listen` | `:8787` | Primary TCP listen address (`:port`, loopback IP, or Tailscale IP) |
| `public_origin` | `http://127.0.0.1:8787` | Local panel origin or public HTTPS reverse-proxy origin |
| `allowed_origins` | empty | Additional trusted origins (`https://`, loopback HTTP, Tailscale IP, `*.ts.net`) |
| `data_dir` | OS data dir | Root directory for `botora.sqlite`, `.application-key`, attachments, Bot workspaces, and browser profiles |
| `browser_executable` | auto-detected | Custom Chrome / Microsoft Edge / Chromium executable path |
| `desktop_video_ip` | empty | Pin desktop WebRTC ICE candidate to a single unicast IP (mutually exclusive with Cloudflare TURN) |
| `login_client_ip_header` | empty | Client IP header behind HTTPS proxies (`X-Forwarded-For` or `CF-Connecting-IP`) for login rate limiting |
| `tailscale` | empty | Initial Tailscale configuration (`mode`: `off` / `client` / `tsnet`); when omitted, hot-configured and encrypted in the Web UI |
| `remote_access` | empty | Initial remote access policy (`local_only`, `require_https`, direct `listen`, `origins`); once saved in the Web UI, panel settings take precedence |
| `limits` | standard defaults | Optional capacity limit overrides and `resource_aware` memory scaling (see [`internal/limits/limits.go`](../internal/limits/limits.go)) |

## Capacity Limits (`limits`)

By default (`internal/limits/limits.go`), Botora enforces streaming-safe limits designed to work comfortably even on 2-core / 2 GiB hosts. Setting `"limits": { "resource_aware": true }` automatically scales selected limits down on `< 2 GiB` hosts and up on `>= 8 GiB` hosts. You can also override any individual field in JSON:

| JSON Key | Standard Default | `< 2 GiB` (`resource_aware`) | `>= 8 GiB` (`resource_aware`) |
| --- | --- | --- | --- |
| `chat_input_file_max_bytes` | `128 MiB` | `64 MiB` | `128 MiB` |
| `chat_input_file_max_count` | `20` | `20` | `20` |
| `chat_input_image_max_bytes` | `16 MiB` | `8 MiB` | `16 MiB` |
| `chat_input_image_max_count` | `10` | `10` | `10` |
| `chat_message_max_total_bytes` | `512 MiB` | `256 MiB` | `1 GiB` |
| `workspace_file_max_bytes` | `2 GiB` | `1 GiB` | `4 GiB` |
| `workspace_text_editor_max_bytes` | `4 MiB` | `2 MiB` | `8 MiB` |
| `bot_attachment_max_bytes` | `256 MiB` | `128 MiB` | `256 MiB` |
| `bot_turn_attachment_total_bytes` | `512 MiB` | `256 MiB` | `1 GiB` |
| `bot_attachment_max_count` | `10` | `10` | `10` |
| `browser_download_attachment_max_bytes` | `256 MiB` | `128 MiB` | `256 MiB` |
| `browser_recording_max_bytes` | `256 MiB` | `128 MiB` | `256 MiB` |
| `screenshot_max_bytes` | `16 MiB` | `16 MiB` | `16 MiB` |
| `host_read_max_bytes` | `128 KiB` | `128 KiB` | `128 KiB` |
| `host_write_max_bytes` | `4 MiB` | `2 MiB` | `4 MiB` |
| `host_edit_max_bytes` | `32 MiB` | `8 MiB` | `64 MiB` |
| `attachment_text_preview_bytes` | `32 KiB` | `32 KiB` | `32 KiB` |
| `attachment_text_preview_total_bytes` | `128 KiB` | `128 KiB` | `128 KiB` |

> All byte fields accept integer byte counts (e.g. `134217728` for 128 MiB) and must be strictly positive. See [`internal/limits/limits.go`](../internal/limits/limits.go) for the full list of 27 tunable fields.

## Runtime Environment Variables

See [`.env.example`](../.env.example). Botora reads variables directly from its process environment and automatically strips sensitive deployment variables (`RAINCPA_API_KEY`, `BOTORA_MODEL_API_KEY`, `BOTORA_UPDATE_GITHUB_TOKEN`) before launching Chromium or host child processes.

- **Browser & Workspace Idle Recycling**:
  - `BOTORA_BROWSER_IDLE` — Idle browser recycle timeout (default `1m`).
  - `BOTORA_WORKSPACE_IDLE` — Idle persistent workspace browser recycle timeout (defaults to `3m` on ≤ 4 GiB RAM hosts, `10m` otherwise).
  - `BOTORA_WORKSPACE_IDLE_MAX` — Maximum number of retained idle workspace browser instances.
- **Desktop WebRTC TURN Relay**:
  - `BOTORA_CLOUDFLARE_TURN_KEY_ID`, `BOTORA_CLOUDFLARE_TURN_API_TOKEN` — Request on-demand 4-hour Cloudflare TURN credentials when `desktop_video_ip` is not set.
- **Self-Update & Diagnostics**:
  - `BOTORA_UPDATE_PUBLIC_KEY` — Optional override 64-hex Ed25519 public key for self-update manifest verification (release binaries embed the official key automatically).
  - `BOTORA_UPDATE_MANIFEST_URL` — Custom HTTPS manifest URL override.
  - `BOTORA_UPDATE_STARTUP_DELAY`, `BOTORA_UPDATE_CHECK_INTERVAL` — Background update check timing.
  - `BOTORA_UPDATE_GITHUB_API_BASE`, `BOTORA_UPDATE_GITHUB_TOKEN` — Custom GitHub API base or token for private release repositories.
  - `BOTORA_TRACE_TURNS` — Enable detailed turn tracing logs when non-empty.
  - `GOMEMLIMIT` — Override Go's soft heap target (when unset, Botora sets `total_ram / 4` clamped between `128 MiB` and `4 GiB` to leave headroom for Chromium).
- **Model Probe CLI**:
  - `RAINCPA_API_KEY` — API key read by `cmd/rainprobe` when `-key-file` is not specified.

---

## Default Data Directories

When `data_dir` is omitted in config, Botora uses the account's standard directory:

| Installation | Default `data_dir` |
| --- | --- |
| **Windows** | `%LOCALAPPDATA%\Botora` |
| **macOS** | `~/Library/Application Support/Botora` |
| **Linux (regular user)** | `$XDG_DATA_HOME/botora`, or `~/.local/share/botora` when unset |
| **Linux systemd installer** | `/var/lib/botora` |

This directory holds `botora.sqlite` (WAL mode, schema baseline `v2`), `.application-key`, `.botora.lock`, attachments, per-Bot `workspace/` folders, and `bots/<bot_id>/browser-workspace/` Chromium profiles.

---

## CLI Commands & Operations

- **`botora serve [-config <file>] [-open]`**
  Starts the Botora server. `-open` automatically opens the default browser when serving on a local loopback HTTP origin.
- **`botora doctor [-config <file>]`**
  Reports OS/architecture, user identity, and `data_dir`; initializes/verifies SQLite (`v2`); checks Chromium discovery, egress proxy startup, and browser version.
- **`botora backup [-config <file>] -to <dir>`**
  Creates a consistent offline backup of the data directory (`botora.sqlite`, `.application-key`, attachments, workspaces, and browser profiles). Stop the running Botora service first; `<dir>` must be outside `data_dir`, have an existing parent directory, and not yet exist.
- **`botora workspace-check [-config <file>] -bot <id> -module <wasm> -input <file>`**
  Runs a WASI-free WebAssembly check module (`tetratelabs/wazero`) against a file inside a Bot's workspace as a regular user.
- **`botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [options]`**
  Manages ChatGPT Plus / Pro OAuth accounts and credential export/import from the CLI (see [Models & Providers](models.md#chatgpt-oauth)).
- **`botora update <check|download|apply|keygen|sign> [options]`**
  Checks, downloads, and applies Ed25519-signed self-updates (`-channel stable|beta`, `-mirror`, `-manifest-url`, `-yes`, `-skip-backup`), or generates/signs release manifests (`keygen`, `sign`).
- **`botora version`** (or `--version`)
  Prints the embedded `buildinfo.Version`.
- **`rainprobe [-config deploy/rainprobe.example.json] [-key-file <path>] [-timeout 90s]`**
  Runs a two-turn synthetic tool-calling verification against an OpenAI Responses endpoint.

---

## Backup & Restore Procedures

### Creating an Offline Backup

1. **Stop Botora**:
   - **Windows / macOS**: Choose **Quit Botora** from the tray or menu bar.
   - **Linux systemd**: `sudo systemctl stop botora.service`
   - **Standalone process**: Press `Ctrl+C` in the terminal.
2. **Run `botora backup`**:

**Linux systemd**:

```bash
sudo install -d -m 0700 -o botora -g botora /var/lib/botora-backups
backup="/var/lib/botora-backups/$(date +%Y%m%d-%H%M%S)"
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora backup -to "$backup"
sudo systemctl start botora.service
```

**Windows installer (PowerShell)**:

```powershell
& "$env:LOCALAPPDATA\Programs\Botora\botora.exe" backup -to "$env:USERPROFILE\botora-backup-01"
```

**macOS app bundle**:

```bash
"/Applications/Botora.app/Contents/MacOS/botora" backup -to "$HOME/botora-backup-01"
```

**Standalone binary**:

```bash
./bin/botora backup -config ./config.json -to ./botora-backup-01
```

### Restoring from Backup

1. Confirm the backup contains both `botora.sqlite` and `.application-key`, and use a Botora binary matching schema version `v2`.
2. Stop Botora and rename the existing `data_dir` aside as a local safety copy.
3. Copy the backup directory into place, ensure the service user owns and can read/write it (e.g., `botora:botora` for systemd), and start Botora.
4. Sign in with the original administrator password and verify providers, conversations, and workspace files.

> **Security warning:** Backups contain `.application-key` and persistent browser profiles with active cookies. Store backups only in access-restricted locations.
