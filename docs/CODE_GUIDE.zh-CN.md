<p>
  <a href="CODE_GUIDE.md">English</a> ·
  <strong>简体中文</strong>
</p>

# Botora 源码阅读指南

> 本文档面向需要快速理解并维护 **Botora**（当前基线 `1.0.0-dev`）的开发者，完全依据仓库现有源码整理，覆盖仓库规模与技术栈、分层架构、模块职责、关键调用链、状态机及高频修改定位。

---

## 1. 项目规模与技术栈

### 1.1 代码统计快照

统计范围排除 `.git/`、`web/node_modules/`、`internal/httpapi/ui/dist/`、`data/`、`bin/`：

| 类别 | 文件数 | 代码行数 | 说明 |
| --- | ---: | ---: | --- |
| **Go 全部源码** | 510 | 113,286 | Go `1.27.4` |
| ├ Go 生产代码 (`cmd/` + `internal/`) | 315 | 72,973 | 含 `_windows`/`_linux`/`_darwin` 跨平台实现（另嵌入 `internal/agent/prompts/*.md` 5 份模板） |
| └ Go 测试代码 (`*_test.go`) | 195 | 40,313 | 含 `tests/e2e`（29 文件 / 7,523 行）与 `tests/live`（7 文件 / 1,664 行） |
| **Web 前端源码 (`web/src/`)** | 136 | 49,601 | 仅统计 `.vue` / `.ts` / `.css` |
| ├ `.vue` 组件 | 60 | 20,722 | 原生手写组件，无第三方 UI 库 |
| ├ `.ts` 逻辑与类型 | 68 | 14,991 | `api/`、`composables/`、`utils/`、`types/`、`constants/`、`locales/` |
| └ `.css` 分层样式 | 8 | 13,888 | 在 [web/src/main.ts](../web/src/main.ts) 按固定顺序加载 |
| **Web 前端测试 (`web/tests/`)** | 22 | 9,236 | Vitest 5 + happy-dom 单元测试（21 份测试文件 + `setup.ts`） |

### 1.2 核心目录体量分布

<details>
<summary>Go 主要包体量（生产文件 / 测试文件）</summary>

