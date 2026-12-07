<p>
  <strong>English</strong> ·
  <a href="CODE_GUIDE.zh-CN.md">简体中文</a>
</p>

# Botora Source Architecture Guide

> This guide helps maintainers and contributors understand **Botora** (source baseline `1.0.0-dev`), covering the repository scale and tech stack, layered architecture, module responsibilities, core execution paths, state machines, and high-frequency modification entry points.

---

## 1. Project Scale & Tech Stack

### 1.1 Codebase Snapshot

Counts below are from the existing source snapshot excluding `.git/`, `web/node_modules/`, `internal/httpapi/ui/dist/`, `data/`, and `bin/`:

| Category | Files | Lines | Notes |
| --- | ---: | ---: | --- |
| **Go source total** | 510 | 113,286 | Go `1.27.4` |
| ├ Go production (`cmd/` + `internal/`) | 315 | 72,973 | Includes `_windows`/`_linux`/`_darwin` implementations and 5 embedded `internal/agent/prompts/*.md` templates |
| └ Go tests (`*_test.go`) | 195 | 40,313 | Includes `tests/e2e` (29 files / 7,523 lines) and `tests/live` (7 files / 1,664 lines) |
| **Web frontend (`web/src/`)** | 136 | 49,601 | `.vue` / `.ts` / `.css` only |
| ├ `.vue` components | 60 | 20,722 | Hand-written native components, no third-party UI library |
| ├ `.ts` logic & types | 68 | 14,991 | `api/`, `composables/`, `utils/`, `types/`, `constants/`, `locales/` |
| └ `.css` layered stylesheets | 8 | 13,888 | Imported in fixed order in [web/src/main.ts](../web/src/main.ts) |
| **Web frontend tests (`web/tests/`)** | 22 | 9,236 | Vitest 5 + happy-dom unit tests (21 test files + `setup.ts`) |

### 1.2 Core Go Package Breakdown

<details>
<summary>Major Go packages (production files / test files)</summary>

