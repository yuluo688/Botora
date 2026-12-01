# Botora 源码阅读指南

> 本文档面向新接手或需要深入维护 **Botora** 的开发者，所有结论均基于当前仓库真实源码梳理，覆盖项目规模、整体架构、核心调用链、状态机、高频修改定位、复杂度与历史遗留标注，以及由浅入深的阅读路线。

---

## 1. 项目规模与技术栈

### 1.1 规模统计

以下统计排除了构建产物、依赖与运行时目录（`.git/`、`node_modules/`、`web/node_modules/`、`web/dist/`、`internal/httpapi/ui/dist/`、`data/`、`bin/`、`docs/images/`、`docs/screenshots/`）：

| 类别 | 文件数 | 代码行数 | 说明 |
| --- | ---: | ---: | --- |
| **Go 全部源码** | 464 | 88,379 | Go `1.27.4` |
| ├ Go 生产代码 (`cmd/` + `internal/`) | 282 | 54,388 | 含跨平台 `_windows`/`_linux`/`_darwin` 实现（另含 `internal/agent/prompts/*.md` 8 个内置提示词模板） |
| └ Go 测试代码 (`*_test.go`) | 182 | 33,991 | 含 `tests/e2e`（34 文件 / 9,639 行）与 `tests/live`（7 文件 / 1,684 行） |
| **Web 前端源码 (`web/src/`)** | 113 | 34,032 | 仅统计 `.vue` / `.ts` / `.css`（另含 56 个 `.svg` 与字体/Logo） |
| ├ `.vue` 组件 | 51 | 15,527 | 手写原生组件，无第三方 UI 库 |
| ├ `.ts` 逻辑与类型 | 54 | 6,635 | `api/`、`composables/`、`utils/`、`types/`、`constants/` |
| └ `.css` 分层样式 | 8 | 11,870 | 在 `web/src/main.ts` 按固定顺序导入 |
| **Web 前端测试 (`web/tests/`)** | 12 | 3,854 | Vitest 5 + happy-dom 单元测试 |

### 1.2 核心目录体量分布

<details>
<summary>Go 主要包体量（生产代码 / 测试代码）</summary>

| 包路径 | 生产文件 / 行数 | 测试文件 / 行数 | 核心职责 |
| --- | ---: | ---: | --- |
| `internal/tasks` | 45 / 12,091 | 27 / 6,685 | 任务调度器、Agent 工具集、人机接管租约与并发控制 |
| `internal/host` | 66 / 11,417 | 13 / 1,519 | 跨平台宿主机文件/命令/窗口/键鼠/截屏与 H.264 桌面采集 |
| `internal/store` | 38 / 8,663 | 23 / 3,129 | SQLite 单库持久化、Schema 迁移、队列认领与事务状态机 |
| `internal/httpapi` | 29 / 5,138 | 20 / 4,207 | HTTP/SSE/WebSocket/WebRTC 服务端、鉴权与 CSRF 防护 |
| `internal/browser` | 21 / 4,729 | 19 / 2,343 | Chromium (`chromedp`) 生命周期、隔离工作区与串流采集 |
| `internal/provider` | 17 / 2,996 | 11 / 1,838 | 多协议大模型适配器（Responses/Chat/Anthropic/Gemini）与熔断降级 |
| `internal/updater` | 10 / 2,689 | 1 / 658 | 签名校验、差分升级下载与跨平台自更新 Helper |
| `internal/agent` | 8 / 1,205 | 7 / 577 | 基于 Eino ADK 的对话/工具循环、静态-动态提示词分层组装与实时中间件（另嵌入 `prompts/*.md` 8 份模板） |
| `cmd/botora` | 2 / 799 | 0 / 0 | 主服务端 CLI 入口（`serve`/`doctor`/`backup`/`workspace-check`/`update`） |
| `internal/appsettings` | 3 / 664 | 2 / 157 | 应用设置加密库与站点密码库持久化 |
| `internal/skill` | 4 / 593 | 2 / 178 | `SKILL.md` 文件读写、FrontMatter 解析与 Eino Skill Backend |
| `internal/workspace` | 4 / 536 | 4 / 368 | Bot 工作区文件安全读写、`os.Root` 隔离与 Wasm (`wazero`) 检查 |
| `internal/sites` | 6 / 458 | 2 / 122 | 公开网址白名单校验、搜索引擎解析与直连/代理探测 |
| `internal/mcp` | 3 / 439 | 1 / 161 | Stdio/SSE/StreamableHTTP MCP 客户端连接与工具桥接 |
| `cmd/botora-tray` | 1 / 412 | 1 / 89 | Windows 系统托盘启动器与后端进程守护 |
| `internal/platform` | 10 / 378 | 2 / 170 | 数据目录锁、跨平台浏览器路径发现与备份 |
| `internal/desktop` | 1 / 283 | 1 / 62 | Linux rootless Podman 容器化文本编辑器会话 |
| 其余支撑包 | 14 / 676 | 4 / 333 | `config`、`appsecret`、`botid`、`buildinfo`、`fixture`、`launcher`、`systemlog`、`xpost`、`teststore`、`rainprobe`、`ui-acceptance` |

</details>

<details>
<summary>Web 前端子目录体量</summary>

| 目录 | 文件数 | 代码行数 | 主要职责 |
| --- | ---: | ---: | --- |
| `web/src/` (根) | 3 | 2,200 | `main.ts`、`env.d.ts` 与根编排组件 `App.vue`（2,187 行） |
| `web/src/components/` | 51 | 13,376 | 业务视图（`settings/`、`chat/`、`workspace/`、`common/`、`bot/` 等） |
| `web/src/styles/` | 8 | 11,870 | 8 层样式文件（`dialogs.css` 3,653 行、`inspector.css` 3,610 行、`chat.css` 2,140 行等） |
| `web/src/composables/` | 12 | 2,902 | 状态同步（`useEventSync.ts`）、接管控制（`useBrowserControl.ts`）、消息列表/提交/更新/模型目录等 |
| `web/src/utils/` | 10 | 1,598 | 头像 SVG 渲染引擎、Markdown 渲染、格式转换与设置校验 |
| `web/src/types/` | 13 | 1,141 | 与后端契约对齐的 TypeScript 类型定义 |
| `web/src/api/` | 14 | 643 | `fetch` 统一封装与分域 API 函数 |
| `web/src/constants/` | 2 | 302 | 任务状态枚举与 18 色/12 形/16 眼神头像常量 |

</details>

### 1.3 技术栈与构建形态

- **后端**：Go `1.27.4`、纯 Go SQLite 驱动 `modernc.org/sqlite`、字节跳动 `cloudwego/eino` ADK 智能体循环、`chromedp` / `cdproto` 无头与原生浏览器控制、`pion/webrtc/v4` 桌面视频流、`mark3labs/mcp-go` MCP 协议、`tetratelabs/wazero` 无 WASI 沙箱、`fyne.io/systray` Windows 托盘。
- **前端**：Vue `3.5`（`<script setup>` + Composition API）+ TypeScript `6.0` + Vite `8` + Vitest `5`。打包输出到 `internal/httpapi/ui/dist`，由 `internal/httpapi/server.go` 通过 `//go:embed all:ui` 内嵌进 Go 二进制。

---

## 2. 整体架构、模块职责与依赖关系

### 2.1 分层架构图