| 包路径 | 生产文件 / 行数 | 测试文件 / 行数 | 核心职责 |
| --- | ---: | ---: | --- |
| `internal/tasks` | 42 / 13,005 | 29 / 9,105 | 任务调度器、工具策略门控、`r.gate`/`r.gen` 接管租约与子系统编排 |
| `internal/host` | 66 / 11,415 | 14 / 1,583 | 跨平台宿主机文件/命令/窗口/键鼠/剪贴板/进程/截屏与 H.264 桌面采集 |
| `internal/store` | 33 / 10,063 | 23 / 3,601 | SQLite 单库持久化、`v2` 基线 Schema、任务队列与群聊状态机 |
| `internal/httpapi` | 32 / 6,984 | 27 / 7,072 | HTTP/SSE/WebSocket/WebRTC 服务、Cookie/Origin/CSRF 防护与设置热编排 |
| `internal/i18n` | 7 / 3,938 | 1 / 134 | 服务端简中/繁中/英语/日语本地化消息目录与模式匹配翻译 |
| `internal/browser` | 19 / 3,872 | 17 / 1,969 | 持久化 Chromium 工作区、CONNECT 出口代理与 Screencast 串流 |
| `internal/provider` | 17 / 3,610 | 13 / 2,425 | 四大模型协议适配器（Responses/Chat/Anthropic/Gemini）与熔断降级 |
| `internal/updater` | 10 / 2,686 | 1 / 687 | Ed25519 验签自更新、Manifest 解析、资源锁检测与更新 Helper |
| `internal/chatgptoauth` | 4 / 2,603 | 1 / 927 | ChatGPT Plus/Pro OAuth PKCE 回调授权、JWKS 校验、令牌保活与模型同步 |
| `internal/agent` | 8 / 2,043 | 6 / 737 | Eino 工具循环、`prompts.go`（5 份模板）、静动提示词装配与上下文压缩 |
| `internal/tailscale` | 6 / 2,012 | 1 / 284 | 本机 Tailscale 客户端 / Serve 接入与内置 `tsnet` 虚拟网卡、动态 Origin 与 WebRTC 桥接 |
| `internal/memory` | 5 / 1,546 | 1 / 278 | 结构化长期记忆存储、图关系/历史版本、检索、自动提取与衰减清理 |
| `cmd/botora` | 5 / 1,103 | 0 / 0 | 主服务端 CLI（`serve`/`doctor`/`backup`/`workspace-check`/`update`/`chatgpt-oauth`/`version`）与 macOS 桌面应用封装 |
| `internal/rules` | 3 / 845 | 1 / 211 | 系统事件规则评估与动作调度引擎 |
| `internal/appsettings` | 5 / 824 | 1 / 68 | 应用设置加密库、网站登录凭据/个人密码库与 ChatGPT OAuth 加密持久化 |
| `internal/workspace` | 4 / 749 | 5 / 505 | 基于 `os.Root` 的防逃逸工作区存取与 `wazero` 无 WASI 检查 |
| `internal/evolution` | 4 / 743 | 1 / 197 | Skill 自动演化反馈闭环、安全扫描与只读沙盒验证 |
| `internal/tools` | 2 / 702 | 1 / 94 | 内置扩展工具注册表与 BM25 按需检索（`tool_search`） |
| `internal/skill` | 4 / 669 | 3 / 215 | `SKILL.md` 管理、草稿生命周期与远程/工作区导入 |
| `internal/platform` | 16 / 537 | 3 / 147 | `.botora.lock` 数据目录锁、跨平台浏览器发现、内存探测与备份 |
| `cmd/botora-tray` | 1 / 456 | 1 / 110 | Windows 系统托盘守护与后端 stdin/stdout JSON 管道协同 |
| `internal/mcp` | 3 / 439 | 1 / 161 | Stdio/SSE/Streamable HTTP MCP 客户端与工具桥接 |
| `internal/hooks` | 1 / 358 | 1 / 81 | 工具执行观测与拦截 Hook 注册表 |
| `internal/extensions` | 1 / 315 | 1 / 73 | 扩展能力注册表持久化与 Hook 绑定 |
| `internal/bus` | 1 / 239 | 1 / 86 | 内部异步主题事件总线 |
| `internal/sites` | 4 / 190 | 1 / 49 | 公开网址规则校验、搜索引擎解析与网络探测 |
| 其余支撑包 | 12 / 949 | 4 / 287 | `config`、`limits`、`appsecret`、`botid`、`buildinfo`、`launcher`、`systemlog`、`teststore`、`rainprobe`、`ui-acceptance` |

</details>

### 1.3 核心依赖栈（[go.mod](../go.mod) & [package.json](../web/package.json)）

- **Go 后端**：`cloudwego/eino`、`chromedp` / `cdproto`、`pion/webrtc/v4`、`tailscale.com`（`tsnet` & `client/local`）、`coder/websocket`、`mark3labs/mcp-go`、`tetratelabs/wazero`、`modernc.org/sqlite`、`fyne.io/systray`、`anthropics/anthropic-sdk-go`、`google.golang.org/genai`。
- **Web 前端**：`vue`（`^3.5.46`）、`typescript`（`^6.0.3`）、`vite`（`^8.3.8`）、`vitest`（`5.1.1`）、`vue-tsc`（`3.3.14`）、`happy-dom`。

---

## 2. 整体架构与分层依赖

### 2.1 分层架构图

