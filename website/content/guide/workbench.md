# Workspace Guide

In the [interactive homepage preview](/#workspace-preview), you can switch Bots, create groups, send sample messages, and inspect example files and routines. Install Botora and [add a model provider](./getting-started#first-run) to run tasks on your own machine.

## Bots & Conversations {#conversations}

1. Click **New Bot** in the sidebar, enter a name and a clear role (such as `"Verify public sources and cite links"`), and pick an avatar (`18 colors × 12 shapes × 2 styles × 9 expressions`, or upload a custom image).
2. Open the Bot's chat and pick a model and reasoning effort from the top bar. Different Bots can use different models.
3. Describe the task, expected format, and constraints, attach files or images if needed, and send.

Each Bot maintains its own conversation history, task queue, `workspace/`, and `browser-workspace/`. Ordinary messages queue automatically while the Bot is busy; you can cancel or reorder queued messages, or interject immediately using `Ctrl+Enter` (`Command+Enter` on macOS) or **Send directly**. Use `Shift+Enter` for a new line.

Open **Token Usage** in the sidebar to review usage by time window and task, and use a Bot's action menu to pin, customize appearance, or archive/restore (archiving keeps files and history while disabling routines).

## Group Collaboration {#groups}

Click **New Group** next to Groups in the sidebar, select **2 to 64 Bots**, set a group name and optional topic, and choose a collaboration mode:

| Mode | When to Use |
| --- | --- |
| **Free Discussion (`discuss`)** | Let Bots discuss a shared question across rounds and converge on a result |
| **@-Mention Only (`mention`)** | Trigger only the Bot you `@`-mention, or let one member `@`-mention another |

You can configure maximum rounds, pause, resume, or stop a group run at any time. In 1-on-1 conversations, Bots can also consult peers read-only (`ask_other_bot`) or delegate background work (`delegate_to_bot`).

## Long-Term Memory & Compaction {#memory}

- **Automatic Compaction**: Long conversations compact automatically before exceeding the model's context budget while preserving searchable history.
- **Structured Memory**: Scoped memories (`fact`, `preference`, `episodic`, `procedural`, `lesson`) can be edited manually per Bot or group, extracted automatically from conversations, and cleaned up via decay rules.

## Files & Attachments {#files}

- **Bot Workspace (`Workspace → Files`)**: Upload/download files (up to **2 GiB** default per file), create folders, and edit UTF-8 text/Markdown inline (up to **4 MiB** default) with conflict detection.
- **All Files**: Browse files across all Bots from **Files** in the left sidebar.
- **Chat Attachments**: By default, each composer turn accepts up to **20 files** (≤ 128 MiB each) and **10 images** (≤ 16 MiB each, 512 MiB total), and Bot replies can attach up to **10 files** (≤ 256 MiB each). See [Configuration & CLI](./configuration#limits) to customize limits.

## Routines, MCP & Skills {#automation}

- **Routines**: Ask a Bot in chat to schedule a `once`, `interval`, `daily`, or `weekly` task (with IANA time zones), or request a `reminder` notification. Review, toggle, or delete routines under **Workspace → Manage → Routines** or in the global **Routines** view.
- **MCP Servers**: Manage `Stdio`, `SSE`, and `Streamable HTTP` servers under **Application Settings → MCP Servers**, click **Test Connection & Fetch Tools**, and enable specific servers per Bot.
- **Skills (`SKILL.md`)**: Manage skills under **Application Settings → Skills**, draft new skills interactively in chat, test them in a read-only sandbox, and bind enabled skills per Bot.
