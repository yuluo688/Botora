# Botora 仓库开发指南

> 本文档面向参与 **Botora**（当前源码基线 `1.0.0-dev`）开发的工程师与 AI 协作助手。

## 项目概览

Botora（`1.0.0-dev`）是一个自托管的多 Bot AI 对话、持久浏览器人工接管与宿主机可控执行工作台：

- **后端**：Go（`1.27.4`）、纯 Go SQLite（`modernc.org/sqlite`，Zero-CGO；Linux/Windows 默认 `CGO_ENABLED=0`，macOS 为使用原生桌面控制需 `CGO_ENABLED=1`）、Eino ADK 智能体运行时、`chromedp` 浏览器自动化、`pion/webrtc/v4` 桌面 H.264 串流、`mark3labs/mcp-go`、`tetratelabs/wazero` 无 WASI 沙箱，以及内嵌前端静态产物（`internal/httpapi/ui/dist`）。
- **前端**：Vue `3.5` + TypeScript `6.0` + Vite `8` + Vitest `5`（位于 `web/`），采用原生手写组件与分层原生 CSS（`web/src/styles/`），不依赖第三方 UI 组件库。

## 统一开发环境

日常本地开发统一使用单一的 **源码开发配置（source-dev）**，数据固定保存在 `./data/ui-dev-preview`：
[.gitignore](.gitignore)
1. **后端服务（`127.0.0.1:8796`）**：
   - 启动命令：`go run ./cmd/botora serve -config deploy/botora.source-dev.example.json`（或重新编译后运行 `bin/botora.exe serve -config deploy/botora.source-dev.example.json`）
   - 配置文件：[deploy/botora.source-dev.example.json](deploy/botora.source-dev.example.json)
   - 数据目录：`./data/ui-dev-preview`
2. **前端开发服务器（`http://localhost:5173`）**：
   - Windows PowerShell：`npm.cmd --prefix web run dev`（首次安装依赖先执行 `npm.cmd --prefix web ci`）
   - Linux / Make：`make dev-web`
   - 浏览器打开 `http://localhost:5173`（**必须**使用 `localhost`，不要改成 `127.0.0.1`，以匹配 [web/vite.config.ts](web/vite.config.ts) 中的代理与 Origin 校验规则）。

日常开发期间不要同时运行占用 `8792`、`8794` 端口的额外预览实例，以免产生多套 SQLite 数据目录混淆。

## 仓库目录结构

- `cmd/botora/`：主 CLI 入口（支持 `serve`、`doctor`、`backup`、`workspace-check`、`update`、`update-helper`、`version`）。
- `cmd/botora-tray/`：Windows 系统托盘守护与标准输入输出 JSON 管道通信（`main_windows.go`）。
- `cmd/rainprobe/`：模型 Responses 接口诊断探测工具。
- `cmd/ui-acceptance/`：本地隔离视觉验收服务（`127.0.0.1:8798`），用于在不触碰真实开发数据的前提下做自动化截图检查。
- `internal/`：
  - `httpapi/`：HTTP/SSE/WebSocket/WebRTC 路由、会话 / 认证 / CSRF / Origin 校验，以及嵌入托管的 Vue 构建产物（`ui/dist`）。
  - `store/`：SQLite 单库 WAL 持久化、`v2` 基线 Schema（[schema.sql](internal/store/schema.sql)、[schema.go](internal/store/schema.go)）及 [bot_ui.go](internal/store/bot_ui.go) 外观参数白名单校验。
  - `tasks/`、`agent/`、`provider/`：按 Bot 串行 / 跨 Bot 自适应并行的任务调度器、工具策略门控、`r.gate`/`r.gen` 接管租约、Eino 工具循环（[runner.go](internal/agent/runner.go)、`prompts/*.md` 5 份模板），以及 OpenAI Responses / Chat Completions / Anthropic / Gemini 协议适配。
  - `browser/`、`host/`、`workspace/`、`sites/`：按 `bot_id` 隔离的持久化 Chromium 工作区、CONNECT 出口代理（[egress.go](internal/browser/egress.go)）、Screencast 串流、宿主机文件/命令/桌面采集与键鼠控制、基于 `os.Root` 与 `wazero` 的工作区文件管理及公开站点规则。
  - `memory/`、`rules/`、`evolution/`、`extensions/`、`hooks/`、`bus/`、`tools/`：结构化记忆提取与衰减、事件规则引擎、技能进化评估、扩展注册表、生命周期 Hook、内部事件总线与 BM25 工具检索。
  - `appsettings/`、`appsecret/`、`skill/`、`mcp/`、`updater/`、`platform/`、`config/`、`systemlog/`、`launcher/`、`buildinfo/`、`botid/`、`teststore/`：加密设置与密码库、Skill 管理、MCP 客户端、Ed25519 自更新与跨平台基础设施抽象。