```mermaid
flowchart TB
    subgraph Frontend["前端界面层 (web/src -> internal/httpapi/ui/dist)"]
        UI["components/ (App.vue, ChatPanel, GroupChatPanel, RemoteViewer, ApplicationSettings)"]
        Comp["composables/ (useEventSync, useBrowserControl, useChatThread, useMessageSubmissions)"]
        APIClient["api/client.ts (fetch + Origin + X-CSRF-Token)"]
        UI --> Comp --> APIClient
    end

    subgraph Entry["程序入口层 (cmd/*)"]
        Tray["cmd/botora-tray (Windows 托盘守护)"]
        CLI["cmd/botora (serve / doctor / backup / workspace-check / update)"]
        Probe["cmd/rainprobe (Responses 探针)"]
        Tray -->|"stdin/stdout JSON 管道"| CLI
    end

    subgraph Access["HTTP 与实时信令层 (internal/httpapi)"]
        Router["server.go (路由分发 + CSP + embed UI)"]
        Auth["auth.go / setup.go / middleware.go (Cookie + Origin + CSRF)"]
        Streams["events.go (SSE) / control.go (WebSocket) / desktop_rtc.go (WebRTC)"]
        SettingsAPI["settings.go (ApplicationSettings 热更新)"]
        DomainAPI["chat / groups / workspace / memory / rules / evolution / skill_drafts"]
        Router --> Auth
        Router --> Streams
        Router --> SettingsAPI
        Router --> DomainAPI
    end

    subgraph Core["核心调度与智能体运行时 (internal/tasks & internal/agent)"]
        TaskSvc["tasks.Service (dispatch / schedule / 资源水位控制)"]
        Assist["assistantRun (toolPolicies 统一门控 / trackedAction / 污点追踪)"]
        ControlLease["Control & lease (r.gate + r.gen 接管排他租约)"]
        Subsys["runtime_wiring.go (memory / rules / evolution / extensions / hooks / bus)"]
        AgentLoop["agent (prompts.go + runner.go Eino 循环 + compaction)"]
        TaskSvc --> Assist --> AgentLoop
        TaskSvc --> ControlLease
        TaskSvc --> Subsys
    end

    subgraph Capabilities["AI 能力与执行终端层"]
        Provider["provider (Responses / ChatCompletions / Anthropic / Gemini / Resilient)"]
        Browser["browser (Profiles 持久化工作区 / EgressProxy / Screencast)"]
        Host["host (文件 / Shell / 窗口 / 键鼠 / DXGI & ScreenCaptureKit & Wayland H.264)"]
        Ext["mcp / skill / workspace / sites / tools"]
    end

    subgraph Persistence["持久化与基础设施层"]
        Store["store (botora.sqlite WAL / Schema v2 / 队列状态机)"]
        Vault["appsettings & appsecret (.application-key + AES-GCM)"]
        Updater["updater (Ed25519 验签 / 自更新 Helper)"]
        Platform["platform & systemlog (.botora.lock / 浏览器路径 / 日志)"]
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

### 2.2 关键解耦约束

- **唯一单库共享连接**：全系统仅通过 `store.Open(dataDir)` 维护单个 SQLite WAL 连接，记忆、规则、扩展与进化子系统复用 `db.DB()` 与 `bus.Bus` 联动。
- **配置快照热切换**：`httpapi.ApplicationSettings` 修改并加密持久化配置后，通过 `atomic.Pointer[tasks.Options]` 无锁切换调度器中的模型适配器（含 `ModelForBot`、`MCPCatalog`）与资源/浏览器配置，不影响正在运行的任务生成闭环。
- **单 Bot 串行与多 Bot 并行**：调度器保证同一 Bot 永不并发执行两个活跃任务；全局并发度由 `tasks.Resources` 按机器 CPU 负载与内存预留（单任务预留 `24 MiB`，单浏览器启动预留 `224 MiB`）动态控制。

---

## 3. 核心模块职责清单

### 3.1 Go 后端核心模块

| 模块 | 关键文件 | 核心入口 | 职责说明 |
| --- | --- | --- | --- |
| **CLI 与托盘** | [cmd/botora/main.go](../cmd/botora/main.go)<br>[cmd/botora/update.go](../cmd/botora/update.go)<br>[cmd/botora-tray/main_windows.go](../cmd/botora-tray/main_windows.go) | `run()`、`serveInstance()`<br>`runUpdateCLI()` | 回环地址校验、剥离敏感环境变量、启动服务与更新 Helper、Windows 托盘守护 |
| **配置与存储** | [internal/config/config.go](../internal/config/config.go)<br>[internal/store/store.go](../internal/store/store.go)<br>[internal/store/schema.go](../internal/store/schema.go)<br>[internal/store/schema.sql](../internal/store/schema.sql)<br>[internal/store/tasks.go](../internal/store/tasks.go)<br>[internal/store/group_runs.go](../internal/store/group_runs.go) | `config.Load()`<br>`store.Open()`、`initDB()`<br>`ClaimNext()`、`Transition()`<br>`AdvanceGroupRun()` | 严格解码 JSON，按 `v2` 基线建库，使用乐观锁认领任务并推进群聊 |
| **加密与设置** | [internal/appsecret/crypto.go](../internal/appsecret/crypto.go)<br>[internal/appsettings/settings.go](../internal/appsettings/settings.go)<br>[internal/appsettings/website_logins.go](../internal/appsettings/website_logins.go) | `Vault.Load()` / `Save()`<br>`WebsiteVault` | 使用 `.application-key` 做 AES-GCM 加密持久化模型密钥、MCP 凭据及网站/个人密码库 |
| **HTTP 与信令** | [internal/httpapi/server.go](../internal/httpapi/server.go)<br>[internal/httpapi/auth.go](../internal/httpapi/auth.go) & `setup.go`<br>[internal/httpapi/chat.go](../internal/httpapi/chat.go) & `events.go`<br>[internal/httpapi/control.go](../internal/httpapi/control.go) & `desktop_rtc.go`<br>[internal/httpapi/settings.go](../internal/httpapi/settings.go) | `NewApplication()`、`auth()`<br>`submitMessage()`、`events()`<br>`control()`、`runDesktopPeer()`<br>`NewApplicationSettings()` | Cookie + Origin + CSRF 校验、CSP 响应头、SSE 实时推流、WS/WebRTC 协同控制通道、设置实时热重载 |
| **任务与工具门控** | [internal/tasks/tasks.go](../internal/tasks/tasks.go)<br>[internal/tasks/chat.go](../internal/tasks/chat.go)<br>[internal/tasks/assistant_tool.go](../internal/tasks/assistant_tool.go)<br>[internal/tasks/assistant_resume.go](../internal/tasks/assistant_resume.go)<br>[internal/tasks/control.go](../internal/tasks/control.go)<br>[internal/tasks/runtime_wiring.go](../internal/tasks/runtime_wiring.go) | `New()`、`dispatch()`、`play()`<br>`toolPolicies`、`invokeGated()`<br>`trackedAction()`<br>`TakeoverBot()`、`ReleaseBot()`<br>`initCoreSubsystems()` | 统一调度与工具门控管线、双锁防过期机制、`assistant_checkpoints` 幂等恢复、人机接管租约与记忆/规则/进化模块初始化 |
| **Agent 运行时** | [internal/agent/prompts.go](../internal/agent/prompts.go)<br>[internal/agent/chat.go](../internal/agent/chat.go)<br>[internal/agent/runner.go](../internal/agent/runner.go)<br>[internal/agent/live.go](../internal/agent/live.go)<br>[internal/agent/compaction.go](../internal/agent/compaction.go) | `systemInstruction()`<br>`RunAssistantWithProgress()`<br>`executeSegment()`<br>`LiveToolMiddleware()` | 嵌入 5 份提示词；静动分层（`<runtime>` 隔离动态上下文以提升 Prompt Cache 命中率）；最多 2 段 × 128 步 Eino 工具循环 |
| **大模型适配** | [internal/provider/client.go](../internal/provider/client.go)<br>[internal/provider/resilient.go](../internal/provider/resilient.go)<br>`responses.go` / `chat_completions.go` / `anthropic.go` / `gemini.go` | `doModelPostOnce()`<br>`Resilient()`、`fitInput()` | 四协议原生适配、窗口动态裁剪、瞬时故障退避重试、提供商冷却与备用切换 |
| **浏览器与宿主机** | [internal/browser/profile.go](../internal/browser/profile.go) & `workspace.go`<br>[internal/browser/egress.go](../internal/browser/egress.go) & `screencast.go`<br>[internal/host/exec.go](../internal/host/exec.go) & `desktop_video.go`<br>[internal/workspace/files.go](../internal/workspace/files.go) & `check.go` | `Profiles.OpenWorkspace()`<br>`StartEgressProxy()`<br>`Exec()`、`ScreenCast`<br>`CheckFile()` | 按 Bot 隔离的持久化 Chromium（`1440×810`）、CONNECT 出口代理、`os.Root` 文件隔离、无 WASI Wasm 检查、跨平台桌面采集 |
| **扩展、记忆与更新** | [internal/memory/](../internal/memory/store.go) & `extractor.go`<br>[internal/rules/engine.go](../internal/rules/engine.go)<br>[internal/evolution/engine.go](../internal/evolution/engine.go)<br>[internal/mcp/client.go](../internal/mcp/client.go) & `skill/`<br>[internal/updater/manager.go](../internal/updater/manager.go) & `client.go` | `memory.Store` / `Extractor`<br>`rules.Engine`<br>`evolution.Engine` / `Verifier`<br>`updater.NewManager()` | 结构化记忆 CRUD/提取/衰减、事件规则评估、技能演化与验证、MCP/Skill 运行时、Ed25519 签名自更新 |

### 3.2 Vue 前端模块

| 分层 | 目录 / 核心文件 | 主要职责 |
| --- | --- | --- |
| **根部与路由编排** | [main.ts](../web/src/main.ts)、[App.vue](../web/src/App.vue)、[useAppSession.ts](../web/src/composables/useAppSession.ts)、[useAppWorkspace.ts](../web/src/composables/useAppWorkspace.ts) | 协调设置与弹窗、会话初始化、Bot 和群聊选择以及工作区导航 |
| **API 封装** | `web/src/api/`（14 个模块，核心 [client.ts](../web/src/api/client.ts)） | 统一注入 `X-CSRF-Token`、解析 `ApiProblem` 错误、分域请求接口 |
| **Composables** | `web/src/composables/`（`useEventSync`、`useBrowserControl`、`useChatThread`、`useComposerImages`、`useMessageSubmissions`、`useModelCatalog`、`useLocale`、`useSystemUpdate`、`usePointerGaze` 等） | SSE 事件同步（150ms 节流）、WS/WebRTC 接管状态机、对话分页/灯箱、消息重试队列、多语言切换与自更新控制 |
| **业务组件** | `web/src/components/{auth,layout,chat,workspace,bot,group,settings,global,task,common}/`（60 个文件） | 认证、三栏/移动端导航、单/群聊、交互输入卡片、远程桌面/浏览器接管画布、工作区编辑器、Bot 形象/记忆/规则/扩展/例程面板与全部设置页 |
| **多语言与工具** | `web/src/locales/`（6 份目录与索引）、`web/src/utils/`（`avatarSvg.ts`、`markdown.ts` 等）、`web/src/constants/{appearance,taskStates}.ts`、`web/src/types/`（13 份类型声明） | 四语界面切换、与 Go 后端严格对齐的 `18×12×2×9` 外观 SVG 渲染（`data-part` + 唯一 `<defs>` ID）、安全 Markdown 渲染与 TS 契约 |

---

## 4. 核心执行链路与状态机

### 4.1 服务端启动链路（[cmd/botora/main.go](../cmd/botora/main.go)）

1. 加载配置 `config.Load()`（校验主监听、`public_origin`、`allowed_origins`、可选的远程访问和 Tailscale 设置、`login_client_ip_header` 与 `desktop_video_ip`）。
2. 采样总内存并通过 `configureRuntimeMemory()` 设置软堆上限，绑定监听端口。
3. 获取数据目录锁 `platform.LockData(cfg.DataDir)`（`.botora.lock`），打开 SQLite 并核对 [schema.sql](../internal/store/schema.sql) 的 `user_version = 2` 基线，再调用 `db.Recover()` 恢复异常中断任务。
4. 启动公开网页受控出口代理 `browser.StartEgressProxy()`，初始化共享 `browser.Manager` 与持久化 `WorkspaceProfiles`（`browser.NewDirectWorkspaceProfiles`）。
5. `httpapi.NewApplicationSettings()` 读取加密设置 vault 并构造 `tasks.Options`，按配置启用固定 `desktop_video_ip` 或 Cloudflare TURN。
6. `tasks.New(ctx, db, b, options)` 初始化内部总线、Hook、记忆引擎、规则引擎、扩展注册表、进化引擎，并启动 `dispatch()`、`schedule()` 及资源监控协程。
7. 初始化自更新管理器 `updater.NewManager()` 与后台检查；若以 Windows 托盘子进程（`-launcher-pipe`）启动，向 `stdout` 报告 `origin` 与更新状态。
8. 创建 `tailscale.Manager` 并从加密设置 Vault（或配置文件托管项）应用 Tailscale 接入模式（`client` / `tsnet`），随后启动 `httpapi.NewApplication()` 托管 REST API、SSE、WebSocket、WebRTC 与内嵌 Vue 静态资源，并实时同步动态 Origin 白名单与 ICE 传输层。

### 4.2 单聊消息、插话与流式生成链路

```mermaid
sequenceDiagram
    participant UI as ChatPanel / useEventSync
    participant API as httpapi.submitMessage
    participant Svc as tasks.Service
    participant DB as store.Store
    participant Agent as agent.RunAssistantWithProgress

    UI->>API: POST /api/bots/{bot}/messages (Cookie + Origin + CSRF)
    API->>Svc: SubmitMessage(...)
    alt 目标 Bot 存在运行中的兼容任务且非定时/new_task
        Svc->>DB: SubmitInterjection() / SubmitResumingInterjection()
        Svc->>Svc: r.gen++ 并取消当前 stepCancel
        Svc->>Svc: startInterjection() 启动无工具只读快速应答
        Note over Svc,Agent: 主任务下轮循环带着新插话重观察工作区后继续
    else 新建任务
        Svc->>DB: SubmitMessage() 写入 tasks(queued) 与 chat_messages(user)
        DB-->>Svc: 触发 TaskSignal 与 EventSignal
    end
    API-->>UI: 202 Accepted (Task)

    Svc->>DB: ClaimNext() 原子认领队列任务
    Svc->>Agent: Execute() / RunAssistantWithProgress()
    Agent-->>Svc: publishLive() + 100ms 节流唤醒 liveSignal -> SSE event: chat_stream
    Agent->>Svc: 串行调用 toolPolicies 门控工具并记录 assistant_checkpoints
    Agent-->>Svc: 返回最终答复 text 与附件
    Svc->>DB: FinishAssistant() 原子落库并迁至 succeeded / failed
    DB-->>UI: SSE event: task_events -> 刷新定稿气泡