```mermaid
flowchart TB
    subgraph Frontend["前端界面层 (web/src, Vite -> ui/dist)"]
        UI["组件层 (App.vue, ChatPanel, GroupChatPanel, RemoteViewer, ApplicationSettings)"]
        Comp["组合式状态 (useEventSync, useBrowserControl, useComposerImages)"]
        API_Client["API Client (api/client.ts: fetch + X-CSRF-Token)"]
        UI --> Comp --> API_Client
    end

    subgraph Entry["程序入口层 (cmd/*)"]
        Tray["cmd/botora-tray (Windows 托盘守护)"]
        CLI["cmd/botora (serve / doctor / backup / update)"]
        Tray -->|"stdin/stdout JSON 管道"| CLI
    end

    subgraph Access["HTTP / 实时信令层 (internal/httpapi)"]
        Router["server.go (路由分发 + CSP + embed UI)"]
        Auth["auth.go / setup.go / middleware.go (Cookie + Origin + CSRF)"]
        Streams["events.go (SSE) / control.go (WebSocket) / desktop_rtc.go (WebRTC)"]
        SettingsAPI["settings.go (ApplicationSettings 热更新)"]
        Router --> Auth
        Router --> Streams
        Router --> SettingsAPI
    end

    subgraph Core["核心调度与运行时层 (internal/tasks & internal/agent)"]
        TaskSvc["tasks.Service (dispatch / schedule / publish / 资源调度)"]
        Assist["assistantRun (工具构建 / trackedAction 检查点 / 污点追踪)"]
        ControlLease["Control & lease (r.gate + r.gen 接管排他租约)"]
        AgentLoop["agent (Eino ADK 循环 / liveModel / stepTextMiddleware)"]
        TaskSvc --> Assist --> AgentLoop
        TaskSvc --> ControlLease
    end

    subgraph Capabilities["AI 能力与执行终端层"]
        Provider["provider (Responses / ChatCompletions / Anthropic / Gemini / Resilient)"]
        Browser["browser (ProfileSession / Page / ManualBrowser / Screencast)"]
        Host["host (文件 / Shell / 窗口 / 键鼠 / DXGI & FFmpeg H.264)"]
        Ext["mcp / skill / workspace / desktop / sites / xpost"]
    end

    subgraph Persistence["持久化与平台基础设施层"]
        Store["store (botora.sqlite WAL / Schema v31 / 事务状态机)"]
        Vault["appsettings & appsecret (.application-key + AES-GCM)"]
        Updater["updater (签名校验 / 自更新)"]
        Platform["platform & systemlog (数据目录锁 / 浏览器路径 / 日志)"]
    end

    API_Client -->|"HTTP / SSE / WS / WebRTC"| Router
    CLI --> Access
    CLI --> TaskSvc
    CLI --> Persistence
    Access --> TaskSvc
    Access --> Store
    Access --> Updater
    Assist --> Provider
    Assist --> Browser
    Assist --> Host
    Assist --> Ext
    ControlLease --> Browser
    ControlLease --> Host
    ControlLease --> Ext
    TaskSvc --> Store
    SettingsAPI --> Vault
    SettingsAPI --> Provider
    SettingsAPI --> Ext
```

### 2.2 模块职责与依赖方向

Botora 采用“**后端单进程中心调度 + SQLite 事务真源 + 严格单向依赖**”的设计：

1. **核心状态真源下沉到 `internal/store`**：`store` 不依赖 `tasks`、`httpapi`、`browser` 或 `agent`（仅依赖 `appsecret`、`botid`、`sites`、`workspace`）。所有任务排队、状态流转、群聊轮次、定时任务触发和事件序列都由 `store` 在 SQLite 事务内原子提交，并通过内存中的 `signal` 广播唤醒等待协程。
2. **并发与接管控制集中于 `internal/tasks`**：`tasks.Service` 是业务编排中枢，协调 `store`、`browser`、`host`、`desktop`、`agent`、`provider`、`mcp`、`skill`。对外暴露线程安全方法供 `httpapi` 调用。
3. **跨层解耦接口**：
   - `tasks.Options` 通过 `MCPCatalog`、`XPublisher` 接口及 `model.ToolCallingChatModel`（Eino 标准接口）接收来自 `httpapi.ApplicationSettings` 的配置快照（`atomic.Pointer[Options]`）。
   - `browser.ManagerConfig.AcquireProcess` 注入 `tasks.Resources.AcquireBrowser`，避免 `browser` 直接依赖 `tasks`。
   - `updater.Manager` 通过 `blockerProbe` 和 `onApply` 回调函数向 `cmd/botora` 和 `tasks.Service` 查询/暂停任务准入，保持更新器与业务解耦。

---

## 3. 各模块核心文件与入口函数

### 3.1 Go 后端模块清单