| Package | Prod Files / Lines | Test Files / Lines | Core Responsibility |
| --- | ---: | ---: | --- |
| `internal/tasks` | 42 / 13,005 | 29 / 9,105 | Task scheduler, tool policy gating, `r.gate`/`r.gen` takeover leases, subsystem orchestration |
| `internal/host` | 66 / 11,415 | 14 / 1,583 | Cross-platform host files/shell/windows/input/clipboard/processes/screenshots & H.264 desktop capture |
| `internal/store` | 33 / 10,063 | 23 / 3,601 | SQLite WAL persistence, `v2` baseline schema, task queue & group-chat state machines |
| `internal/httpapi` | 32 / 6,984 | 27 / 7,072 | HTTP/SSE/WebSocket/WebRTC server, Cookie/Origin/CSRF checks & settings hot-reloading |
| `internal/i18n` | 7 / 3,938 | 1 / 134 | Server-side zh-CN/zh-TW/en/ja message catalogs and pattern translation |
| `internal/browser` | 19 / 3,872 | 17 / 1,969 | Persistent Chromium workspaces, CONNECT egress proxy & Screencast streaming |
| `internal/provider` | 17 / 3,610 | 13 / 2,425 | Four native model adapters (Responses/Chat/Anthropic/Gemini) & resilient fallback |
| `internal/updater` | 10 / 2,686 | 1 / 687 | Ed25519 signature verification, manifest parsing, lock detection & self-update helper |
| `internal/chatgptoauth` | 4 / 2,603 | 1 / 927 | ChatGPT Plus/Pro OAuth PKCE flow, JWKS validation, token keep-alive & model sync |
| `internal/agent` | 8 / 2,043 | 6 / 737 | Eino tool loop, `prompts.go` (5 templates), static/dynamic prompt layering & compaction |
| `internal/tailscale` | 6 / 2,012 | 1 / 284 | Local Tailscale client/Serve integration & embedded `tsnet` node, dynamic origins & WebRTC bridge |
| `internal/memory` | 5 / 1,546 | 1 / 278 | Structured long-term memory storage, graph links/history, search, extraction & decay |
| `cmd/botora` | 5 / 1,103 | 0 / 0 | Main CLI (`serve`/`doctor`/`backup`/`workspace-check`/`update`/`chatgpt-oauth`/`version`) & macOS app bundle |
| `internal/rules` | 3 / 845 | 1 / 211 | System event rule evaluation & action dispatch engine |
| `internal/appsettings` | 5 / 824 | 1 / 68 | Encrypted application settings vault, website/personal password vaults & OAuth storage |
| `internal/workspace` | 4 / 749 | 5 / 505 | `os.Root`-confined workspace file ops & `wazero` WASI-free module checking |
| `internal/evolution` | 4 / 743 | 1 / 197 | Skill evolution feedback loop, security scanning & read-only sandbox verification |
| `internal/tools` | 2 / 702 | 1 / 94 | Built-in extended tool registry & BM25 on-demand lookup (`tool_search`) |
| `internal/skill` | 4 / 669 | 3 / 215 | `SKILL.md` management, draft lifecycle & remote/workspace import |
| `internal/platform` | 16 / 537 | 3 / 147 | `.botora.lock` data-dir locking, cross-platform browser discovery, memory sampling & backup |
| `cmd/botora-tray` | 1 / 456 | 1 / 110 | Windows system tray daemon with stdin/stdout JSON pipe orchestration |
| `internal/mcp` | 3 / 439 | 1 / 161 | Stdio/SSE/Streamable HTTP MCP client & Eino tool bridge |
| `internal/hooks` | 1 / 358 | 1 / 81 | Tool execution observation & interception hook registry |
| `internal/extensions` | 1 / 315 | 1 / 73 | Extension registry persistence & hook binding |
| `internal/bus` | 1 / 239 | 1 / 86 | Internal asynchronous topic event bus |
| `internal/sites` | 4 / 190 | 1 / 49 | Public URL validation, search engine resolution & network probing |
| Supporting packages | 12 / 949 | 4 / 287 | `config`, `limits`, `appsecret`, `botid`, `buildinfo`, `launcher`, `systemlog`, `teststore`, `rainprobe`, `ui-acceptance` |

</details>

### 1.3 Core Dependency Stack ([go.mod](../go.mod) & [package.json](../web/package.json))

- **Go Backend**: `cloudwego/eino`, `chromedp` / `cdproto`, `pion/webrtc/v4`, `tailscale.com` (`tsnet` & `client/local`), `coder/websocket`, `mark3labs/mcp-go`, `tetratelabs/wazero`, `modernc.org/sqlite`, `fyne.io/systray`, `anthropics/anthropic-sdk-go`, `google.golang.org/genai`.
- **Web Frontend**: `vue` (`^3.5.46`), `typescript` (`^6.0.3`), `vite` (`^8.3.8`), `vitest` (`5.1.1`), `vue-tsc` (`3.3.14`), `happy-dom`.

---

## 2. Layered Architecture

### 2.1 System Diagram

