<div align="center">

<img src="web/src/assets/botora-logo.png" width="96" alt="Botora Logo" />

<h1>Botora</h1>

<p><strong>自托管的多 Bot AI 协作、持久浏览器人工接管与宿主机可控执行工作台</strong></p>

<p>
  <img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.4" />
  <img src="https://img.shields.io/badge/Vue-3.5%20%7C%20TS%206-4FC08D?style=flat-square&logo=vue.js&logoColor=white" alt="Vue 3.5 | TypeScript 6" />
  <img src="https://img.shields.io/badge/SQLite-Zero--CGO-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite Zero-CGO" />
  <img src="https://img.shields.io/badge/Platform-Windows%20%7C%20Linux-475569?style=flat-square" alt="Windows | Linux" />
</p>

<p>
  <a href="#核心特性">核心特性</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#部署与反向代理">生产部署</a> ·
  <a href="#技术架构">技术架构</a> ·
  <a href="#cli-与数据维护">CLI 与维护</a> ·
  <a href="#安全模型">安全模型</a> ·
  <a href="#开发指南">开发指南</a> ·
  <a href="CHANGELOG.md">变更记录</a>
</p>

</div>

Botora 是一款开箱即用的自托管 AI 工作台。后端采用 **Go + 纯 Go SQLite + Eino** 智能体运行时，前端基于 **Vue 3 + TypeScript** 原生构建并内嵌至单个二进制文件中，无需额外数据库或组件库依赖，即可在桌面端与移动端浏览器提供多 Bot 对话、多 Bot 群聊、实时浏览器接管、宿主机安全操控、文件工作区及自动化定时例程。

---

## 核心特性

### 多 Bot 工作台与 V2 个性化形象

- **独立隔离，并行调度**：新实例从 1 个通用助手开始，每个 Bot 拥有独立的对话历史、待办队列、工作区目录与 Chromium 资料；按 Bot 串行排队、跨 Bot 并行执行。
- **V2 粘土风形象系统**：支持 **18 种粘土色 × 12 种 3D 造型 × 2 种材质风格（极简实色 / 钛丝微光）× 16 种眼神表情**，内置工作状态动效、置顶排序与归档恢复（移除 Bot 时保留历史与文件并暂停例程，可随时从侧栏恢复）。
- **记忆管理与智能编排**：近期对话原文直达模型，超出预算自动整理摘要并支持检索历史原文；每 Bot 支持独立维护或清空「长期偏好」（≤ 1200 字符），删除消息会从后续上下文与摘要中排除。支持在对话中让 Bot 直接创建、调整或移除其他 Bot 与群聊。

### 多协议模型路由与用量统计

- **四大原生协议**：在「应用设置 → 模型配置」支持配置多组服务商，原生适配 **OpenAI Responses**、**OpenAI Chat Completions**、**Anthropic Messages**（`/v1/messages`）与 **Google Gemini**（`generateContent`）。
- **灵活的模型与推理控制**：支持模型在线探测、上下文窗口配置、思考档位设置（`reasoning.effort` / `reasoning_effort` / Anthropic thinking）、全局默认模型、**按 Bot 独立覆写模型**及对话内快捷切换。
- **Token 用量看板**：内置全局「Token 用量」统计（今日 / 近 7 天 / 近 30 天 / 全部，按 Bot 或服务商模型聚合）以及单次任务明细。

### 多 Bot 群聊与协作

- **群聊协作（2–16 名成员）**：支持「自由讨论（`discuss`）」与「`@` 点名（`mention`）」两种协作模式，可设置最大轮次并随时暂停、继续或主动结束讨论。
- **单聊跨 Bot 协作**：单聊中可通过只读咨询（`ask_other_bot`）向其他 Bot 请教，或通过任务委派（`delegate_to_bot`）派发排队子任务并汇总结果。

### 持久浏览器工作区与人工接管

- **持久会话状态**：每 Bot 拥有独立 Chromium 资料目录（`bots/<Bot ID>/browser-workspace`），Cookie 与 `localStorage` 跨任务与重启持久保留；支持多标签页管理及受控根地址恢复候选。
- **完整页面操作与交付**：支持控件点击与坐标交互、JS 求值、视觉识图、**1440 × 810 桌面横屏视口截图**与整页滚动截图，以及将浏览器下载文件（≤ 8 MiB）附带回原对话。
- **CDP 实时人工接管**：在右侧「画面」栏即可接管当前同一浏览器页面，支持铺满窗口、**保留人工控制返回聊天**、本地保存当前画面截图，以及不落库的账号密码安全输入卡片。
- **检查点断点恢复**：支持各类网页验证的自动优先检查，并在需要人工介入或补充信息时保存检查点，恢复或重启后继续执行。