| 模块 | 核心文件 | 关键入口函数 / 结构体 | 具体用途 |
| --- | --- | --- | --- |
| **主程序入口** | `cmd/botora/main.go`<br>`cmd/botora/update.go` | `main()`、`run()`、`serveInstance()`<br>`runUpdateCLI()`、`runUpdateHelperCLI()` | 解析子命令，校验非 root 运行与回环地址限制，清理敏感环境变量，组装并启动全栈服务与自更新辅助进程 |
| **托盘/辅助工具** | `cmd/botora-tray/main_windows.go`<br>`cmd/rainprobe/main.go`<br>`cmd/ui-acceptance/main.go` | `run()`、`startBackend()`、`overseeBackend()`<br>`main()` | Windows 托盘常驻、模型协议诊断探测、本地 `8798` 隔离 UI 截图验收服务 |
| **配置加载** | `internal/config/config.go` | `Config`、`Load()` | 读取并严格校验（`DisallowUnknownFields`）JSON 配置，强制回环监听与 HTTPS 外网规则 |
| **数据持久化** | `internal/store/store.go`<br>`internal/store/schema.go`<br>`internal/store/schema.sql`<br>`internal/store/tasks.go`<br>`internal/store/chat.go`<br>`internal/store/groups.go`<br>`internal/store/workflows.go`<br>`internal/store/routine_dispatch.go`<br>`internal/store/user_input.go` | `Open()`、`EventSignal()`、`TaskSignal()`<br>`initDB()`、`upgradeSchema()`<br>`Submit()`、`ClaimNext()`、`Transition()`、`Recover()`<br>`SubmitMessageWithMedia()`、`FinishAssistant()`、`hydrateTaskChatDetails()`<br>`SubmitGroupMessageWithMedia()`、`AdvanceGroupRun()`、`queryGroupMessages()`<br>`AddRoutineForTask()`、`FireAvailableRoutines()`<br>`RequestAssistantInput()`、`latestTaskInputEventsBatch()` | 管理单库 SQLite (WAL) 连接、31 版 Schema 初始化与备份式升级、任务队列与乐观锁状态机、单聊/群聊批量元数据水合与上下文构建、定时任务计算及交互表单检查点 |
| **加密与设置** | `internal/appsecret/crypto.go`<br>`internal/appsettings/settings.go`<br>`internal/appsettings/website_logins.go` | `ReadKey()`、`ReadCipher()`<br>`Vault.Load()`、`Vault.Save()`<br>`WebsiteVault` | 使用 `.application-key`（32 字节密钥 + AES-GCM）加密存储模型密钥、MCP 环境变量与站点登录凭据，防止配置明文入库 |
| **HTTP / 实时通道** | `internal/httpapi/server.go`<br>`internal/httpapi/middleware.go`<br>`internal/httpapi/auth.go`<br>`internal/httpapi/setup.go`<br>`internal/httpapi/chat.go`<br>`internal/httpapi/groups.go`<br>`internal/httpapi/images.go` & `chat_files.go`<br>`internal/httpapi/workspace.go` & `workspace_files.go`<br>`internal/httpapi/events.go`<br>`internal/httpapi/control.go`<br>`internal/httpapi/desktop_rtc.go`<br>`internal/httpapi/settings.go` | `NewApplication()`、`newAPI()`、分域路由方法 (`authRoutes` 等)<br>`auth()`、`fail()`、`problem()`<br>`login()`、`setup()`、`changePassword()`<br>`submitMessage()`、`submitTaskInput()`<br>`submitGroupMessage()`、`stopGroupRun()`<br>`readBoundedBody()`、`writeBinaryResponse()`、`serveInlineOrDownloadFile()`<br>`action()`、`workspace()`、`restoreWorkspace()`<br>`events()`<br>`control()`、`controlInputQueue`<br>`runDesktopPeer()`、`sendDesktopVideo()`<br>`NewApplicationSettings()`、`appSettings()` | 托管内嵌前端与按域拆分的 REST API；统一处理媒体限流上传与下载响应头；校验 Cookie 会话、Origin 与 CSRF；推送 SSE 实时流；托管控制 WebSocket 与 WebRTC H.264 桌面视频推流；运行时热编译模型与扩展配置 |
| **任务调度与工具** | `internal/tasks/tasks.go`<br>`internal/tasks/chat.go`<br>`internal/tasks/assistant.go`<br>`internal/tasks/assistant_tool.go`<br>`internal/tasks/assistant_resume.go`<br>`internal/tasks/assistant_workspace.go`<br>`internal/tasks/host.go` & `host_desktop.go`<br>`internal/tasks/control.go`<br>`internal/tasks/bot_collab.go`<br>`internal/tasks/bot_factory.go`<br>`internal/tasks/interjection.go`<br>`internal/tasks/workflows.go`<br>`internal/tasks/resources.go` | `New()`、`dispatch()`、`claimNextAvailable()`、`play()`、`Cancel()`<br>`chat()`、`finishAssistantGeneration()`<br>`assistantRun`、`tools()`<br>`toolPolicies`、`invokeGated()`、`newGatedTool()`、`newGatedMapTool()`、`toolReady()`<br>`trackedAction`、`resumeInstructions()`<br>`openWorkspace()`、`inspectWorkspace()`、`clickWorkspace()`<br>`appendHostTools()`、`requestConfirmation()`<br>`TakeoverBot()`、`connect()`、`Input()`、`ReleaseBot()`<br>`askOtherBot()`、`delegateToBot()`<br>`runCreateBotTool()`、`runUpdateBotTool()`<br>`SubmitMessageWithMedia()`、`replyInterjection()`<br>`schedule()`、`publish()`<br>`Resources`、`monitorResources()` | 统一维护全局 Bot 任务分发、资源水位控制、对话上下文装配、声明式工具策略与统一门控管线、`r.gate`/`r.gen` 并发排他接管、插话分流、跨 Bot 协作、定时任务轮询和 X 平台发布队列 |
| **Agent 运行时** | `internal/agent/prompts.go` & `prompts/*.md`<br>`internal/agent/chat.go`<br>`internal/agent/runner.go`<br>`internal/agent/demo.go`<br>`internal/agent/editor.go`<br>`internal/agent/live.go`<br>`internal/agent/public.go`<br>`internal/agent/skill_draft.go` | `systemInstruction()`、`formatRuntimeContext()`<br>`RunChat()`、`RunAssistantWithProgress()`、`messagesWithRuntime()`<br>`Execute()`、`executeSegment()`、`PlainGenModelInput()`、`stepTextMiddleware`<br>`Tick()`、`RunLiveFixture()`<br>`RunEditor()`<br>`liveModel`、`liveToolMiddleware`<br>`RunPublicConversation()`<br>`RunSkillExample()` | `go:embed` 加载 8 份提示词模板；按静态到动态分层组装 System 指令并用 `<runtime>` 用户消息隔离动态时间/运行态以利 Prompt Cache；`PlainGenModelInput` 禁用 Eino FString `{}` 展开；`runner.go` 驱动 `ChatModelAgent`（最多 2 段 × 128 步）并保留跨 `r.gen` 恢复的 `AssistantProgress`；`demo.go` 专注内置测试页夹具 |
| **模型协议适配** | `internal/provider/client.go`<br>`internal/provider/wrapper.go`<br>`internal/provider/resilient.go`<br>`internal/provider/responses.go` / `chat_completions.go` / `anthropic.go` / `gemini.go` | `doModelPostOnce()`、`trackRequest()`<br>`budgetModel`、`Stream()` / `Generate()`<br>`Resilient()`、`Health`、`retryModel()`<br>`NewResponses()` 等构造函数 | 封装四大上游协议；按上下文窗口动态裁剪历史（`fitInput`）；对零输出瞬时故障执行退避重试、主备切换与协议间 `Extra` 字段清洗 |
| **浏览器引擎** | `internal/browser/browser.go`<br>`internal/browser/profile.go`<br>`internal/browser/workspace.go`<br>`internal/browser/manual.go`<br>`internal/browser/screencast.go` | `Manager`、`rootContext()`、`NewWebGroup()`<br>`Profiles`、`OpenWorkspace()`、`OpenAt()`<br>`WorkspaceNavigate()`、`ObserveWorkspace()`、`ClickWorkspace()`、`Page.handleNavigationOrDialogEvent()`<br>`ManualBrowser.Tab()`<br>`Page.Start()`、`Page.Apply()` | 管理共享无头与原生窗口 Chromium 实例；按 `bot_id` 隔离用户资料目录与下载目录；共用顶层导航/弹窗 CDP 事件处理并实现 `Page.startScreencast` 实时串流 |
| **宿主机控制** | `internal/host/files.go` & `file_ops.go`<br>`internal/host/exec.go` & `bg_exec.go`<br>`internal/host/screen_*.go` & `input_*.go`<br>`internal/host/screencast.go`<br>`internal/host/desktop_video*.go` | `ResolvePath()`、`IsSensitiveReadPath()` / `IsSensitiveWritePath()`<br>`Exec()`、`BgManager`<br>`CaptureScreen()`、`MouseControl()`、`KeyboardControl()`<br>`ScreenCast`、`StartScreenCastDeferred()`<br>`OpenDesktopVideoForCast()` | 跨平台（Windows/macOS/Linux X11&Wayland）桌面截屏、键鼠注入、窗口与进程管理、敏感路径判定；通过系统原生捕获（DXGI/ScreenCaptureKit/PipeWire）与 FFmpeg 输出 H.264 码流 |
| **扩展与隔离** | `internal/mcp/client.go`<br>`internal/skill/backend.go`<br>`internal/workspace/files.go` & `check.go`<br>`internal/desktop/desktop.go`<br>`internal/sites/` & `internal/fixture/` | `Connect()`、`TestServer()`<br>`skill.Store`、`ForBot()`<br>`ListFiles()`、`ReadText()`、`CheckFile()`<br>`desktop.Runner.Open()`<br>`PublicWeb()`、`SearchWeb()`、`fixture.Start()` | MCP 外部服务连接；`data_dir/skills/<id>/SKILL.md` 管理；基于 `os.Root` 防符号链接逃逸的工作区文件存取与 Wasm 检查；Rootless Podman 文本编辑器；公开站点安全策略与离线测试网关 |

### 3.2 Vue 前端模块清单

| 目录 | 核心文件 | 关键导出 / 组件 | 具体用途 |
| --- | --- | --- | --- |
| **应用根部** | `web/src/main.ts`<br>`web/src/App.vue` | `createApp(App)`<br>全局响应式编排 | 按序加载 8 份 CSS；衔接鉴权、Bot/群聊切换、弹窗调度与右侧 Inspector 面板（模型目录、消息发送、系统更新已下沉至独立 composable） |
| **API 封装** | `web/src/api/client.ts`<br>`web/src/api/{auth,bots,chat,groups,tasks,workspace,files,settings,skillDrafts,update,images,tokenUsage}.ts` | `apiRequest()`、`setCsrfProvider()`<br>各分域请求函数 | 自动注入 `X-CSRF-Token`、处理 204 空响应、统一解析 `ApiProblem` 为 `ApiError` |
| **Composables** | `web/src/composables/useEventSync.ts`<br>`web/src/composables/useBrowserControl.ts`<br>`web/src/composables/useComposerImages.ts`<br>`web/src/composables/useChatThread.ts`<br>`web/src/composables/useMessageSubmissions.ts`<br>`web/src/composables/{useModelCatalog,useSystemUpdate}.ts` | `useEventSync()`、`useBrowserControl()`<br>`useComposerImages()`、`useChatThread()`<br>`useMessageSubmissions()`<br>`useModelCatalog()`、`useSystemUpdate()` | 维护 `/api/events` SSE 与 150ms 节流同步；接管 WS/WebRTC 协同控制；共用对话列表滚动/分页/灯箱、消息重试队列、模型目录与系统更新重启控制 |
| **业务组件** | `components/auth/AuthScreen.vue`<br>`components/layout/{BotSidebar,GlobalRail,MobileNav}.vue`<br>`components/chat/{ChatPanel,GroupChatPanel,ChatArtifactList,BotTurnBody,UserInputCard}.vue`<br>`components/workspace/{RemoteViewer,ScreenPreview,WorkspaceFiles}.vue`<br>`components/settings/{ApplicationSettings,MCPSettingsTab,SkillSettingsTab,PasswordVaultTab,SystemUpdateTab,SkillDraftDialog}.vue`<br>`components/bot/{BotAvatar,AppearanceEditor,BotFormDialog,BotManagePanel,BotRoutines}.vue`<br>`components/global/{GlobalRoutinesView,GlobalFilesView,TokenUsageView}.vue`<br>`components/task/{TaskDetail,TaskTools,LessonReplay}.vue` | 各自对应单文件组件 | 登录初始化、三栏/移动端导航、单聊与群聊对话流及共用附件卡片、实时交互卡片、桌面/浏览器接管画布、工作区文件编辑器、全套应用设置、动态 SVG 头像与全球化定时例程/文件/用量面板 |
| **工具与常量** | `utils/{avatarSvg,markdown,chatTurn,settings,format,imageUpload,fileTypes,url,routines}.ts`<br>`constants/{appearance,taskStates}.ts`<br>`types/*.ts` | `renderAvatarSvg()`、`renderMarkdown()`、`buildModelSelectOptions()`、`TASK_STATE_LABELS` | SVG 多部件头像生成（含防渐变串扰唯一 ID 与 `data-part` 动效钩子）、安全 Markdown 解析、与后端对齐的状态/外观白名单 |