```mermaid
flowchart TB
    subgraph Frontend["Frontend Layer (web/src -> internal/httpapi/ui/dist)"]
        UI["components/ (App.vue, ChatPanel, GroupChatPanel, RemoteViewer, ApplicationSettings)"]
        Comp["composables/ (useEventSync, useBrowserControl, useChatThread, useMessageSubmissions)"]
        APIClient["api/client.ts (fetch + Origin + X-CSRF-Token)"]
        UI --> Comp --> APIClient
    end

    subgraph Entry["Entrypoint Layer (cmd/*)"]
        Tray["cmd/botora-tray (Windows Tray Daemon)"]
        CLI["cmd/botora (serve / doctor / backup / workspace-check / update)"]
        Probe["cmd/rainprobe (Responses Probe)"]
        Tray -->|"stdin/stdout JSON pipe"| CLI
    end

    subgraph Access["HTTP & Realtime Signaling (internal/httpapi)"]
        Router["server.go (Routes + CSP + embed UI)"]
        Auth["auth.go / setup.go / middleware.go (Cookie + Origin + CSRF)"]
        Streams["events.go (SSE) / control.go (WebSocket) / desktop_rtc.go (WebRTC)"]
        SettingsAPI["settings.go (ApplicationSettings hot-reload)"]
        DomainAPI["chat / groups / workspace / memory / rules / evolution / skill_drafts"]
        Router --> Auth
        Router --> Streams
        Router --> SettingsAPI
        Router --> DomainAPI
    end

    subgraph Core["Scheduling & Agent Runtime (internal/tasks & internal/agent)"]
        TaskSvc["tasks.Service (dispatch / schedule / resource headroom)"]
        Assist["assistantRun (toolPolicies gating / trackedAction / taint tracking)"]
        ControlLease["Control & lease (r.gate + r.gen takeover lease)"]
        Subsys["runtime_wiring.go (memory / rules / evolution / extensions / hooks / bus)"]
        AgentLoop["agent (prompts.go + runner.go Eino loop + compaction)"]
        TaskSvc --> Assist --> AgentLoop
        TaskSvc --> ControlLease
        TaskSvc --> Subsys
    end

    subgraph Capabilities["AI & Execution Backends"]
        Provider["provider (Responses / ChatCompletions / Anthropic / Gemini / Resilient)"]
        Browser["browser (Persistent Profiles / EgressProxy / Screencast)"]
        Host["host (Files / Shell / Windows / Input / DXGI & ScreenCaptureKit & Wayland H.264)"]
        Ext["mcp / skill / workspace / sites / tools"]
    end

    subgraph Persistence["Persistence & Infrastructure"]
        Store["store (botora.sqlite WAL / Schema v2 / Queue State Machine)"]
        Vault["appsettings & appsecret (.application-key + AES-GCM)"]
        Updater["updater (Ed25519 Verification / Self-Update Helper)"]
        Platform["platform & systemlog (.botora.lock / Browser Discovery / Logs)"]
    end

    APIClient -->|"HTTPS / HTTP + WS + SSE"| Router
    CLI --> Access
    CLI --> Core
    Access --> Core
    Core --> Capabilities
    Capabilities --> Persistence
    Core --> Persistence
    Access --> Persistence
```

### 2.2 Key Decoupling Constraints

- **Single Shared SQLite Connection**: The entire process shares one WAL connection opened via `store.Open(dataDir)`; memory, rules, extensions, and evolution subsystems coordinate over `db.DB()` and `bus.Bus`.
- **Lock-Free Config Snapshot Swaps**: Saving settings in `httpapi.ApplicationSettings` encrypts and persists the vault, then atomically swaps `atomic.Pointer[tasks.Options]` (`ModelForBot`, `MCPCatalog`, resource/browser config) without interrupting in-flight turns.
- **Per-Bot Serial, Cross-Bot Parallel**: The scheduler guarantees a single Bot never executes two active tasks concurrently, while global concurrency scales dynamically in `tasks.Resources` based on host CPU and memory headroom (`24 MiB` reserved per task, `224 MiB` per browser launch).

---

## 3. Core Module Index

### 3.1 Go Backend Modules