- `web/src/`：
  - `api/`、`composables/`、`types/`、`utils/`、`constants/`：强类型 API 客户端、状态与浏览器/桌面接管组合式函数、Markdown/格式工具及头像 SVG 渲染引擎。
  - `components/`：`auth/`、`bot/`、`chat/`、`common/`、`global/`、`group/`、`layout/`、`settings/`、`task/`、`workspace/`。
  - `styles/`：在 [web/src/main.ts](web/src/main.ts) 中按严格顺序加载：`tokens.css` → `base.css` → `layout.css` → `chat.css` → `inspector.css` → `dialogs.css` → `avatar-motion.css` → `responsive.css`。
- `deploy/`：部署模板（`botora.example.json`、`Caddyfile.example`、`botora.service.example`、Windows Inno Setup 安装脚本 `deploy/windows/`）与发版打包脚本（[deploy/package-release.py](deploy/package-release.py)）。注意 `deploy/botora.*.example.json` 均为配置模板；运行时的 `data/` 与 `bin/` 目录已列入 `.gitignore`。
- `tests/`：`tests/e2e` 与 `tests/live` 端到端及联调测试。
- `docs/`：[docs/CODE_GUIDE.md](docs/CODE_GUIDE.md) 源码架构导航。

## 常用构建与验证命令

- **前端校验与构建**（产物输出至 `internal/httpapi/ui/dist`）：
  - Windows PowerShell 下建议进入 `web/` 目录执行：
    `.\node_modules\.bin\vue-tsc.cmd --noEmit; .\node_modules\.bin\vitest.cmd run; .\node_modules\.bin\vite.cmd build`
  - 或通过 Makefile / npm 执行（若 `--prefix` 下 Vitest 配置查找异常，请切入 `web/` 目录运行）：
    `make typecheck && make web-test && make build-web`
- **Go 单元测试与静态检查**：
  - `go test ./...`
  - `go vet ./...`
- **浏览器 E2E 回归测试**：
  - `BOTORA_E2E=1 BOTORA_LOGIN_E2E=1 go test -p 1 ./internal/browser ./tests/e2e -v -count=1`
- **原生二进制发布构建**（构建 Go 前需先构建前端，确保嵌入式 `ui/dist` 为最新）：
  - Windows：
    `go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora`
    `go build -trimpath -ldflags="-s -w" -o bin/rainprobe.exe ./cmd/rainprobe`
    `go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/botora-tray.exe ./cmd/botora-tray`
  - Linux / macOS：`make build`（或 `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/botora ./cmd/botora`，macOS 需 `CGO_ENABLED=1`）

## 核心工程约定