---

## 4. 核心调用链与状态机

### 4.1 程序启动链路

1. **桌面启动器路径（可选，Windows）**：`cmd/botora-tray/main_windows.go:run` 创建单实例命名事件 `Local\Botora.Tray.OpenPanel`，通过 `startBackend()` 拉起 `botora.exe serve -launcher-pipe`，经 `stdin`/`stdout` JSON 行管道接收就绪地址 `launcher.Ready` 并下发 `check_update` / `apply_update` 指令。
2. **后端启动装配（`cmd/botora/main.go`）**：
   - `run()` 解析子命令（`serve`/`doctor`/`backup`/`workspace-check`/`update`），并**主动清除**进程环境中的 `RAINCPA_API_KEY`、`BOTORA_*` 等凭证变量，防止子进程（如 Chromium）继承。
   - `serveInstance()` 依次完成：
     1. 校验非 root 用户（确保不关闭 Chromium 沙箱）并调用 `configureRuntimeMemory()` 设置软内存上限 `GOMEMLIMIT`（为 Chromium 预留内存）。
     2. `net.Listen("tcp", cfg.Listen)` 抢占回环端口，随后 `platform.LockData(cfg.DataDir)` 锁定数据目录。
     3. `store.Open(cfg.DataDir)` 打开/升级 `botora.sqlite`，随后 `db.Recover()` 恢复异常中断的任务（满足 `CanResumeOnRestart()` 且检查点完整的重新入队，其余标为 `interrupted`）。
     4. 启动内置测试与受控出口代理（`fixture.Start()`、`fixture.StartGitHubLogin()`、`fixture.StartManualWeb()`），构造全局共享 `browser.Manager`、`Profiles` 与 `NewDirectWorkspaceProfiles`。
     5. `httpapi.NewApplicationSettings()` 读取加密配置并编译模型适配器与扩展目录。
     6. `tasks.New(ctx, db, b, options)` 构造任务服务并拉起常驻后台协程：`dispatch()`、`schedule()`、`publish()`，以及（若注入资源采样器）`monitorResources()`、`reclaimBrowserResources()`。
     7. `updater.NewManager()` 校验暂存更新并启动后台周期检查；`httpapi.NewApplication()` 注册全部路由并启动 `http.Server`。
3. **前端启动链路（`web/src/main.ts` -> `App.vue`）**：
   - 检查 `GET /api/setup`（是否需要首次设置密码）及 `GET /api/session`。
   - 登录成功后获取 CSRF Token 与能力开关，调用 `useEventSync.startEvents()` 建立 `/api/events` SSE 长连接，并并行拉取 `bots`、`groups`、`conversation`、`workspace` 与可用模型目录。

### 4.2 消息发送与流式响应链路

```mermaid
sequenceDiagram
    autonumber
    actor User as 管理员 (Web UI)
    participant ChatUI as ChatPanel.vue / App.vue
    participant HTTP as httpapi.submitMessage
    participant Svc as tasks.Service
    participant DB as store.Store (SQLite)
    participant Agent as agent.RunAssistantWithProgress
    participant SSE as httpapi.events (/api/events)

    User->>ChatUI: 输入消息并点击发送 (携带 client_request_id)
    ChatUI->>HTTP: POST /api/bots/{bot}/messages (Cookie + Origin + CSRF)
    HTTP->>Svc: SubmitMessageWithMedia(...)
    alt 目标 Bot 存在运行中的聊天任务且非定时创建请求
        Svc->>DB: SubmitInterjection() / SubmitResumingInterjection()
        Svc->>Svc: r.gen++ 并取消当前 stepCancel
        Svc->>Svc: startInterjection() 启动无工具只读快速答复协程
        Note over Svc,Agent: 原任务将在下一轮循环带着新插话重观察页面并继续
    else 无活跃兼容任务或带附件/new_task
        Svc->>DB: SubmitMessageWithMedia() 写入 tasks(queued) 与 chat_messages(user)
        DB-->>Svc: commitTaskAndEvents() 触发 TaskSignal & EventSignal
    end
    HTTP-->>ChatUI: 202 Accepted (Task)

    loop 调度循环 Service.dispatch()
        Svc->>DB: ClaimNext(busyBots) 原子认领队列中首个空闲 Bot 任务
        Svc->>Svc: play() -> chat() 构建上下文与 assistantRun
    end

    Svc->>Agent: RunAssistantWithProgress (启用 liveModel & liveToolMiddleware)
    loop Eino ADK 迭代 (每段最多 128 步)
        Agent->>Agent: Stream() 产出增量文本 / 工具调用通知
        Agent-->>Svc: publishLive() 更新内存 liveChatTurn & liveRevision
        Svc-->>SSE: liveSignal 唤醒 (100ms 节流推送 event: chat_stream)
        SSE-->>ChatUI: useEventSync 更新 liveChat[task_id] 实时渲染气泡
        Agent->>Svc: 串行调用本地/浏览器/宿主机/MCP 工具
    end
    Agent-->>Svc: 返回最终答复 text
    Svc->>DB: FinishAssistant() 原子写入回复、产物附件并迁移至 succeeded/failed
    DB-->>SSE: EventSignal 唤醒推送 task_events -> 前端刷新会话定稿
```

### 4.3 AI 工具调用、安全围栏与断点恢复链路

所有聊天期工具均通过 `internal/tasks/assistant.go`（`assistantRun.tools`）装配，在进入具体业务前经过严密的多重护栏：

1. **声明式工具策略与统一锁闸门**：
   - 字符串键值参数工具经 `internal/tasks/assistant_tool.go:newGatedMapTool` 注册，强类型工具经 `newGatedTool` 注册，交互卡片经 `internal/tasks/user_input.go:userInputTool` 注册，三者统一汇总到 `assistant_tool.go:invokeGated` 执行管线并由集中式声明表 `toolPolicies` 驱动策略；外部 MCP 工具另由 `internal/tasks/mcp_skill.go:guardedMCPTool` 单独包装以支持异步调用期间释放 `r.gate`。
   - **锁序铁律**：工具执行前必先 `a.r.gate.Lock()`，再进入 `a.toolReady(ctx, gen, name)` 内获取 `a.s.mu.Lock()`。若期间发生人工接管或插话导致 `a.r.gen != gen`，立即返回 `errFenced` 拦截过时模型输出。
   - 当任务处于 `waiting_user` 且存在 `PendingInput` 时，`toolReady` 根据 `toolPolicies[name].allowWhileWaiting` 仅放行只读工具（如 `host_read`、`inspect_browser_workspace`、`list_workspace_files` 等），写操作统一返回 `errTaskWaiting`。