| Module | Key Files | Entry Points | Responsibility |
| --- | --- | --- | --- |
| **CLI & Tray** | [cmd/botora/main.go](../cmd/botora/main.go)<br>[cmd/botora/update.go](../cmd/botora/update.go)<br>[cmd/botora-tray/main_windows.go](../cmd/botora-tray/main_windows.go) | `run()`, `serveInstance()`<br>`runUpdateCLI()` | Origin validation, child env sanitization, server lifecycle, update helper & Windows tray |
| **Config & Storage** | [internal/config/config.go](../internal/config/config.go)<br>[internal/store/store.go](../internal/store/store.go)<br>[internal/store/schema.go](../internal/store/schema.go)<br>[internal/store/schema.sql](../internal/store/schema.sql)<br>[internal/store/tasks.go](../internal/store/tasks.go)<br>[internal/store/group_runs.go](../internal/store/group_runs.go) | `config.Load()`<br>`store.Open()`, `initDB()`<br>`ClaimNext()`, `Transition()`<br>`AdvanceGroupRun()` | Strict JSON decoding, `v2` schema initialization, optimistic task claiming & group run progression |
| **Encryption & Vaults** | [internal/appsecret/crypto.go](../internal/appsecret/crypto.go)<br>[internal/appsettings/settings.go](../internal/appsettings/settings.go)<br>[internal/appsettings/website_logins.go](../internal/appsettings/website_logins.go) | `Vault.Load()` / `Save()`<br>`WebsiteVault` | AES-GCM encrypted persistence with `.application-key` for API keys, MCP secrets & login/personal vaults |
| **HTTP & Signaling** | [internal/httpapi/server.go](../internal/httpapi/server.go)<br>[internal/httpapi/auth.go](../internal/httpapi/auth.go) & `setup.go`<br>[internal/httpapi/chat.go](../internal/httpapi/chat.go) & `events.go`<br>[internal/httpapi/control.go](../internal/httpapi/control.go) & `desktop_rtc.go`<br>[internal/httpapi/settings.go](../internal/httpapi/settings.go) | `NewApplication()`, `auth()`<br>`submitMessage()`, `events()`<br>`control()`, `runDesktopPeer()`<br>`NewApplicationSettings()` | Cookie + Origin + CSRF enforcement, CSP headers, SSE streaming, WS/WebRTC takeover & hot-reloaded settings |
| **Tasks & Tool Gating** | [internal/tasks/tasks.go](../internal/tasks/tasks.go)<br>[internal/tasks/chat.go](../internal/tasks/chat.go)<br>[internal/tasks/assistant_tool.go](../internal/tasks/assistant_tool.go)<br>[internal/tasks/assistant_resume.go](../internal/tasks/assistant_resume.go)<br>[internal/tasks/control.go](../internal/tasks/control.go)<br>[internal/tasks/runtime_wiring.go](../internal/tasks/runtime_wiring.go) | `New()`, `dispatch()`, `play()`<br>`toolPolicies`, `invokeGated()`<br>`trackedAction()`<br>`TakeoverBot()`, `ReleaseBot()`<br>`initCoreSubsystems()` | Task scheduling, unified tool gating, dual-lock fencing, `assistant_checkpoints` recovery & subsystem wiring |
| **Agent Runtime** | [internal/agent/prompts.go](../internal/agent/prompts.go)<br>[internal/agent/chat.go](../internal/agent/chat.go)<br>[internal/agent/runner.go](../internal/agent/runner.go)<br>[internal/agent/live.go](../internal/agent/live.go)<br>[internal/agent/compaction.go](../internal/agent/compaction.go) | `systemInstruction()`<br>`RunAssistantWithProgress()`<br>`executeSegment()`<br>`LiveToolMiddleware()` | Embeds 5 prompt templates; static/dynamic `<runtime>` separation for prompt cache hits; up to 2 × 128-step Eino loops |
| **Model Providers** | [internal/provider/client.go](../internal/provider/client.go)<br>[internal/provider/resilient.go](../internal/provider/resilient.go)<br>`responses.go` / `chat_completions.go` / `anthropic.go` / `gemini.go` | `doModelPostOnce()`<br>`Resilient()`, `fitInput()` | Four native protocols, context window trimming, transient backoff retries, cooldowns & fallback models |
| **Browser & Host** | [internal/browser/profile.go](../internal/browser/profile.go) & `workspace.go`<br>[internal/browser/egress.go](../internal/browser/egress.go) & `screencast.go`<br>[internal/host/exec.go](../internal/host/exec.go) & `desktop_video.go`<br>[internal/workspace/files.go](../internal/workspace/files.go) & `check.go` | `Profiles.OpenWorkspace()`<br>`StartEgressProxy()`<br>`Exec()`, `ScreenCast`<br>`CheckFile()` | Per-Bot Chromium (`1440×810`), CONNECT egress proxy, `os.Root` workspace confinement, WASI-free Wasm checks & desktop capture |
| **Extensions & Updates** | [internal/memory/](../internal/memory/store.go) & `extractor.go`<br>[internal/rules/engine.go](../internal/rules/engine.go)<br>[internal/evolution/engine.go](../internal/evolution/engine.go)<br>[internal/mcp/client.go](../internal/mcp/client.go) & `skill/`<br>[internal/updater/manager.go](../internal/updater/manager.go) & `client.go` | `memory.Store` / `Extractor`<br>`rules.Engine`<br>`evolution.Engine` / `Verifier`<br>`updater.NewManager()` | Structured memory CRUD/extraction/decay, event rules, skill evolution/verification, MCP/Skills & Ed25519 self-updates |