1. **Bot 外观前后端契约一致**：
   - V2 头像系统支持 18 种粘土色、12 种多角度 3D 造型、2 种材质风格（`flat` / `volume`）以及 16 种眼神表情（详见 [web/src/constants/appearance.ts](web/src/constants/appearance.ts)、[web/src/types/appearance.ts](web/src/types/appearance.ts)、[web/src/utils/avatarSvg.ts](web/src/utils/avatarSvg.ts)）。
   - 每当调整前端的颜色、造型、风格或眼神选项时，必须同步更新 [internal/store/bot_ui.go](internal/store/bot_ui.go) 中 `BotAppearance.Valid()` 的校验白名单。
   - 保持 SVG `<defs>` 按实例唯一 ID（`${id}`、`${id}-clip`）及 `data-part` 结构钩子（`shadow`、`body`、`surface`、`gaze`、`expression`、`eyes`、`pupils`），以免破坏 `avatar-motion.css` 动效与单元测试。
2. **图标与 UI 设计稿还原**：
   - [web/src/components/common/Icon.vue](web/src/components/common/Icon.vue)、[web/src/components/common/iconAssets.ts](web/src/components/common/iconAssets.ts) 与 [web/src/types/menu.ts](web/src/types/menu.ts) 中的界面图标应保持与 Figma 设计稿导出的 SVG 矢量路径一致，避免使用手绘近似路径或裸 Unicode 字符（`×`、`←`、`→`、`↻`）。
3. **安全与数据隔离**：
   - 严禁提交 `data/`、`bin/`、真实 API Key、密码或 `.application-key`。
   - 变更型接口须保持严格的 `Origin` 与 `X-CSRF-Token` 校验，不得绕过本地初始化或登录认证流程。
4. **界面文案语言**：
   - 除技术标识符或协议字段外，所有用户可见文案、错误提示与 UI 标签均使用简体中文。

## 通用开发规范

1. **代码风格与格式（遵循 [.editorconfig](.editorconfig)）**：
   - 所有文本文件默认使用 UTF-8、LF 换行、保留文件末尾空行并清理行尾空白（仅 `.cmd` / `.bat` 使用 CRLF）。
   - Go 代码与 `Makefile` 使用 Tab 缩进并保持 `gofmt` 一致；前端 `.ts` / `.vue` / `.css` / `.json` / `.yml` 使用 2 空格缩进。
   - 优先复用现有组件、工具函数与样式变量（`web/src/styles/tokens.css`），避免重复实现相似逻辑或写死分散的颜色与尺寸值。
2. **前后端契约与数据库版本**：
   - 新增或修改 API 字段、配置项或枚举值时，须同步更新 Go 结构体 / 校验逻辑、`web/src/types/` 类型声明与对应单元测试。
   - SQLite 采用单库 WAL 模式，当前基线版本为 `schemaVersion = 2`（[internal/store/schema.go](internal/store/schema.go)）。新库直接初始化为当前 schema；版本不符合当前基线时直接拒绝启动，不在项目正式上线前保留历史迭代迁移、废弃表/列或新旧字段兼容分支。
   - 不得随意修改或绕过 `.gitignore` 规则。
3. **浏览器与并发边界**：
   - 任务执行保持“按 Bot 串行排队、跨 Bot 并行”、持久浏览器配置目录按 `bot_id` 隔离的约束；`internal/tasks` 须严格保持锁序 `r.gate.Lock()` → `s.mu.Lock()`，严禁反向加锁导致死锁。
   - 不得绕过登录认证、站内验证或系统权限边界；诊断或视觉回归统一复用 `./data/ui-dev-preview` 或临时隔离的 `cmd/ui-acceptance`，不额外散落临时数据库或未跟踪测试残留。
4. **最小改动、开发验证与提交推送**：
   - 修改聚焦当前需求，避免连带修改无关模块，亦不得删除既有的合理注释、文档或 `deploy/*.example*` 模板。
   - 用户明确要求提交或推送时，直接执行所要求的 Git 操作。即使同一请求包含代码修改，也只在用户明确要求时执行本地测试、构建、类型检查、静态检查、界面验收等验证。
   - 其他开发任务中，后端改动后至少通过 `go test ./...` 与 `go vet ./...`。前端改动后通过 `vue-tsc`、`vitest` 与 `vite build`（保证 `internal/httpapi/ui/dist` 同步更新）。涉及 UI 样式调整时，须在桌面端与移动端视口下核查实际渲染无遮挡、无横向溢出。