```

### 4.3 工具安全门控、污点追踪与恢复机制

- **集中策略表与统一门控（[assistant_tool.go](../internal/tasks/assistant_tool.go)）**：`toolPolicies` 集中声明每个工具的等待期只读放行（`allowWhileWaiting`）、页面观察前置要求（`needsObservedPage`）、污点分类（`toolTaintLocal` / `toolTaintExternal`）及检查点域（`trackHost` / `trackBrowser` / `trackAdmin`）。
- **双锁 + 代次围栏**：执行工具前必按 `r.gate.Lock()` → `s.mu.Lock()` 获取锁并比对 `r.gen`，一旦人工接管或插话触发代次递增，立即以 `errFenced` 拦截至过时调用。
- **污点追踪防提示词注入（[untrusted_guard.go](../internal/tasks/untrusted_guard.go)）**：网页、搜索、读取文件、剪贴板、MCP 与协作消息成功返回后注入污点策略声明并置位 `taintedUntrusted` / `taintedExternal`，随后触发定时任务、Bot 管理或宿主机高危动作时强制确认审批。
- **幂等检查点（[assistant_resume.go](../internal/tasks/assistant_resume.go)）**：关键副作用动作通过参数指纹写入 `assistant_checkpoints`，在确认卡片暂停恢复或进程重启后避免重复执行。

### 4.4 任务状态机（[store/tasks.go](../internal/store/tasks.go) & [tasks/control.go](../internal/tasks/control.go)）

```mermaid
stateDiagram-v2
    [*] --> queued: Submit / SubmitMessage / EnqueueRoutine
    queued --> running: Store.ClaimNext()
    queued --> cancelled: Service.Cancel() / StopGroupRun()

    running --> waiting_user: request_user_input / 高危审批 / 人工登录确认
    running --> pausing: TakeoverBot() 递增 r.gen 并中止当前步
    running --> succeeded: FinishAssistant() / CompleteChat() / CompleteBrowse()
    running --> failed: 不可恢复错误 / report_blocked
    running --> cancelled: Service.Cancel()
    running --> interrupted: 运行期异常断开或重启未恢复任务
    running --> queued: retryRoutine() / RequeueInterruptedTask()

    waiting_user --> running: POST /api/tasks/{id}/input 或插话唤醒
    waiting_user --> pausing: TakeoverBot()
    waiting_user --> cancelled: Service.Cancel()
    waiting_user --> interrupted: 超时或连接断开

    pausing --> manual: TakeoverBot() 锁定人工页面或桌面
    pausing --> running: ReleaseBot() 交还控制权并重新观察
    pausing --> interrupted: 交还重新观察失败
    pausing --> cancelled: Service.Cancel()

    manual --> pausing: ReleaseBot() 撤销租约
    manual --> cancelled: Service.Cancel()
    manual --> interrupted: 服务停止

    interrupted --> cancelled: Service.Cancel()
    succeeded --> [*]
    failed --> [*]
    cancelled --> [*]