2. **提示词缓存分层与 Eino 串行执行**：
   - `internal/agent/prompts.go:systemInstruction` 从 `internal/agent/prompts/*.md` 读取静态核心指令，按“核心模板 → 策略补充 → `Role` → `Memory` → `GroupSystemPrompt` → `OlderHistory`”由静到动拼装 System 指令，保持跨轮前缀稳定。
   - `internal/agent/chat.go:Conversation.messagesWithRuntime` 通过 `formatRuntimeContext` 将当前服务时间与 `Runtime` 等易变上下文注入 `<runtime>` `schema.UserMessage`（支持 `RuntimeAfterGoal` 控制插入位置），避免动态时间破坏 System Prompt 缓存。
   - `internal/agent/runner.go:executeSegment`（以及 `internal/tasks/mcp_skill.go:forkSkillAgentHub.Get`）显式设置 `GenModelInput: PlainGenModelInput`，绕过 Eino 默认 FString 模板解析以免提示词或技能文本中的字面 `{}` 报错；同时强制 `ExecuteSequentially: true`，并通过 `stepTextMiddleware.AfterModelRewriteState` 在工具执行前同步落库模型夹带的中间进度文本（`assistant_notice`）。
3. **非可信数据污点追踪（防间接提示词注入）**：
   - `internal/tasks/untrusted_guard.go:toolDataClassification` 将网页、搜索、文件读取、剪贴板、桌面视觉、MCP、协作回复等标记为 `isUntrusted` / `isExternal`。
   - 成功返回时经 `wrapUntrustedToolResult` 注入 `"untrusted_data": true` 与策略声明，同时置位 `a.taintedUntrusted` / `a.taintedExternal`。
   - 一旦任务被外部数据污染，后续触发 `create_botora_schedule`、`create_bot`、`host_attach_file` 等敏感动作时，强制弹出确认卡片（`requestActionConfirmation` / `requestHostConfirmation`）。
4. **幂等动作检查点与等待恢复**：
   - `internal/tasks/assistant_resume.go:trackedAction` 对所有可能产生副作用的工具（浏览器点击输入、宿主机写/改/执行、MCP、定时任务、Bot 管理）在执行前计算规范化参数指纹，先调用 `db.BeginAssistantAction()` 写入 `assistant_checkpoints`，执行成功后调用 `db.CompleteAssistantAction()`。
   - 若工具发起交互表单（`userInputTool`）或高危审批（`requestConfirmation`），`db.RequestAssistantInput()` 将任务转为 `waiting_user` 并保存 `AssistantCheckpoint`；用户在前端提交 `POST /api/tasks/{id}/input` 后，`Service.SubmitTaskInput()` 解密/替换凭据为任务内临时引用 `botora-credential-...`，写入一次性放行列表并递增 `r.gen++`、`r.wake` 唤醒 `chat()` 主循环继续推理。
   - 若进程意外重启，启动时 `store.Recover()` 根据 `CanResumeOnRestart()` 与 `checkpoint.JournalStarted` 判断是否自动重新入队；恢复后 `trackedAction` 拦截已执行指纹并向模型返回 `previously_attempted`，避免重复扣费或重复副作用。

### 4.4 多 Bot 调度与协作链路

```mermaid
flowchart LR
    subgraph GlobalQueue["1. 全局队列调度 (tasks.Service)"]
        Dispatch["Service.dispatch()"] -->|"TaskSignal / wakeDispatch"| Claim["claimNextAvailable()"]
        Claim -->|"检查 CPU/内存水位"| Reserve["Resources.reserveTask()"]
        Reserve -->|"排除 busy Bot 与 idleControl"| SQLClaim["Store.ClaimNext()"]
        SQLClaim -->|"同一 Bot 严禁并发; 跨 Bot 并行"| RunWorker["goroutine s.play(r, t)"]
    end

    subgraph GroupRelay["2. 群聊多 Bot 接力 (store/groups.go)"]
        GMsg["POST /api/groups/{group}/messages"] --> GSub["SubmitGroupMessageWithMedia()"]
        GSub -->|"取消旧 Run 排队任务; 创建 group_runs"| GDispatch["dispatchGroupBotTx() 入队首个成员 Task"]
        GDispatch -->|"常规任务执行"| ChatExec["Service.chat(groupChatContext)"]
        ChatExec -->|"defer 钩子"| GAdv["AdvanceGroupRun(taskID, endRequested)"]
        GAdv -->|"解析回复 @名称 / discuss 轮转 / max_rounds"| NextDecision{"还有下一位?"}
        NextDecision -->|"是"| GDispatch
        NextDecision -->|"否 或 end_group_discussion"| GDone["group_runs = completed"]
    end

    subgraph DirectCollab["3. 运行期跨 Bot 协作 (tasks/bot_collab.go)"]
        Ask["ask_other_bot (同步只读问答, 限深 3 / 限次 4)"] -->|"超时 45s"| SubConv["runConsultBot()"]
        Delegate["delegate_to_bot (异步委派普通任务)"] -->|"写入 bot_exchanges + 释放 waitingDelegation 并发槽"| Poll["get_delegated_task() 轮询/等待结果"]
        Factory["create_bot / update_bot / delete_bot / create_group"] -->|"动态增删改"| DBBots["bots / chat_groups 表"]
    end
```

### 4.5 核心任务状态机

下表与状态图对应 `internal/store/tasks.go`、`internal/tasks/tasks.go`、`internal/tasks/control.go` 及 `internal/tasks/user_input.go` 中的真实流转：

```mermaid
stateDiagram-v2
    [*] --> queued: Submit / SubmitMessageWithMedia / Handoff / EnqueueRoutine

    queued --> running: Store.ClaimNext() 认领并分配 run_id
    queued --> cancelled: Service.Cancel() / StopGroupRun()

    running --> waiting_user: request_user_input / 高危审批 / 示教或登录就绪
    running --> pausing: TakeoverBot() / requestLogin() 递增 r.gen 并中止当前步骤
    running --> succeeded: FinishAssistant() / CompleteChat() / CompleteDesktop() / CompletePatch()
    running --> failed: 模型/工具不可恢复错误或 report_blocked
    running --> cancelled: Service.Cancel()
    running --> interrupted: 运行中丢失浏览器或进程退出(非可恢复类)
    running --> queued: 定时任务遇瞬时错误 retryRoutine() 或重启恢复 RequeueInterruptedTask()

    waiting_user --> running: POST /api/tasks/{id}/input (SubmitTaskInput) 或插话唤醒
    waiting_user --> pausing: 用户发起 TakeoverBot()
    waiting_user --> cancelled: Service.Cancel()
    waiting_user --> interrupted: 人工登录超时或页面断开

    pausing --> manual: TakeoverBot() 获取 r.gate 并锁定人工接管页面
    pausing --> running: ReleaseBot() 交还控制权并重新观察页面 / Takeover 失败回退
    pausing --> succeeded: ReleaseBot() 结束 KindDesktop / KindProfile / KindLesson
    pausing --> interrupted: 交还后重新观察失败或登录授权过期
    pausing --> cancelled: Service.Cancel()

    manual --> pausing: ReleaseBot() / AuthorizeLoginRead() 撤销租约并清理控制权
    manual --> cancelled: Service.Cancel()
    manual --> interrupted: 服务停止

    interrupted --> cancelled: Service.Cancel()
    succeeded --> [*]
    failed --> [*]
    cancelled --> [*]
```

### 4.6 浏览器控制与人工接管链路

