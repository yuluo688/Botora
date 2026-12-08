<p>
  <strong>English</strong> ·
  <a href="models.zh-CN.md">简体中文</a>
</p>

# Models & Providers

Botora natively routes four model API protocols and supports ChatGPT Plus / Pro OAuth authentication. Provider credentials and OAuth tokens are encrypted at rest inside Botora's AES-GCM vault (`<data_dir>/.application-key`).

## Supported Protocols

Manage providers in **Application Settings → Models → Add Provider**:

| Protocol | `protocol` Value | Endpoint Format |
| --- | --- | --- |
| **OpenAI Responses** (default) | `responses` | Base URL ending in `/v1` or full `/responses` endpoint |
| **OpenAI Chat Completions** | `chat_completions` | Base URL ending in `/v1` or full `/chat/completions` endpoint |
| **Anthropic Messages** | `anthropic` | Base URL or `/v1/messages` endpoint |
| **Google Gemini** | `gemini` | Gemini API base URL (e.g. `.../v1beta`) |

> **Strict Protocol Semantics:** Botora sends native payloads per protocol and deliberately does **not** guess vendor-specific parameters or silently retry a failed request under a different protocol. Choose the protocol that actually matches your upstream provider.

### Probing, Context Limits & Reasoning Effort

- **Test & Fetch Models**: Click **Test & Fetch Models** when configuring a provider to verify connectivity, measure latency, and import available model IDs (you can also add custom model IDs manually).
- **Context Window (`context_tokens`)**: Leave empty for the model default or specify a token limit so context compaction triggers accurately before overflowing the window.
- **Reasoning Effort (`reasoning_effort`)**: Configure per model or override dynamically in the chat header using supported values:
  `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` (or leave as model default).
- **Encrypted Reasoning (`include_encrypted_reasoning`)**: Supported exclusively on the `responses` protocol.
- **Per-Bot Routing & Fallback Model**:
  - Each Bot can use the **Global Default Model** or bind to a dedicated provider and model.
  - You can configure a **Backup Model** (`backup_model`) in **Models** so transient upstream failures can fall back resiliently.
- **Token Usage Tracking**: Enable/disable usage tracking under **Application Settings → System** and view usage breakdowns by model, task, or time range (**Today**, **Last 7 Days**, **Last 30 Days**, **All**) from the sidebar **Token Usage** view.

---

## ChatGPT OAuth

Botora includes an official loopback PKCE authorization flow for ChatGPT Plus / Pro accounts with automatic token keep-alive, JWKS verification, multi-account management, and eligible model discovery (`GET /v1/models` filtered to listed models).

### Web UI Setup (Local or Remote)

1. Open Botora locally (`http://127.0.0.1:8787` or `http://localhost:5173`) or from a remote browser.
2. Go to **Application Settings → Models → Add Provider**.
3. Choose **ChatGPT Sign-In** and start the authorization flow:
   - **Local host**: The browser redirects to `http://127.0.0.1:<port>/auth/callback` automatically.
   - **Remote browser**: Open the authorization link in your browser, finish sign-in, and paste the redirected `http://127.0.0.1:.../auth/callback?...` URL back into Botora (or forward port `1455` over SSH so it completes automatically).
4. Sync available models and save the provider.

### Headless Server Setup via CLI & SSH Tunnel

On servers without a desktop browser, manage ChatGPT OAuth directly via `botora chatgpt-oauth`:

```bash
botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [options]
```

To authenticate on a headless server using SSH local port forwarding (OAuth loopback callback port `1455`):

1. Forward port `1455` from your local workstation to the server:

   ```bash
   ssh -N -L 1455:127.0.0.1:1455 deploy@server.example.com
   ```

2. On the server (pass `-config` if you use a custom config file), run:

   ```bash
   botora chatgpt-oauth login -config /path/to/config.json -label "Work Account"
   ```

3. Open the printed authorization URL in your local browser. Once completed, the loopback callback on `127.0.0.1:1455` delivers the authorization code over the SSH tunnel to the server.

#### Other `chatgpt-oauth` Subcommands

| Subcommand | Purpose |
| --- | --- |
| `host-id` | Print or initialize the local `ext_agent_host_id` |
| `accounts` | List linked ChatGPT OAuth accounts as JSON |
| `login [-account <id> -reauth] [-label <name>]` | Start a new login or reauthorize an existing account |
| `logout -account <id>` | Revoke token remotely (best effort) and clear local credentials |
| `export -account <id> -out <file>` | Export an encrypted credential bundle (`0600` permissions) for migration |
| `import -in <file> [-adopt-host-id]` | Import an exported credential bundle onto another Botora instance |

> **Security note:** Treat exported credential files as secrets—transfer them over an encrypted channel (such as `scp`) and delete the temporary export file immediately after importing.

---

## Diagnostic Probe: rainprobe

Botora includes `rainprobe` (`cmd/rainprobe`) to verify OpenAI Responses endpoints with a synthetic two-turn tool-calling round trip.

1. Create a config file based on [`deploy/rainprobe.example.json`](../deploy/rainprobe.example.json).
2. Provide your API key via `RAINCPA_API_KEY` or `-key-file <path>`:

```bash
RAINCPA_API_KEY=sk-... ./bin/rainprobe -config deploy/rainprobe.example.json -timeout 90s
```

Or using a restricted-permission key file:

```bash
./bin/rainprobe -config deploy/rainprobe.example.json -key-file /path/to/key.txt -timeout 90s
```