```

---

## 5. 高频修改定位索引

| 修改目标 | 后端主要文件 | 前端主要文件 |
| --- | --- | --- |
| **新增 REST 接口 / 修改认证或安全头** | `internal/httpapi/{server,auth,middleware,setup}.go`、`internal/tailscale/*.go` | `web/src/api/client.ts`、`web/src/components/settings/TailscaleSettingsTab.vue` |
| **Bot 外观选项 / 配置白名单** | `internal/store/bot_ui.go`、`internal/store/store.go`、`internal/httpapi/chat.go` | `web/src/constants/appearance.ts`、`web/src/types/{appearance,bot}.ts`、`web/src/utils/avatarSvg.ts` |
| **AI 工具增删或门控策略** | `internal/tasks/{assistant,assistant_tool,assistant_resume,untrusted_guard}.go` | 如涉交互卡片：`web/src/components/chat/UserInputCard.vue` |
| **提示词模板或 Agent 循环步数** | `internal/agent/prompts.go`、`internal/agent/prompts/*.md`、`internal/agent/{chat,runner}.go` | 无需改动 |
| **持久浏览器工作区或 CDP 接管** | `internal/browser/{browser,profile,workspace,egress,screencast}.go`、`internal/tasks/{assistant_workspace,control}.go`、`internal/httpapi/control.go` | `web/src/composables/useBrowserControl.ts`、`web/src/components/workspace/{RemoteViewer,ScreenPreview}.vue` |
| **宿主机权限或桌面 H.264/JPEG 推流** | `internal/tasks/{host,host_desktop}.go`、`internal/host/{exec,file_ops,screencast,desktop_video*}.go`、`internal/httpapi/desktop_rtc.go` | `web/src/composables/useBrowserControl.ts`、`web/src/components/workspace/RemoteViewer.vue` |
| **记忆 / 规则 / 进化 / 扩展与 Skill** | `internal/{memory,rules,evolution,extensions,hooks,bus,skill,mcp}/`、`internal/tasks/runtime_wiring.go` | `web/src/components/bot/{BotMemoryInspector,BotEventRules,BotExtensionsPicker}.vue`、`web/src/components/settings/{MCPSettingsTab,SkillSettingsTab,SkillDraftDialog}.vue` |
| **SQLite 表结构变更** | `internal/store/schema.sql`、`internal/store/schema.go` | 同步更新对应 `web/src/types/*.ts` |
| **定时任务调度逻辑** | `internal/store/{workflows,routine_dispatch}.go`、`internal/tasks/{assistant_schedule,workflows}.go` | `web/src/components/{bot/BotRoutines,global/GlobalRoutinesView}.vue`、`web/src/utils/routines.ts` |

---

## 6. 建议阅读路线

1. **全景与数据模型**：先读 [Makefile](../Makefile)、[deploy/botora.source-dev.example.json](../deploy/botora.source-dev.example.json)、[internal/config/config.go](../internal/config/config.go) 与 [internal/store/schema.sql](../internal/store/schema.sql)，建立表结构与运行约束认知。
2. **启动装配与鉴权通路**：阅读 [cmd/botora/main.go](../cmd/botora/main.go)（`serveInstance`）与 [internal/httpapi/server.go](../internal/httpapi/server.go)、`auth.go`、`middleware.go`。
3. **调度与 Agent 主循环**：阅读 [internal/tasks/tasks.go](../internal/tasks/tasks.go)、`chat.go`、`assistant_tool.go` 与 [internal/agent/prompts.go](../internal/agent/prompts.go)、`chat.go`、`runner.go`。
4. **前端事件流与接管交互**：阅读 [web/src/App.vue](../web/src/App.vue)、[useEventSync.ts](../web/src/composables/useEventSync.ts)、[useBrowserControl.ts](../web/src/composables/useBrowserControl.ts) 与 [RemoteViewer.vue](../web/src/components/workspace/RemoteViewer.vue)。