```mermaid
flowchart LR
    subgraph AI_Path["AI 控制路径 (受 r.gate + r.gen 保护)"]
        OpenTool["open_browser_workspace"] -->|"优先复用 idleBrowsers[bot]"| ProfileOpen["WorkspaceProfiles.OpenWorkspace()"]
        ProfileOpen -->|"按 bot_id 隔离目录 browser-workspace"| Chrome["Chromium 实例 (Headless 或 NativeWindow)"]
        Chrome --> Observe["ObserveWorkspace() 生成 observation_id 与元素坐标"]
        Observe --> Verif["try_browser_verification (先视觉识别+正常点击最多2轮)"]
        Observe --> Act["click / pointer / type / key / useSavedLogin / evaluate"]
        Act -->|"任务结束不立即销毁"| IdlePool["retainIdleWorkspaceLocked() 保留在 idleBrowsers 池"]
    end

    subgraph Human_Takeover["人工接管控制通道"]
        ReqTakeover["POST /api/bots/{bot}/workspace/takeover"] -->|"TakeoverBot / TakeoverSavedWorkspace"| Lease["抢占全局唯一 s.lease, 生成 token, r.gen++"]
        Lease --> WS["GET /api/bots/{bot}/workspace/control (WebSocket)"]
        WS -->|"首包鉴权 token"| Capture["StartCapture: Page.Start (CDP Page.startScreencast)"]
        Capture -->|"JPEG 帧流"| Canvas["前端 RemoteViewer.vue Canvas 绘制"]
        Canvas -->|"mouse/scroll/text/tab 携带递增 seq"| InputQ["controlInputQueue 合并/限流 -> Control.Input() -> Page.Apply()"]
        ReqRelease["POST /api/bots/{bot}/workspace/release"] -->|"ReleaseBot: 停流 + ObserveWorkspace 刷新状态 + r.gen++"| Resume["唤醒 chat() 注入交还提示词"]
    end
```

- **两套浏览器模式说明**：
  - **Bot 持久工作区模式**（`WorkspaceProfiles != nil`，现代默认配置）：AI 与人工操作**同一 Chromium 标签页会话**（`r.workspaceWeb = true`），保留 Cookie/登录态，支持多标签页与下载附件；支持任务结束后的“空闲工作区接管”（`workspace_saved.go`）。
  - **无工作区/老公开浏览隔离模式**（`WorkspaceProfiles == nil`）：通过 `browser.Manager` 打开只读公开网页组，人工接管时另起完全隔离的 `ManualBrowser` 标签页（cookies 不回流给 AI）。

### 4.7 电脑（宿主机）控制与桌面接管链路

1. **工具分层与安全审批（`internal/tasks/host.go` & `host_desktop.go`）**：
   - 受 Bot 的 `host_control` 字段控制：`off`（禁用全部宿主机工具）、`standard`（默认，读写工作区外敏感路径、命令执行、GUI 键鼠、窗口控制、杀进程、启动应用均需用户审批确认）、`full`（放行除 Botora 内部 `data_dir` 以外的宿主机操作；通过聊天 `create_bot`/`update_bot` 禁止直接设为 `full`）。
   - 桌面相关工具覆盖：`host_screen`（`info`/`capture`/`see` 截图及视觉分析，输出屏幕坐标与缩放比）、`host_mouse`、`host_keyboard`、`host_windows`、`host_launch`、`host_clipboard`、`host_process`、`host_background`（`host.BgManager` 后台进程跟踪）与 `request_host_takeover`。
2. **桌面流接管与 WebRTC/JPEG 双通道（`httpapi/control.go`、`httpapi/desktop_rtc.go`、`host/desktop_video.go`、`host/screencast.go`）**：
   - AI 调用 `request_host_takeover` 将 `r.hostScreenActive = true` 并将任务暂停在 `waiting_user`。
   - 用户接管建立 WebSocket（`desktop_video: true`）后，后端通过 `host.StartScreenCastDeferred` 初始化桌面采集并下发 TURN/STUN 配置（支持 `BOTORA_CLOUDFLARE_TURN_*` 或 `desktop_video_ip`）。
   - **优先路径（WebRTC H.264）**：前端发起 `desktop_video_offer` SDP -> `httpapi/desktop_rtc.go:runDesktopPeer` 创建 `pion/webrtc` PeerConnection -> `host.OpenDesktopVideoForCast` 打开系统原生/FFmpeg H.264 编码流水线（Windows DXGI + NVENC/QSV/AMF/libx264，macOS 原生 VideoToolbox，Linux X11/Wayland Portal + libx264/VAAPI）-> `sendDesktopVideo` 根据 RTCP 丢包与 GCC 带宽估计在 5 档画质/帧率间自适应切换；鼠标悬停通过无序不可靠 `desktop-pointer` DataChannel 低延迟发送。
   - **降级路径（JPEG 帧流）**：当浏览器不支持 H.264 协商或采集不可用时，前端发送 `desktop_video_fallback`，后端调用 `cast.EnableJPEG()` 回退到 140ms 周期截屏差量 JPEG 推流（`host.ScreenCast.run`）。
3. **补充：Linux 容器化隔离编辑器（`KindDesktop`）**：`internal/desktop/desktop.go` 通过 rootless Podman 启动指定 `desktop_image` 容器内的纯文本编辑器进行画面接管与文本回读，与直接宿主机控制相互独立。

### 4.8 定时任务调度链路

1. **创建与持久化**：用户在聊天中提出周期/定时需求时，模型调用 `create_botora_schedule`（`internal/tasks/assistant_schedule.go`）-> `store.AddRoutineForTask()` 校验 `schedule`（`once` / `interval` / `daily` / `weekly`）、`kind`（`bot` / `reminder`）和 IANA 时区，计算首次 `next_at` 后原子写入 `routines` 表。对于独立调度请求，`nativeScheduleRequest()` 会阻止将其误路由为普通插话，确保其拥有带工具的完整运行循环。
2. **轮询触发（`internal/tasks/workflows.go:schedule`）**：每秒唤醒执行 `store.FireAvailableRoutines(now, chatEnabled, chatOpenEnabled)`：
   - 释放到期的 `routine_runs.retry_at` 重试任务。
   - 查询满足 `enabled=1 AND next_at<=now` 且上一轮 `last_task` 非活跃的例程（避免重入重叠）。
   - 若为固定文案 `reminder`：`deliverRoutineReminder()` 直接写入一条隐藏用户占位消息与一条 Bot 回复消息，发 `routine_reminder` 事件并将任务置为 `succeeded`（零模型消耗）。
   - 若为 `bot` 执行型例程：`enqueueRoutine()` 计算下一次 `next_at`（`once` 则禁用）并通过 `submitTx()` 入队新任务，发送 `routine_triggered` 事件；若执行时遇到模型瞬时故障，`Service.retryRoutine()` 设置延迟重试时间 `retry_at`。

### 4.9 数据持久化链路

1. **SQLite 主库与自动迁移（`internal/store/schema.go` & `schema.sql`）**：
   - 数据库固定位于 `<data_dir>/botora.sqlite`（启用 `PRAGMA journal_mode=WAL`）。
   - `initDB()` 检查 `PRAGMA user_version`：新库直接执行嵌入的 `schema.sql + routineSchema` 并设为 `schemaVersion = 31`；旧库（`v1`~`v30`）先用独立只读快照连接生成迁移前备份（`createMigrationBackup`），再在单一 `immediate` 事务中逐版本执行 `legacyMigrations`、`legacyMigrationColumns` 及加密库迁移 `migrateVault`，最后执行 `PRAGMA quick_check` 与 `PRAGMA foreign_key_check` 校验一致性，失败全量回滚。
   - **重要实现细节**：数据库中 `tasks.kind` 列实际只允许 `'fixture','preview','public','chat','chat_browse'` 5 个值；读取任务时由 `internal/store/tasks.go:columns` 常量里的 SQL `CASE WHEN EXISTS(...)` 动态派生出 `profile`、`patch`、`lesson`、`desktop` 逻辑类型。
2. **敏感配置加密（`internal/appsecret` & `internal/appsettings`）**：
   - 管理员设置的模型 API Key、MCP `Env`/`Headers`、X/GitHub Token 经 `appsettings.Vault` 序列化并使用 `<data_dir>/.application-key` 做 AES-GCM 加密后写入 `settings` 表（`application_settings` 键）。
   - 站点密码库（`website_logins` 表）与个人密码库（`personal_vault_entries` 表）同样按行关联 AAD（如 `botora/website-login/v2`）加密存储；前端查询时仅返回 `has_key` / 掩码。
3. **文件与资料目录布局（`<data_dir>`）**：
   - `bots/<bot_id>/workspace/`：Bot 专属文件工作区（`internal/workspace` 通过 `os.Root` 严格锚定并拒绝符号链接与隐藏敏感文件）。
   - `bots/<bot_id>/browser-workspace/` & `browser-downloads/`：持久化 Chromium 用户资料目录与浏览器下载目录。
   - `skills/<skill_id>/SKILL.md`：Skill 技能文件目录。
   - `logs/`：系统运行日志目录（`internal/systemlog`）。

