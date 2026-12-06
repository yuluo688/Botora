# Configuration & CLI Reference

Botora starts with sensible defaults (`botora serve`) or loads a strict JSON configuration via `-config <path>`.

## JSON Configuration Fields

Configuration files use `DisallowUnknownFields`—unknown keys fail fast on startup. Starter template: [`deploy/botora.example.json`](https://github.com/yuluo688/Botora/blob/master/deploy/botora.example.json).

| Field | Default | Description |
| --- | --- | --- |
| `listen` | `:8787` | Primary listen address (`:port`, loopback IP, or Tailscale IP) |
| `public_origin` | `http://127.0.0.1:8787` | Local panel origin or public HTTPS reverse-proxy origin |
| `allowed_origins` | empty | Additional trusted origins (`https://`, loopback HTTP, Tailscale IP, `*.ts.net`) |
| `data_dir` | OS user data dir | Root directory for `botora.sqlite`, `.application-key`, attachments, workspaces, and browser profiles |
| `browser_executable` | auto-detected | Custom Chrome, Edge, or Chromium executable path |
| `desktop_video_ip` | empty | Pin desktop WebRTC ICE candidate IP (mutually exclusive with Cloudflare TURN) |
| `login_client_ip_header` | empty | Optional `X-Forwarded-For` or `CF-Connecting-IP` behind HTTPS proxies for login rate limiting |
| `tailscale` | empty | Initial Tailscale config (`mode`: `off` / `client` / `tsnet`); hot-configurable in the Web UI when omitted |
| `remote_access` | empty | Initial remote access policy (`local_only`, `require_https`, `listen`, `origins`); Web UI settings take precedence once saved |
| `limits` | standard defaults | Optional capacity overrides and `resource_aware` host-memory scaling |

## Capacity Limits (`limits`) {#limits}

By default, Botora uses streaming-safe limits suitable for 2-core / 2 GiB servers. Setting `"limits": { "resource_aware": true }` adjusts caps automatically for `< 2 GiB` and `>= 8 GiB` RAM hosts. Any field can also be set explicitly as positive integers (see [`internal/limits/limits.go`](https://github.com/yuluo688/Botora/blob/master/internal/limits/limits.go)):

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

## Environment Variables

See [`.env.example`](https://github.com/yuluo688/Botora/blob/master/.env.example). Sensitive deployment variables (`RAINCPA_API_KEY`, `BOTORA_MODEL_API_KEY`, `BOTORA_UPDATE_GITHUB_TOKEN`) are stripped before launching Chromium or host child processes.

- **Browser & Workspace Recycling**: `BOTORA_BROWSER_IDLE` (`1m` default), `BOTORA_WORKSPACE_IDLE` (`3m` on ≤ 4 GiB RAM, `10m` otherwise), `BOTORA_WORKSPACE_IDLE_MAX`
- **Cloudflare TURN Relay**: `BOTORA_CLOUDFLARE_TURN_KEY_ID`, `BOTORA_CLOUDFLARE_TURN_API_TOKEN`
- **Self-Update & Diagnostics**: `BOTORA_UPDATE_PUBLIC_KEY`, `BOTORA_UPDATE_MANIFEST_URL`, `BOTORA_UPDATE_STARTUP_DELAY`, `BOTORA_UPDATE_CHECK_INTERVAL`, `BOTORA_UPDATE_GITHUB_API_BASE`, `BOTORA_UPDATE_GITHUB_TOKEN`, `BOTORA_TRACE_TURNS`, `GOMEMLIMIT`
- **Probe CLI**: `RAINCPA_API_KEY`

## CLI Subcommands

- `botora serve [-config <file>] [-open]`: Start the Botora server (`-open` opens the browser in local HTTP mode).
- `botora doctor [-config <file>]`: Check user identity, initialize/verify SQLite `v2`, and test Chromium + egress proxy.
- `botora backup [-config <file>] -to <dir>`: Create an offline backup of SQLite, `.application-key`, attachments, workspaces, and browser profiles.
- `botora workspace-check [-config <file>] -bot <id> -module <wasm> -input <file>`: Run a WASI-free WebAssembly check inside a Bot workspace as a regular user.
- `botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [options]`: Manage ChatGPT Plus / Pro OAuth accounts and migration from CLI.
- `botora update <check|download|apply|keygen|sign> [options]`: Manage Ed25519-signed updates and manifest signing.
- `botora version`: Print build version.
- `rainprobe [-config deploy/rainprobe.example.json] [-key-file <path>] [-timeout 90s]`: Run a synthetic two-turn Responses API probe.