### 宿主机控制与分级审批

- **三级权限策略**：每个 Bot 可独立配置 **标准控制**（`standard`，默认）、**完整自由控制**（`full`）或 **关闭**（`off`）。
- **系统与桌面操控**：涵盖宿主机状态查看、文件检索与读写编辑、PowerShell / `sh` 命令执行（最长 300 秒）与后台进程管理，以及桌面截图、键鼠、窗口管理、剪贴板、应用启动与远程桌面接管。
- **风险分级交互确认**：标准模式下，高危命令、系统/凭据/`Botora` 数据目录写入、桌面 GUI、进程终止以及受网页/外部 MCP 内容污染后的命令，均弹出含详细预览的交互确认卡片（支持「允许这一次」与非极危类别「本任务内同类放行」）。

### 扩展生态、定时任务、文件与密码库

| 能力 | 说明 |
| --- | --- |
| **MCP 与 Skill 扩展** | 支持接入 `Streamable HTTP`、`SSE` 与 `Stdio` 类型的 MCP 服务（Stdio 需宿主机控制与对应运行时）；支持对话创建或从工作区、附件及公开 HTTPS（含 GitHub）导入 `SKILL.md`，支持按 Bot 独立绑定。 |
| **定时任务（Routines）** | 支持 **一次性（`once`）**、**固定间隔（`interval`）**、**每日（`daily`）** 与 **每周（`weekly`）** 触发，覆盖普通 Bot 任务与提醒（`reminder`），可在 Bot 面板与全局「定时任务」视图统一启停管理。 |
| **文件工作区与全局视图** | 每 Bot 独立 `workspace/`（单文件 ≤ 8 MiB，支持 ≤ 32 KiB `.txt`/`.md` 带冲突检测的在线编辑与副本保存）；全局「文件」视图支持按 Bot 与类型筛选、瀑布流/列表切换与图片灯箱。 |
| **多媒体附件收发** | 聊天支持输入最多 **4 张图片**（PNG/JPEG/WebP，单张 ≤ 4 MiB）与 **8 个文件**（单文件 ≤ 8 MiB）；Bot 回复可附带生成文本（≤ 32 KiB）、浏览器下载或工作区文件（每轮最多 4 个、合计 ≤ 8 MiB）。 |
| **本地加密密码库** | 「应用设置 → 密码库」支持管理**网站登录凭据**（同源 POST 表单自动代填，不向模型暴露密码明文）与自定义**个人资料**字段，由本地 `.application-key` 与 SQLite 加密保存。 |

---

## 快速开始

### 运行前置条件

- 运行环境需安装支持沙箱的 **Chrome、Edge 或 Chromium**。
- **必须以普通用户身份运行**（Botora 不会以 `--no-sandbox` 禁用浏览器沙箱；Ubuntu 24.04 如遇启动问题，请确认系统 user namespace / AppArmor 支持）。

### 方式一：从源码构建并运行

需要 **Go 1.27.4** 与 **Node.js 24.6.0+**。克隆仓库后构建内嵌前端的单一二进制并启动：

```sh
git clone https://github.com/yuluo688/Botora.git
cd Botora
make build
cp deploy/botora.example.json config.json
./bin/botora serve -config config.json
```