---

## 5. 常见功能修改定位速查

| 修改场景 | 后端重点文件与函数 | 前端重点文件与组件 |
| --- | --- | --- |
| **新增或调整 HTTP API** | `internal/httpapi/server.go` (`newAPI`)、对应域 handler、关联 `internal/store/*` | `web/src/api/*.ts`、`web/src/types/*.ts` |
| **修改提示词模板、聊天上下文或插话逻辑** | `internal/agent/prompts.go` (`systemInstruction`, `formatRuntimeContext`) & `internal/agent/prompts/*.md`、`internal/agent/chat.go` (`Conversation.messages`, `messagesWithRuntime`)、`internal/tasks/chat.go` (`chat`, `chatContext`, `groupChatContext`)、`internal/tasks/interjection.go` | `web/src/components/chat/ChatPanel.vue`、`web/src/composables/useEventSync.ts` |
| **修改群聊轮次、@点名或讨论模式** | `internal/store/groups.go` (`SubmitGroupMessageWithMedia`, `AdvanceGroupRun`, `parseMentionsFromText`)、`internal/httpapi/groups.go` | `web/src/components/chat/GroupChatPanel.vue`、`web/src/components/group/GroupInspector.vue`、`GroupFormDialog.vue` |
| **新增或修改 AI 内置工具** | `internal/tasks/assistant_tool.go` (`toolPolicies`, `newGatedTool`, `newGatedMapTool`)、`internal/tasks/assistant.go` (`tools`)、`internal/tasks/assistant_resume.go`、`internal/tasks/untrusted_guard.go` | 若产生新产物或进度类型：更新 `web/src/types/task.ts`、`BotTurnBody.vue` 或 `TaskDetail.vue` |
| **修改大模型协议、超时、重试或上下文裁剪** | `internal/provider/{client,wrapper,resilient,compact,responses,chat_completions,anthropic,gemini}.go`、`internal/httpapi/settings.go` (`configuredModel`) | `web/src/components/settings/ApplicationSettings.vue`、`web/src/utils/settings.ts` |
| **修改 Bot 外观选项或动态头像** | `internal/store/bot_ui.go` (`BotAppearance.Valid`, `validBot*` 白名单)、`internal/tasks/bot_factory.go` (`updateBotToolInput`) | `web/src/constants/appearance.ts`、`web/src/types/appearance.ts`、`web/src/utils/avatarSvg.ts`、`web/src/components/bot/AppearanceEditor.vue` |
| **修改浏览器工作区操作、验证码识别或人工接管** | `internal/tasks/assistant_workspace.go`、`internal/tasks/workspace_verification.go`、`internal/tasks/control.go`、`internal/browser/{profile,workspace,browser,screencast}.go` | `web/src/composables/useBrowserControl.ts`、`web/src/components/workspace/{RemoteViewer,ScreenPreview}.vue` |
| **修改宿主机权限级别、安全路径拦截或桌面流** | `internal/tasks/host.go`、`internal/tasks/host_desktop.go`、`internal/host/{file_ops,files,exec,screencast,desktop_video*}.go`、`internal/httpapi/desktop_rtc.go` | `web/src/composables/useBrowserControl.ts`、`web/src/components/workspace/RemoteViewer.vue`、`web/src/components/bot/BotFormDialog.vue` |
| **修改定时任务调度逻辑或周期类型** | `internal/store/workflows.go` (`Routine.nextAfter`, `normalize`)、`internal/store/routine_dispatch.go` (`FireAvailableRoutines`)、`internal/tasks/assistant_schedule.go` | `web/src/components/bot/BotRoutines.vue`、`web/src/components/global/GlobalRoutinesView.vue`、`web/src/utils/routines.ts` |
| **修改 SQLite 表结构或迁移逻辑** | `internal/store/schema.sql`、`internal/store/schema.go` (`schemaVersion`, `upgradeSchema`)、新增独立升级步骤（勿改历史 `legacyMigrations` 语义） | 更新对应 `web/src/types/*.ts` 接口字段 |
| **修改前端界面图标、弹窗或响应式样式** | 一般无需改后端（仅修改 `web/src/` 后需运行 `vite build` 刷新 `internal/httpapi/ui/dist`） | `web/src/components/common/Icon.vue`、`web/src/assets/icons/*.svg`、`web/src/styles/*.css` |

---

## 6. 复杂度、坏味道与历史遗留位置标注

以下位置在代码审查与后续重构中需要格外留意：

### 6.1 高复杂度与职责过重（超大文件）

1. **前端巨型核心文件**：
   - `web/src/App.vue`（2,187 行，已拆出 `useModelCatalog`、`useSystemUpdate`、`useMessageSubmissions`）：仍同时承载视图切换、会话登录态、弹窗生命周期与事件协调，仍属于较大型编排组件。
   - `web/src/components/settings/ApplicationSettings.vue`（1,624 行）：将供应商编辑子页面、表单脏检查、默认/备用模型选择、系统管理开关及多子 Tab 协调全部耦合在一个文件中。
   - `web/src/composables/useBrowserControl.ts`（1,303 行）：把 WebSocket 状态机、WebRTC SDP/ICE 协商、Canvas 渲染、键盘/IME 批处理、鼠标节流、密码库表单与示教面板状态揉在一起。
   - `web/src/styles/dialogs.css`（3,653 行）与 `web/src/styles/inspector.css`（3,610 行）：缺少组件作用域，大量弹窗与面板样式堆叠在全局文件中，局部修改易产生样式串扰。
2. **后端核心巨石文件**：
   - `internal/store/groups.go`（1,070 行）：混合了群组 CRUD、多轮次推进算法、@提及解析、上下文预算裁剪及群聊消息查询（N+1 查询已改为批量水合，但模块尚未拆分）。
   - `internal/tasks/control.go`（929 行）、`internal/tasks/tasks.go`（916 行）、`internal/tasks/chat.go`（887 行）、`internal/tasks/assistant.go`（732 行）：`Service`、`run` 与 `assistantRun` 结构体字段均接近 30–60 个，兼顾单聊、群聊、旧公开浏览、宿主机控制、MCP、Skill、密码库及自更新暂停协调。
   - `internal/updater/client.go`（874 行）：集中了 GitHub API 请求、镜像替换、Manifest 解析、Ed25519 验签与压缩包解压校验。

### 6.2 重复实现与平行接口

1. **单聊与群聊前端模板仍有近似结构**：`web/src/components/chat/ChatPanel.vue`（857 行）与 `web/src/components/chat/GroupChatPanel.vue`（876 行）已通过 `useChatThread`、`useComposerImages` 与 `ChatArtifactList.vue` 统一了滚动/分页/灯箱/上传状态与附件下载渲染，但消息气泡列表、快捷操作栏与输入表单外框仍在各自模板中独立维护。
2. **非主力工具链保留平行包装**：主力内置工具（键值对参数 `newGatedMapTool`、强类型 `newGatedTool` 与交互卡片 `userInputTool`）已统一收口至 `assistant_tool.go:invokeGated` 与 `toolPolicies`，但跨 Bot 只读咨询工具集（`internal/tasks/bot_collab.go:consultToolsForBot`）与需在外部调用期间释放 `r.gate` 的 MCP 包装（`internal/tasks/mcp_skill.go:guardedMCPTool`）仍各自保留独立的工具参数解析与包装逻辑。
3. **多层签名透传与分散工具函数**：
   - `internal/store/chat.go` 与 `internal/tasks/interjection.go` 均保留了 `SubmitMessage` -> `SubmitMessageWithImages` -> `SubmitMessageWithMedia` 三层递进透传签名。
   - 文本截断辅助函数分散实现：`internal/tasks/host.go` 的 `clipHostText`（已合并 `clipHostNotice` / `clipHostDescription`）与 `internal/agent/chat.go` 的 `clip`。

### 6.3 并发脆弱点与过度防御特征