### 3.2 Vue Frontend Modules

| Layer | Key Files | Responsibility |
| --- | --- | --- |
| **Root & Shell** | [main.ts](../web/src/main.ts), [App.vue](../web/src/App.vue), [useAppSession.ts](../web/src/composables/useAppSession.ts), [useAppWorkspace.ts](../web/src/composables/useAppWorkspace.ts) | Connects settings and dialogs with session startup, conversation selection and workspace navigation |
| **API Client** | `web/src/api/` (14 modules, core [client.ts](../web/src/api/client.ts)) | Injects `X-CSRF-Token`, parses `ApiProblem` errors & wraps domain endpoints |
| **Composables** | `web/src/composables/` (`useEventSync`, `useBrowserControl`, `useChatThread`, `useComposerImages`, `useMessageSubmissions`, `useModelCatalog`, `useLocale`, `useSystemUpdate`, `usePointerGaze`, etc.) | SSE sync (150ms throttling), WS/WebRTC takeover state machine, pagination/lightbox, retry queues, locale switching & updater UI |
| **Components** | `web/src/components/{auth,layout,chat,workspace,bot,group,settings,global,task,common}/` (60 files) | Auth screens, 3-pane/mobile nav, 1-on-1 & group chats, approval cards, remote desktop/browser canvas, workspace editor, Bot inspectors & settings |
| **Locales & Utils** | `web/src/locales/`, `web/src/utils/` (`avatarSvg.ts`, `markdown.ts`, etc.), `web/src/constants/{appearance,taskStates}.ts`, `web/src/types/` | 4-language catalogs, `18×12×2×9` SVG avatars (`data-part` + unique `<defs>` IDs), safe Markdown rendering & TS contracts |

---

## 4. Core Execution Paths & State Machines

### 4.1 Server Startup Chain ([cmd/botora/main.go](../cmd/botora/main.go))

1. Load config via `config.Load()` (validates `listen`, `public_origin`, `allowed_origins`, optional `remote_access`/`tailscale`, `login_client_ip_header`, `desktop_video_ip`, and `limits`).
2. Sample host memory and configure soft Go heap target (`configureRuntimeMemory()`), then bind the TCP listener.
3. Acquire data directory lock `platform.LockData(cfg.DataDir)` (`.botora.lock`), open SQLite checking `user_version = 2` ([schema.sql](../internal/store/schema.sql)), and run `db.Recover()`.
4. Start the controlled public-web egress proxy `browser.StartEgressProxy()`, shared `browser.Manager`, and persistent `WorkspaceProfiles` (`browser.NewDirectWorkspaceProfiles`).
5. `httpapi.NewApplicationSettings()` loads the encrypted vault, constructs `tasks.Options`, and wires `desktop_video_ip` or Cloudflare TURN credentials.
6. `tasks.New(ctx, db, b, options)` wires the event bus, hooks, memory engine, rules engine, extension registry, and evolution engine, then launches `dispatch()`, `schedule()`, and resource monitoring.
7. Initialize `updater.NewManager()` and optional background update checks; when spawned via Windows tray (`-launcher-pipe`), emit `origin` and update status events over stdout.
8. Create `tailscale.Manager`, apply configured/persisted Tailscale mode (`client` / `tsnet`), start `httpapi.NewApplication()` serving REST, SSE, WebSocket, WebRTC, and embedded Vue assets, and dynamically synchronize allowed origins and ICE interfaces.

### 4.2 Chat Message, Interjection & Streaming Flow