5. **代码设计与错误处理**：
   - 遵循 KISS、YAGNI 和 Fail Fast 原则，禁止过度工程化和过度防御式编程。
   - 禁止添加没有明确需求或实际场景依据的 fallback、兼容层、备用执行路径和重复校验。
   - 禁止通过空 catch、默认返回值或静默降级掩盖真实错误。
   - 不为假想的边界条件增加额外代码。
   - 信任已经由类型系统、框架或上游明确保证的数据约束。
   - 禁止擅自添加业务限制、执行次数限制、超时限制和重复权限检查。
   - 重构时应删除已废弃的逻辑，禁止保留新旧两套实现。
   - 优先采用直接、简洁、确定性的实现，避免无意义的抽象和封装。
   - 保留必要的安全边界、外部输入校验及真实异常处理。
   - 遇到不可恢复的异常应明确暴露错误。禁止无依据的自动修复或降级。
   - 每一段新增代码都必须具有明确的实际用途。
   - 以正确性、可维护性、执行效率和代码简洁性为优先目标，避免为表面上的健壮性增加代码。

## 常见误操作防范与协作约束

1. **严禁额外启动未规划的预览实例或新建数据库目录**：
   - 禁止额外启动占用 `8792`、`8794` 端口的实例或新建 `./data/*` 目录，禁止擅自删除、重置 `./data/ui-dev-preview`（除非用户明确要求）；调用 `cmd/ui-acceptance`（`8798`）验收后，须清理其临时数据与后台进程（包括可能残留的 `botora.next.exe` 等旧进程）。
2. **禁止跳过前后端同步构建与服务重启**：
   - 修改 Go 后端源码后须重启占用 `8796` 端口的 `botora.exe` 进程；修改 `web/src/` 后若验证原生二进制或 Go 回归测试，须重新执行 `vite build` 更新嵌入式 `internal/httpapi/ui/dist`，避免基于旧版构建产物得出失效结论。
   - 在 Windows PowerShell 中切勿使用无过滤的 `Get-ChildItem -Path web -Recurse` 扫描（会递归进入 `web/node_modules` 导致终端阻塞）；应切入 `web/` 运行 `vue-tsc` / `vitest` / `vite`，且开发访问地址固定使用 `http://localhost:5173` 而非 `127.0.0.1`。
3. **禁止只改单端或破坏 SVG/CSS 契约**：
   - 外观选项改动必须同时覆盖前端常量/类型与 `internal/store/bot_ui.go` 白名单；避免将多选、滑块或按钮状态写成在同一事件周期内互相覆盖的值。
   - `web/src/utils/avatarSvg.ts` 禁止使用固定写死的 `<defs>` ID（同页渲染多个头像时会导致渐变 ID 冲突），禁止移除 `data-part` 结构钩子。
   - 禁止手绘近似图标或插入裸 Unicode 字符（`×`、`←`、`→`、`↻`），`Icon.vue` 中的镂空背景图标（如 `settings`）须跟随 `--icon-bg`，并检查弹窗打开时 `<dialog>` 初始焦点不会将显眼的聚焦框留在关闭按钮上。
4. **禁止绕过安全边界或采用无依据的临时规避手段**：
   - 禁止关闭浏览器沙箱（`--no-sandbox`）、绕过本地登录/初始化校验、弱化 `Origin` / `X-CSRF-Token` 检查，亦禁止将临时测试文件、截图、`.application-key`、密码或密钥写入源码目录。
5. **严禁未经核实臆测代码、擅自删除无关内容或虚报验证结果**：
   - 不得在未阅读目标文件的前提下凭猜测修改代码，或虚构仓库中不存在的命令与工具；严禁擅自重排无关文件、删除既有注释或移除 `deploy/*.example*` 模板；所有关于测试通过、构建成功或页面渲染正常的结论，必须在完成最终修改并实际执行验证、核查输出或截图后方可写出。