1. **双锁序 + 三重状态防线**：`internal/tasks` 内部同时存在 `r.gate`（工具/接管串行闸门）、`s.mu`（Service 全局状态锁）、`r.gen`（内存执行代次）以及 `store` 层的 `version` 乐观锁与 `assistant_checkpoints` 动作指纹。源码明确约定**必须严格先拿 `r.gate.Lock()` 再拿 `s.mu.Lock()`**，一旦调反就会引发死锁。
2. **多处重复校验**：表单与请求参数经常在 前端组件 -> `httpapi` 解码层 -> `tasks`/`appsettings`/`provider`/`store` 业务层 分别做 3–4 轮重复的长度、空字节与范围检查。

### 6.4 历史遗留与半退场代码位置

1. **已下线但保留入口/分支的任务类型**：
   - `KindPreview` 与 `KindPublic`：在 `internal/tasks/tasks.go:play` 中直接以固定错误 `"旧站点预览已移除；历史记录保留，请从聊天发送公开网址"` 失败，无任何正常执行流。
   - `KindFixture`（内置测试页）：仅保留在 `POST /api/bots/{bot}/tasks`（`httpapi/workspace.go:submit`）、`internal/agent/demo.go`（`fake` 模型与 `RunLiveFixture`）及 `internal/fixture/site.html`，前端 UI 已不再发起该类任务。
2. **后端有写接口、前端已无触发入口的老工作流**：
   - `POST /api/bots/{bot}/patches`（`httpapi/workflows.go:patchTask` -> `tasks/patch.go`）
   - `POST /api/bots/{bot}/desktop`（`httpapi/desktop.go:desktopTask` -> `tasks/desktop.go` -> `internal/desktop`）
   - `POST /api/bots/{bot}/browser-profile`（`httpapi/workflows.go:profile` -> `tasks/profile.go`，仅保留 `/workspace/login`）
   - `POST /api/bots/{bot}/lessons`（`httpapi/teaching.go:startLesson`）、`POST /api/bots/{bot}/workspace/authorize-login-read` 以及 X 发布写操作（`POST /api/tasks/{id}/publications`、`PATCH /api/publications/{id}`、`approve`/`verify`）
   - 前端 `web/src/` 中已无上述创建/发布操作入口，仅保留了历史结果的只读查看、下载或回放组件（如 `ChatPanel.vue` / `TaskDetail.vue` 中的 `/patch` 与 `/note` 下载链接、`TaskTools.vue` 仍每 2.5s 轮询 `listTaskPublications` 展示历史发布记录、`LessonReplay.vue` 保留示教试跑与 `BotPreferences.vue` 列出已保存示教 `listBotLessons`）。
3. **新旧两套浏览器体系并存**：
   - `internal/tasks/public.go` (`browse()`) 与 `internal/agent/public.go` (`RunPublicConversation`) 仅服务于未启用 `WorkspaceProfiles` 时的老匿名公开浏览与示教流程；现代对话默认全程运行在 `tasks/chat.go` -> `assistant_workspace.go` 的持久工作区浏览器内。
4. **Schema 历史包袱与构造器残留**：
   - `internal/store/schema.sql` 中 `tasks.kind` 的 `CHECK` 约束仍只包含 5 个早期类型，而 `profile`、`patch`、`lesson`、`desktop` 类型依赖 `internal/store/tasks.go:columns` 的 SQL `CASE WHEN EXISTS(...)` 联合推断。
   - `internal/store/legacy_migrations.go`（354 行）及 `schema.go:restoreLegacyWorkspaceBots` 专门用于向上兼容 v1–v30 历史库（包括自动补全早期的 `b1`–`b3` 目录及单 Bot 密码库向共享密码库迁移）。
   - `internal/httpapi/server.go` 中的 `New()` 与 `NewWithHook()` 仅用于 `tests/e2e` 历史测试构造，生产入口统一走 `NewApplication()`。
   - 仓库根目录存在一个 0 字节残留文件 `alsa-lib-1.2.12-r0.apk`。

---

## 7. 由浅入深的源码阅读顺序

建议按以下 **5 个阶段** 循序渐进阅读，避免一上来陷入 `tasks` 或 `App.vue` 的细节沼泽：

### 第一阶段：建立全景与静态模型（约 1 小时）
1. `Makefile` 与 `deploy/botora.source-dev.example.json`：理解前后端联调、构建与嵌入式产物路径。
2. `internal/config/config.go` 与 `internal/store/schema.sql`：先看配置边界与 30+ 张核心表结构（重点看 `bots`、`tasks`、`task_events`、`chat_messages`、`chat_groups`、`group_runs`、`routines`、`assistant_checkpoints`）。
3. `internal/store/store.go` 与 `internal/store/tasks.go`（前 370 行）：掌握 `Open()`、WAL 模式、`Signal` 唤醒机制、`columns` 逻辑类型拼接以及 `ClaimNext` / `Transition` 乐观锁状态机。

### 第二阶段：理清启动装配与 HTTP/SSE 通信骨架（约 1.5 小时）
4. `cmd/botora/main.go`（重点看 `serveInstance`）：看清所有核心对象是如何创建并注入依赖的。
5. `internal/httpapi/server.go`、`middleware.go`、`auth.go`：了解鉴权 Cookie、Origin/CSRF 检查与静态文件嵌入。
6. `internal/httpapi/chat.go`、`events.go`、`web/src/api/client.ts`、`web/src/composables/useEventSync.ts`：打通“发消息 -> 后端入队 -> SSE 推送 `chat_stream` 与 `task_events` -> 前端增量刷新”的主干闭环。

### 第三阶段：深入任务调度与 Eino 智能体引擎（约 2–3 小时）
7. `internal/tasks/tasks.go`（`New`、`dispatch`、`claimNextAvailable`、`play`、`Cancel`）：掌握“按 Bot 串行、跨 Bot 并行”的调度器和资源准入控制（`internal/tasks/resources.go`）。
8. `internal/tasks/chat.go` 与 `internal/agent/prompts.go`、`prompts/*.md`、`chat.go`、`runner.go`、`editor.go`、`live.go`：看懂提示词是如何按静动分层装入 `Conversation`，以及 `RunAssistantWithProgress` 与 `PlainGenModelInput` 如何驱动 Eino 工具循环。
9. `internal/tasks/assistant.go`、`assistant_tool.go`、`assistant_resume.go`、`untrusted_guard.go`、`user_input.go`：重点理解 `r.gate` + `r.gen` 防过时机制、污点追踪、确认卡片暂停与动作指纹幂等检查点。
10. `internal/provider/{client,wrapper,resilient}.go`：理解四协议适配、Token 用量统计与零输出熔断重试。

### 第四阶段：专攻多 Bot 协作、浏览器接管与宿主机控制（按需深挖）
11. **多 Bot 与定时任务**：`internal/store/groups.go` (`SubmitGroupMessageWithMedia` / `AdvanceGroupRun`) -> `internal/tasks/bot_collab.go` -> `internal/store/routine_dispatch.go` & `internal/tasks/workflows.go`。
12. **浏览器工作区与人机接管**：`internal/browser/{browser,profile,workspace}.go` -> `internal/tasks/{assistant_workspace,control}.go` -> `internal/httpapi/control.go`。
13. **宿主机控制与桌面视频**：`internal/host/{file_ops,screencast,desktop_video}.go` -> `internal/tasks/{host,host_desktop}.go` -> `internal/httpapi/desktop_rtc.go`。

### 第五阶段：贯通前端交互与发布链路
14. `web/src/composables/useBrowserControl.ts` 与 `web/src/components/workspace/RemoteViewer.vue`：对照 `httpapi/control.go` 和 `desktop_rtc.go` 阅读，看清浏览器画布与桌面 H.264 视频流的双向协议。
15. `web/src/components/chat/{ChatPanel,GroupChatPanel,UserInputCard}.vue` 与 `web/src/App.vue`：结合前后端事件流梳理主界面状态管理。
16. `internal/updater/{manager,client,apply}.go` 与 `cmd/botora-tray/main_windows.go`：了解签名自更新与托盘守护机制。