```mermaid
sequenceDiagram
    participant UI as ChatPanel / useEventSync
    participant API as httpapi.submitMessage
    participant Svc as tasks.Service
    participant DB as store.Store
    participant Agent as agent.RunAssistantWithProgress

    UI->>API: POST /api/bots/{bot}/messages (Cookie + Origin + CSRF)
    API->>Svc: SubmitMessage(...)
    alt Active compatible task exists (and non-routine / non-new_task)
        Svc->>DB: SubmitInterjection() / SubmitResumingInterjection()
        Svc->>Svc: Increment r.gen & cancel stepCancel
        Svc->>Svc: startInterjection() tool-free quick reply
        Note over Svc,Agent: Main loop re-observes workspace with new interjection
    else New task
        Svc->>DB: SubmitMessage() writes tasks(queued) & chat_messages(user)
        DB-->>Svc: Fires TaskSignal & EventSignal
    end
    API-->>UI: 202 Accepted (Task)

    Svc->>DB: ClaimNext() atomically claims queued task
    Svc->>Agent: Execute() / RunAssistantWithProgress()
    Agent-->>Svc: publishLive() + 100ms throttled liveSignal -> SSE event: chat_stream
    Agent->>Svc: Invokes toolPolicies-gated tools & writes assistant_checkpoints
    Agent-->>Svc: Returns final reply text & attachments
    Svc->>DB: FinishAssistant() atomically commits & transitions to succeeded / failed
    DB-->>UI: SSE event: task_events -> refreshes finalized message bubble
```

### 4.3 Tool Gating, Taint Tracking & Recovery

- **Centralized `toolPolicies` ([assistant_tool.go](../internal/tasks/assistant_tool.go))**: Declares per-tool wait-state allowance (`allowWhileWaiting`), page-observation prerequisites (`needsObservedPage`), taint classification (`toolTaintLocal` / `toolTaintExternal`), and checkpoint domain (`trackHost` / `trackBrowser` / `trackAdmin`).
- **Dual-Lock + Generation Fencing**: Every tool call acquires `r.gate.Lock()` → `s.mu.Lock()` and checks `r.gen`. Any manual takeover or interjection increments `r.gen`, fencing stale calls with `errFenced`.
- **Prompt-Injection Guard ([untrusted_guard.go](../internal/tasks/untrusted_guard.go))**: Tool outputs from web pages, search, file reads, clipboard, MCP, and peer Bot exchanges inject taint policy notices and set `taintedUntrusted` / `taintedExternal`, enforcing confirmation cards before privileged actions.
- **Idempotent Checkpoints ([assistant_resume.go](../internal/tasks/assistant_resume.go))**: Side-effecting calls store argument fingerprints in `assistant_checkpoints` to prevent duplicate execution across approvals or restarts.

### 4.4 Task State Machine ([store/tasks.go](../internal/store/tasks.go) & [tasks/control.go](../internal/tasks/control.go))

```mermaid
stateDiagram-v2
    [*] --> queued: Submit / SubmitMessage / EnqueueRoutine
    queued --> running: Store.ClaimNext()
    queued --> cancelled: Service.Cancel() / StopGroupRun()

    running --> waiting_user: request_user_input / high-risk approval / login confirm
    running --> pausing: TakeoverBot() bumps r.gen & aborts current step
    running --> succeeded: FinishAssistant() / CompleteChat() / CompleteBrowse()
    running --> failed: Unrecoverable error / report_blocked
    running --> cancelled: Service.Cancel()
    running --> interrupted: Unexpected disconnect or unrecovered restart
    running --> queued: retryRoutine() / RequeueInterruptedTask()

    waiting_user --> running: POST /api/tasks/{id}/input or interjection wakeup
    waiting_user --> pausing: TakeoverBot()
    waiting_user --> cancelled: Service.Cancel()
    waiting_user --> interrupted: Timeout or disconnect

    pausing --> manual: TakeoverBot() locks human page or desktop
    pausing --> running: ReleaseBot() returns control & re-observes
    pausing --> interrupted: Re-observation after release fails
    pausing --> cancelled: Service.Cancel()

    manual --> pausing: ReleaseBot() revokes lease
    manual --> cancelled: Service.Cancel()
    manual --> interrupted: Server stopped

    interrupted --> cancelled: Service.Cancel()
    succeeded --> [*]
    failed --> [*]
    cancelled --> [*]
```

