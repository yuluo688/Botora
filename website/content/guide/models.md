# Models & Providers

Botora natively supports four model API protocols plus ChatGPT Plus / Pro OAuth authentication. API keys and OAuth tokens are encrypted at rest with AES-GCM via `<data_dir>/.application-key`.

## Supported Protocols

Configure providers in **Application Settings → Models → Add Provider**:

| Protocol | `protocol` Value | Endpoint Format |
| --- | --- | --- |
| **OpenAI Responses** (default) | `responses` | Base URL ending in `/v1` or full `/responses` endpoint |
| **OpenAI Chat Completions** | `chat_completions` | Base URL ending in `/v1` or full `/chat/completions` endpoint |
| **Anthropic Messages** | `anthropic` | Base URL or `/v1/messages` endpoint |
| **Google Gemini** | `gemini` | Gemini API base URL (e.g. `.../v1beta`) |

> **Strict Protocol Matching:** Botora sends native payloads for the selected protocol without inferring vendor-specific extensions or silently retrying across protocols.

### Probing, Context Limits, Reasoning & Fallbacks

- **Test & Fetch Models**: Tests connectivity and latency against the upstream models endpoint and lets you select discovered model IDs or add custom ones manually.
- **Context Window (`context_tokens`)**: Leave blank for the model default or set an explicit limit so automatic conversation compaction triggers accurately.
- **Reasoning Effort (`reasoning_effort`)**: Supports `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, and `max` (configurable per model and dynamically overridable in the chat header).
- **Encrypted Reasoning (`include_encrypted_reasoning`)**: Available for the `responses` protocol.
- **Per-Bot Selection & Backup Model**: Each Bot can follow the global default model or use its own model, and you can set a global **Backup Model** for automatic fallback on transient upstream errors.
- **Token Usage**: Toggle tracking in **Application Settings → System** and review usage by model, task, or time range in the **Token Usage** sidebar view.

---

## ChatGPT OAuth (Plus / Pro) {#chatgpt-oauth}

Botora supports ChatGPT Plus / Pro authorization using the official loopback PKCE flow with automatic token keep-alive, JWKS verification, multi-account management, and eligible model sync (`GET /v1/models`).

### Web UI Setup (Local or Remote)

1. Open Botora locally (`http://127.0.0.1:8787` or `http://localhost:5173`) or from a remote browser.
2. Go to **Application Settings → Models → Add Provider**.
3. Choose **ChatGPT Sign-In** and start the authorization flow. On remote browsers, paste the redirected `http://127.0.0.1:.../auth/callback?...` URL back into Botora (or forward port `1455` over SSH) and select models.

### Headless Server Setup via CLI & SSH Tunnel

Manage ChatGPT OAuth accounts on servers without a browser via `botora chatgpt-oauth`:

1. Forward loopback OAuth callback port `1455` over SSH:

   ```bash
   ssh -N -L 1455:127.0.0.1:1455 deploy@server.example.com
   ```

2. Run login on the server (include `-config` if you use a custom config):

   ```bash
   botora chatgpt-oauth login -config /path/to/config.json -label "Work Account"
   ```

3. Open the printed authorization URL in your local browser; the callback travels through the SSH tunnel to complete sign-in.

Available `botora chatgpt-oauth` subcommands:

- `host-id`: Print or initialize the local `ext_agent_host_id`.
- `accounts`: Print linked accounts as JSON.
- `login [-account <id> -reauth] [-label <name>]`: Authorize a new or existing account.
- `logout -account <id>`: Revoke remote token (best effort) and clear local credentials.
- `export -account <id> -out <file>`: Export encrypted credentials (`0600`) for migration.
- `import -in <file> [-adopt-host-id]`: Import exported credentials into another instance.

---

## Diagnostic Probe (`rainprobe`) {#rainprobe}

Use `rainprobe` (`cmd/rainprobe`) to verify an OpenAI Responses endpoint with a two-turn synthetic tool-calling test:

```bash
RAINCPA_API_KEY=sk-... ./bin/rainprobe -config deploy/rainprobe.example.json -timeout 90s
```

Or read the key from a restricted file:

```bash
./bin/rainprobe -config deploy/rainprobe.example.json -key-file /path/to/key.txt -timeout 90s
```