默认配置监听 `http://127.0.0.1:8787`；Windows PowerShell 下构建命令见 [开发指南](#开发指南)。

### 方式二：运行发行包

**Windows 安装版**使用 `botora-setup.exe`。安装后可从开始菜单打开 Botora，服务会在后台运行。点击系统托盘的 Botora 图标可打开网页，右键菜单可以退出服务。卸载入口位于 Windows「设置 → 应用 → 已安装的应用」，默认保留 `%LOCALAPPDATA%\Botora` 中的本地数据。

使用便携版时，将对应平台的 ZIP 解压至本地目录后启动：

- **Windows**：双击解压根目录的 `start-v1-dev.cmd`（源码位于 [deploy/start-v1-dev.cmd](deploy/start-v1-dev.cmd)），或执行：
  ```powershell
  .\botora.exe serve -open -config deploy\botora.v1-dev.example.json
  ```
- **Linux**：
  ```sh
  ./botora serve -config deploy/botora.v1-dev.example.json
  ```

> [!TIP]
> 若需在同一台主机并排运行多个互不干扰的实例，请为每个实例指定独立的监听端口与 `data_dir`（例如使用 [deploy/botora.local-trial.example.json](deploy/botora.local-trial.example.json) 监听 `127.0.0.1:8794` 并保存数据至 `./data/local-trial`），切勿让多个实例共享同一 SQLite 文件。

### 首次初始化（3 步完成）

1. **设置管理员密码**：首次访问网页时在欢迎页创建管理员密码（至少 8 字符）；若部署于 HTTPS 域名之后，请使用服务端启动日志输出的一次性 `#setup=` 链接完成设置。后续可在「应用设置 → 管理员密码」修改并自动撤销旧会话。
2. **配置模型服务商**：打开「应用设置 → 模型配置」，选择协议并填写服务端点与 API Key（填写 `/v1` 等基础路径时会自动补全协议路径，点击「测试连接」可拉取模型列表）。外部模型端点须使用 **HTTPS**，仅本机回环地址允许 HTTP。
3. **开始协作**：选择默认通用助手直接对话，或创建专属 Bot 与群聊，按需配置外观、模型、MCP、Skill、宿主机权限与定时任务。

---

## 部署与反向代理

Botora 默认仅允许监听回环地址（如 `127.0.0.1`），适合本机使用或配合反向代理进行 HTTPS 公网/内网部署：

1. **HTTPS 反向代理**：使用 Caddy（参考 [deploy/Caddyfile.example](deploy/Caddyfile.example)）或 Nginx 等将外部 HTTPS 与 WebSocket 流量转发至本机监听端口。
2. **配置一致的外部源**：在配置文件中将 `public_origin` 设为实际的 HTTPS 访问地址（如 `https://botora.example.com`，参考 [deploy/botora.mobile-trial.example.json](deploy/botora.mobile-trial.example.json)），以确保 `Origin` 与浏览器安全校验正常通过。
3. **Linux 系统服务托管**：参考 [deploy/botora.service.example](deploy/botora.service.example) 创建专用非 `root` 系统用户（`User=botora`）并以 `UMask=0077` 保护数据目录权限。

<details>
<summary>查看完整配置模板清单与可选扩展配置项（deploy/）</summary>

| 模板文件 | 说明 |
| --- | --- |
| [botora.example.json](deploy/botora.example.json) | 通用基础配置（监听 `127.0.0.1:8787`，使用系统默认数据目录） |
| [botora.v1-dev.example.json](deploy/botora.v1-dev.example.json) | 默认开箱配置（监听 `127.0.0.1:8792`，数据目录 `./data/v1-dev`） |
| [botora.local-trial.example.json](deploy/botora.local-trial.example.json) | 独立并行实例配置（监听 `127.0.0.1:8794`，数据目录 `./data/local-trial`） |
| [botora.mobile-trial.example.json](deploy/botora.mobile-trial.example.json) | 配合 HTTPS 反向代理的远程访问配置模板 |
| [botora.source-dev.example.json](deploy/botora.source-dev.example.json) | 源码联调后端配置（监听 `127.0.0.1:8796`，数据目录 `./data/ui-dev-preview`） |
| [botora.preview.example.json](deploy/botora.preview.example.json) | 兼容预览实例配置（监听 `127.0.0.1:8791`） |
| [botora.service.example](deploy/botora.service.example) | Linux systemd 服务单元模板 |
| [Caddyfile.example](deploy/Caddyfile.example) | Caddy HTTPS 反向代理配置模板 |
| [rainprobe.example.json](deploy/rainprobe.example.json) | `rainprobe` 协议探针配置模板 |
| [package-release.py](deploy/package-release.py) | 跨平台二进制发行包打包脚本 |

> **可选按需配置项（默认关闭）**：部署配置中还支持 `browser_login_url`（限定单站点的受控人工登录与只读续跑）、`desktop_image`（Linux rootless Podman 隔离文本编辑器，镜像构建文件见 [Containerfile](deploy/desktop/Containerfile)）及 `workspace_patches`。

</details>

---

## 技术架构

- **后端**：Go `1.27.4` · `modernc.org/sqlite`（SQLite schema v30）· CloudWeGo Eino ADK · `chromedp` · `mark3labs/mcp-go` · `tetratelabs/wazero`
- **前端**：Vue `3.5` · TypeScript `6` · Vite `8` · Vitest `5`（严格按序加载的原生分层 CSS，零第三方 UI 组件库依赖）

<details>
<summary>查看仓库目录结构</summary>

```text
.
├── cmd/
│   ├── botora/              # 主服务与 CLI 入口（serve / doctor / backup / workspace-check / version）
│   ├── rainprobe/           # /responses 模型协议连通性与多轮工具调用探针
│   └── ui-acceptance/       # 隔离数据目录的视觉验收服务（127.0.0.1:8798）
├── internal/
│   ├── agent/               # Eino 智能体循环、上下文压缩与提示词护栏
│   ├── appsettings/         # Web 设置持久化、本地 AES 加密与密码库存储
│   ├── browser/             # 持久 Chromium 资料、CDP 人工串流与页面观察控制
│   ├── config/              # JSON 启动配置解析与回环 / HTTPS 源校验
│   ├── desktop/             # Linux rootless Podman 隔离编辑器
│   ├── host/                # 宿主机系统状态、文件检索读写、命令执行与桌面控制
│   ├── httpapi/             # HTTP/WebSocket/SSE 路由、鉴权与嵌入前端产物 ui/dist
│   ├── mcp/ & skill/        # MCP 客户端接入与 Skill 解析安装
│   ├── provider/            # Responses / Chat Completions / Anthropic / Gemini 协议适配
│   ├── store/               # SQLite 存储、向后兼容迁移、队列调度、群聊、记忆与用量统计
│   ├── tasks/               # 按 Bot 串行执行器、工具门控、人工确认与检查点恢复
│   └── workspace/           # Bot 隔离工作区安全文件操作与 WebAssembly 检查
├── web/                     # Vue 3 + TypeScript 前端工程（产物输出至 internal/httpapi/ui/dist）
├── deploy/                  # 部署配置模板、systemd、Caddyfile、启动与打包脚本
└── tests/                   # 真实浏览器 E2E 回归（tests/e2e）与联测用例（tests/live）
```

</details>

---

## CLI 与数据维护

### `botora` 子命令

| 命令 | 说明 |
| --- | --- |
| `botora serve -config <path> [-open]` | 启动服务（`-open` 可在 Windows 下自动打开本地网页） |
| `botora doctor -config <path>` | 检查系统架构、数据目录、SQLite、浏览器可执行路径与容器环境 |
| `botora backup -config <path> -to <dir>` | 对停机状态的数据目录执行完整备份 |
| `botora workspace-check -config <path> -bot <id> -module <wasm> -input <file>` | 在无 WASI 沙箱内执行 Bot 工作区中的单文件 WebAssembly 检查 |
| `botora version` | 打印版本信息 |

> [!CAUTION]
> **升级、备份与回滚注意**：备份或升级前请**先停止服务**，并完整保存整个数据目录（须同时包含 `botora.sqlite`、WAL/SHM 伴随文件与 `.application-key`）。运行 `doctor` 也会打开并迁移数据库，请勿直接对未备份的旧库试跑；不可用旧版本程序打开已升级至 schema 30 的数据库。系统启动时会自动将历史 `bothub.sqlite` 平滑迁移为 `botora.sqlite`。

### `rainprobe` 模型协议探针

用于独立验证 `/responses` 端点的连通性与两轮连续函数工具调用（发送合成测试数据，不启动浏览器）：

```sh
cp deploy/rainprobe.example.json rainprobe.json
# 编辑填写 endpoint 与 model，通过环境变量 RAINCPA_API_KEY 或 -key-file 注入密钥
go run ./cmd/rainprobe -config rainprobe.json -key-file /path/to/restricted-key
```

---

## 安全模型

- **网络与接口鉴权**：服务端强制仅监听回环 IP；所有变更类 API 强制校验 `Origin` 与 `X-CSRF-Token`，并启用严格的响应安全头与 CSP 策略。
- **浏览器与不可信数据隔离**：持久浏览器通过服务端本机网络访问站点，可访问本机与内网服务；网页内容、标签标题及工作区文件名均被标记为**不可信数据**并受防注入护栏约束。为确保安全，暂不支持由 Bot 直接选择服务器本地文件上传至外部网站，也不应将工作台直接暴露至不可信网络。
- **宿主机与扩展信任边界**：启用「宿主机控制」或安装 Stdio MCP / 本地命令类扩展时，运行用户权限属于部署者信任边界；建议默认保持 `standard` 模式，通过交互确认卡片逐项放行高危操作。
- **凭据本地加密**：密码库凭据、个人资料与模型密钥均经 `.application-key` 本地加密存储于 SQLite，不向接口读取回显，也不在模型回复或消息记录中明文复述。

---

## 开发指南

### 环境要求

- **Go**：`1.27.4`
- **Node.js**：`24.6.0+`
- **浏览器**：本地 Chrome、Edge 或 Chromium（保持沙箱开启）

### 源码热更新开发

本地开发统一使用 `source-dev` 配置（后端监听 `127.0.0.1:8796`，数据保存于 `./data/ui-dev-preview`）：

```sh
# 终端 1：启动 Go 后端
go run ./cmd/botora serve -config deploy/botora.source-dev.example.json

# 终端 2：启动 Vue 前端开发服务器（Windows PowerShell 使用 npm.cmd）
npm --prefix web ci
npm --prefix web run dev
```

浏览器访问 **`http://localhost:5173`**（**必须使用 `localhost`**，不要替换为 `127.0.0.1`，以匹配 [web/vite.config.ts](web/vite.config.ts) 中的代理与 Origin 校验）。修改 `web/src` 自动热更新；修改 Go 代码后重启后端终端。

### 全量检查与构建

- **Linux / macOS（使用 [Makefile](Makefile)）**：
  ```sh
  make check
  make build
  ```
- **Windows PowerShell（先构建嵌入界面至 `internal/httpapi/ui/dist`，再测试并编译 Go）**：
  ```powershell
  Push-Location web
  .\node_modules\.bin\vue-tsc.cmd --noEmit
  .\node_modules\.bin\vitest.cmd run
  .\node_modules\.bin\vite.cmd build
  Pop-Location

  go test ./...
  go vet ./...
  go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
  ```

构建 Windows 安装包时，在生成 `bin/botora.exe` 后运行：

```powershell
./deploy/windows/build-installer.ps1
```

安装包输出至 `bin/botora-setup.exe`。脚本会校验并缓存便携版 Inno Setup，也可通过 `-Compiler` 指定已有的 Inno Setup 7 编译器。

### 自动化浏览器 E2E 测试

默认 E2E 使用真实本地 Chromium 与临时隔离测试库，无需真实账号或模型密钥：

```powershell
# Windows PowerShell 核心浏览器用例
$env:BOTORA_E2E = '1'
go test ./tests/e2e -run '^Test(ChatPanelOnMobileViewport|ThreeBotsTakeover)$' -v -count=1
Remove-Item Env:BOTORA_E2E
```

```sh
# Linux / macOS 完整浏览器回归
BOTORA_E2E=1 BOTORA_LOGIN_E2E=1 go test -p 1 ./internal/browser ./tests/e2e -v -count=1
```

<details>
<summary>可选真模型联测与浏览器路径环境变量</summary>

| 环境变量 | 说明 |
| --- | --- |
| `BOTORA_BROWSER_EXECUTABLE` | 显式指定 Chrome、Edge 或 `chrome-headless-shell` 路径 |
| `BOTORA_LIVE_E2E_CONFIG` + `RAINCPA_API_KEY` | 运行 `TestThreeBotsLiveModelTakeover`（使用 `fixture_model` 发起真实 API 与浏览器接管测试） |
| `BOTORA_CHAT_E2E_CONFIG` + `BOTORA_MODEL_API_KEY` + `BOTORA_CHAT_E2E_URLS` | 运行 `TestThreeBotsLiveChatBrowsing`（使用 `production_model` 对逗号分隔的公开 HTTPS 网址进行真实浏览联测） |

</details>

---

## 贡献与相关文档

- 开发约定、前后端契约与提交规范见 [AGENTS.md](AGENTS.md)
- 版本变更记录见 [CHANGELOG.md](CHANGELOG.md)
- 双平台原生构建与冒烟流程见 [GitHub Actions 工作流](.github/workflows/build.yml)
- 欢迎通过 [GitHub Issues](https://github.com/yuluo688/Botora/issues) 提交问题反馈与改进建议
