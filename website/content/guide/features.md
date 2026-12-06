# Core Features

Botora brings multi-agent collaboration, persistent browser workspaces, controllable host execution, and cross-device access together into a single self-hosted binary.

## Multi-Bot Collaboration & Avatars

- **Per-Bot isolation**: Each Bot keeps separate chat histories, task queues, `os.Root`-confined `workspace/` directories, and `browser-workspace/` Chromium profiles.
- **Adaptive concurrency**: Tasks run serially per Bot and concurrently across Bots, scaling automatically to host CPU and free memory.
- **Smart queuing & interjection**: Messages sent while a Bot is busy queue automatically for cancelling or reordering, or interject immediately with `Ctrl+Enter` (`Command+Enter` on macOS).
- **Dynamic & custom avatars**: Built-in V2 SVG avatars (`18 colors × 12 shapes × 2 styles × 9 expressions`) plus custom uploaded images, pinning, and archiving/restoring.

## Group Chats & Cross-Bot Delegation

- **Group chats (2–64 Bots)**: Run **Free Discussion (`discuss`)** or **@-Mention Only (`mention`)** sessions with configurable round limits, pause/resume, and manual stop controls.
- **1-on-1 consulting & delegation**: Bots can ask peers read-only questions (`ask_other_bot`) or delegate queued background work (`delegate_to_bot`).

## Persistent Browser & Live Takeover

- **Persistent sessions**: Each Bot retains cookies and logins in `<data_dir>/bots/<bot_id>/browser-workspace` with a default `1440 × 810` viewport and a controlled public-web CONNECT egress proxy.
- **Human-in-the-loop takeover**: Take over any active or retained browser tab from **Workspace → Screen** to complete logins, 2FA, or approvals—with safe same-origin password-vault autofill that never leaks secrets to the model—then return control to resume.
- **Idempotent checkpoints**: Critical side-effecting calls record `assistant_checkpoints` so approvals or restarts do not replay actions.

## Controllable Host & Desktop Streaming

- **Three-tier `host_control`**: Per-Bot setting supporting `standard` (human confirmation cards for risky actions), `full` (allows host access outside Botora's `data_dir`; cannot be escalated by chat tools), or `off`.
- **Host tools & desktop takeover**: System metrics, host file search/read/edit, bounded shell commands (`30s` default / `300s` max timeout), background jobs, and live WebRTC H.264 desktop streaming with automatic JPEG delta fallback. See [Browser & Host Control](./host-control).

## Multi-Protocol Models & ChatGPT OAuth

- **Four native protocols**: OpenAI Responses (default), OpenAI Chat Completions, Anthropic Messages, and Google Gemini.
- **ChatGPT OAuth (Plus / Pro)**: Official loopback PKCE authorization flow, token keep-alive, multi-account management, and CLI export/import.
- **Reasoning, fallbacks & usage**: Per-Bot model selection, reasoning effort levels (`none` / `minimal` / `low` / `medium` / `high` / `xhigh` / `max`), configurable context limits, backup models, and global/per-task token usage views. See [Models & Providers](./models).

## Memory, Routines, Files & Extensions

- **Long-term memory & compaction**: Automatic context compaction with history search, plus scoped memories (`fact`, `preference`, `episodic`, `procedural`, `lesson`) with auto-extraction and decay cleanup.
- **Routines**: `once`, `interval`, `daily`, and `weekly` schedules with IANA time zones (`bot` execution tasks and `reminder` alerts).
- **Extensions**: `Stdio`, `SSE`, and `Streamable HTTP` MCP servers; `SKILL.md` creation, chat-assisted drafting, sandboxed testing, and publishing; internal event rules and hooks.
- **Workspaces & attachments**: Default limits support up to **20 files** (≤ 128 MiB each) and **10 images** (≤ 16 MiB each) per message (512 MiB total), **2 GiB** workspace file transfers, **4 MiB** inline text editing, and up to **10 attachments** (≤ 256 MiB each) per Bot reply—all tunable in [`limits`](./configuration#limits).
- **Four UI languages**: English, Simplified Chinese, Traditional Chinese, and Japanese.