---

## 5. High-Frequency Modification Index

| Goal | Primary Backend Files | Primary Frontend Files |
| --- | --- | --- |
| **REST routes, auth, or security headers** | `internal/httpapi/{server,auth,middleware,setup}.go`, `internal/tailscale/*.go` | `web/src/api/client.ts`, `web/src/components/settings/TailscaleSettingsTab.vue` |
| **Bot appearance options / allowlists** | `internal/store/bot_ui.go`, `internal/store/store.go`, `internal/httpapi/chat.go` | `web/src/constants/appearance.ts`, `web/src/types/{appearance,bot}.ts`, `web/src/utils/avatarSvg.ts` |
| **AI tool additions or gating policies** | `internal/tasks/{assistant,assistant_tool,assistant_resume,untrusted_guard}.go` | `web/src/components/chat/UserInputCard.vue` (when confirmation cards change) |
| **Prompt templates or agent loop limits** | `internal/agent/prompts.go`, `internal/agent/prompts/*.md`, `internal/agent/{chat,runner}.go` | None |
| **Persistent browser or CDP takeover** | `internal/browser/{browser,profile,workspace,egress,screencast}.go`, `internal/tasks/{assistant_workspace,control}.go`, `internal/httpapi/control.go` | `web/src/composables/useBrowserControl.ts`, `web/src/components/workspace/{RemoteViewer,ScreenPreview}.vue` |
| **Host permissions or desktop H.264/JPEG** | `internal/tasks/{host,host_desktop}.go`, `internal/host/{exec,file_ops,screencast,desktop_video*}.go`, `internal/httpapi/desktop_rtc.go` | `web/src/composables/useBrowserControl.ts`, `web/src/components/workspace/RemoteViewer.vue` |
| **Memory, rules, evolution & extensions** | `internal/{memory,rules,evolution,extensions,hooks,bus,skill,mcp}/`, `internal/tasks/runtime_wiring.go` | `web/src/components/bot/{BotMemoryInspector,BotEventRules,BotExtensionsPicker}.vue`, `web/src/components/settings/{MCPSettingsTab,SkillSettingsTab,SkillDraftDialog}.vue` |
| **SQLite schema changes** | `internal/store/schema.sql`, `internal/store/schema.go` | Sync `web/src/types/*.ts` |
| **Routine scheduling** | `internal/store/{workflows,routine_dispatch}.go`, `internal/tasks/{assistant_schedule,workflows}.go` | `web/src/components/{bot/BotRoutines,global/GlobalRoutinesView}.vue`, `web/src/utils/routines.ts` |

---

## 6. Recommended Reading Path

1. **Overview & Data Model**: Read [Makefile](../Makefile), [deploy/botora.source-dev.example.json](../deploy/botora.source-dev.example.json), [internal/config/config.go](../internal/config/config.go), and [internal/store/schema.sql](../internal/store/schema.sql).
2. **Startup & Auth Pipeline**: Read `serveInstance()` in [cmd/botora/main.go](../cmd/botora/main.go) alongside [internal/httpapi/server.go](../internal/httpapi/server.go), `auth.go`, and `middleware.go`.
3. **Scheduling & Agent Loop**: Read [internal/tasks/tasks.go](../internal/tasks/tasks.go), `chat.go`, `assistant_tool.go`, and [internal/agent/prompts.go](../internal/agent/prompts.go), `chat.go`, `runner.go`.
4. **Frontend Sync & Takeover**: Read [web/src/App.vue](../web/src/App.vue), [useEventSync.ts](../web/src/composables/useEventSync.ts), [useBrowserControl.ts](../web/src/composables/useBrowserControl.ts), and [RemoteViewer.vue](../web/src/components/workspace/RemoteViewer.vue).
