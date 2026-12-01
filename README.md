<div align="center">

<img src="web/src/assets/botora-logo.png" width="96" alt="Botora Logo" />

<h1>Botora</h1>

<p><strong>自托管的多 Bot AI 协作、持久浏览器人工接管与宿主机可控执行工作台</strong></p>

<p>
  <img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.4" />
  <img src="https://img.shields.io/badge/Vue-3.5%20%7C%20TS%206-4FC08D?style=flat-square&logo=vue.js&logoColor=white" alt="Vue 3.5 | TypeScript 6" />
  <img src="https://img.shields.io/badge/SQLite-Zero--CGO-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite Zero-CGO" />
  <img src="https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-475569?style=flat-square" alt="Windows | macOS | Linux" />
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

- **独立隔离，并行调度**：新实例从 1 个通用助手开始，每个 Bot 拥有独立的对话历史、待办队列、工作区目录与 Chromium 资料。任务按 Bot 串行排队，跨 Bot 并行度随 CPU 与可用内存调整。Linux 同时考虑容器的 cgroup 配额。浏览器启动会预留内存，资源吃紧时优先回收闲置浏览器。
- **V2 粘土风形象系统**：支持 **18 种粘土色 × 12 种 3D 造型 × 2 种材质风格（极简实色 / 钛丝微光）× 16 种眼神表情**，内置工作状态动效、置顶排序与归档恢复（移除 Bot 时保留历史与文件并暂停例程，可随时从侧栏恢复）。
- **记忆管理与智能编排**：近期对话原文直达模型，超出预算自动整理摘要并支持检索历史原文；每 Bot 支持独立维护或清空「长期偏好」（≤ 1200 字符），删除消息会从后续上下文与摘要中排除。支持在对话中让 Bot 直接创建、调整或移除其他 Bot 与群聊。

### 多协议模型路由与用量统计

- **四大原生协议**：在「应用设置 → 模型配置」支持配置多组服务商，原生适配 **OpenAI Responses**、**OpenAI Chat Completions**、**Anthropic Messages**（`/v1/messages`）与 **Google Gemini**（`generateContent`）。
- **灵活的模型与推理控制**：支持模型在线探测、上下文窗口配置、思考档位设置（`reasoning.effort` / `reasoning_effort` / Anthropic thinking）、全局默认模型、**按 Bot 独立覆写模型**及对话内快捷切换。
- **模型容错**：连接中断、限流和服务端临时故障会触发有限次退避重试。「模型配置」可指定备用模型。冷却按提供商共享，选用另一家提供商可在主提供商限流时继续运行。
- **实时回复**：单聊和群聊按模型增量显示文本和当前工具。流式连接中断后会结束当轮生成，保留已有任务进度。
- **Token 用量看板**：内置全局「Token 用量」统计（今日 / 近 7 天 / 近 30 天 / 全部，按 Bot 或服务商模型聚合）以及单次任务明细。

### 多 Bot 群聊与协作

- **群聊协作（2–16 名成员）**：支持「自由讨论（`discuss`）」与「`@` 点名（`mention`）」两种协作模式，可设置最大轮次并随时暂停、继续或主动结束讨论。
- **单聊跨 Bot 协作**：单聊中可通过只读咨询（`ask_other_bot`）向其他 Bot 请教，或通过任务委派（`delegate_to_bot`）派发排队子任务并汇总结果。

### 持久浏览器工作区与人工接管

- **持久会话状态**：每 Bot 拥有独立 Chromium 资料目录（`bots/<Bot ID>/browser-workspace`），Cookie 与 `localStorage` 跨任务与重启保留；支持多标签页管理、闲置浏览器接管及受控根地址恢复。
- **完整页面操作与交付**：支持控件点击与坐标交互、JS 求值、视觉识图、**1440 × 810 桌面横屏视口截图**与整页滚动截图，以及将浏览器下载文件（≤ 8 MiB）附带回原对话。
- **CDP 实时人工接管**：在右侧「画面」栏即可接管当前同一浏览器页面，支持铺满窗口、**保留人工控制返回聊天**、本地保存当前画面截图，以及不落库的账号密码安全输入卡片。
- **任务检查点恢复**：运行中的对话任务在重启后自动回到队列，补丁预览和公开浏览会重新打开输入。已登记的修改可按执行回执去重，未确认的修改先核对现场。浏览器标签页、表单、桌面现场和临时凭据由当前会话维护，重启后按需重新观察或提供。

### 宿主机控制与分级审批

- **三级权限策略**：每个 Bot 可独立配置 **标准控制**（`standard`，默认）、**完整自由控制**（`full`）或 **关闭**（`off`）。
- **系统与桌面操控**：涵盖宿主机状态查看、文件检索与读写编辑、PowerShell / `sh` 命令执行（最长 300 秒）与后台进程管理，以及桌面截图、键鼠、窗口管理、剪贴板、应用启动与远程桌面接管。
- **操作确认**。标准模式下，前台和后台的自由形式命令逐次确认。受保护路径的读取、写入和发送，以及桌面 GUI、进程终止等结构化操作按各自权限确认。

#### 电脑桌面接管

接管主显示器时优先建立 H.264 WebRTC 直连，也可以使用已配置的 TURN 中继。视频连接失败时切换到 JPEG 兼容画面。视频由浏览器原生播放，鼠标光标本地绘制。断线期间任务保持暂停，可以重连或交还。

| 系统 | 视频接管准备 |
| --- | --- |
| Windows | 在已登录的 Windows 10/11 桌面会话中运行 Botora。将含 `ddagrab`、`libx264` 和所需硬编编码器的 FFmpeg 放入 Botora 进程的 `PATH`。DXGI 采集画面，按可用性尝试 NVENC、QSV、AMF 和软件编码。 |
| macOS | macOS 12.3 或更新版本，使用开启 cgo 构建的 Botora。在系统设置中授予屏幕录制和辅助功能权限。ScreenCaptureKit 与 VideoToolbox 路径适用于 Intel 和 Apple Silicon。[macOS 配置与实机验收](docs/guides/desktop-takeover-macos.md) |
| Linux X11 | 以桌面会话用户运行，保留正确的 `DISPLAY` 和 X11 授权。需要带 `x11grab` 和 `libx264` 的 FFmpeg，以及支持 XTEST 的 X 服务器。可接管使用同样方式授权的 Xvfb 虚拟桌面。 |
| Linux Wayland | 需要支持 ScreenCast 和 RemoteDesktop 的桌面门户、PipeWire、GStreamer 的 `pipewiresrc` 和 FFmpeg。首次接管需要在宿主机选择显示器，并授权键鼠。仅提供 ScreenCast 的门户无法接管键鼠。 |

Linux 可用的 VA-API 或 NVENC 优先参与编码选择。没有图形会话的主机可以正常运行 Botora，桌面接管需要先提供可访问的虚拟显示器。

通过 Tailscale 私网访问时，用 `tailscale serve --bg http://127.0.0.1:8796` 为现有开发服务提供 HTTPS 入口，将 `public_origin` 设为 Serve 显示的完整 HTTPS 源，将 `desktop_video_ip` 设为宿主机的 `tailscale ip -4` 地址。配置该地址后，桌面 WebRTC 只公布该网卡的地址并通过私网连接。访问端和宿主机需要加入同一私网。 [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve)

通过 HTTP 反代或 Cloudflare Tunnel 访问时，可在 Cloudflare Realtime 创建 TURN 密钥，并为 Botora **服务进程**设置 `BOTORA_CLOUDFLARE_TURN_KEY_ID` 和 `BOTORA_CLOUDFLARE_TURN_API_TOKEN`。重启后，Botora 在桌面接管授权通过时请求有效期为四小时的凭据，浏览器和宿主机将通过 UDP 或 TLS 443 尝试连接中继。长期令牌由服务端保管。 [Cloudflare TURN 凭据说明](https://developers.cloudflare.com/realtime/turn/generate-credentials/)

### 扩展生态、定时任务、文件与密码库

| 能力 | 说明 |
| --- | --- |
| **MCP 与 Skill 扩展** | 支持接入 `Streamable HTTP`、`SSE` 与 `Stdio` 类型的 MCP 服务（Stdio 需宿主机控制与对应运行时）；支持对话创建或从工作区、附件及公开 HTTPS（含 GitHub）导入 `SKILL.md`，支持按 Bot 独立绑定。 |
| **定时任务（Routines）** | 支持一次性、固定间隔、每日和每周触发。离线或上一轮仍在执行时，错过的定时任务合并补跑一次。遇到可重试的故障时保留同一任务，最多重试两次。可从 Bot 面板或全局「定时任务」查看执行历史，最终失败时发送站内通知。 |
| **文件工作区与全局视图** | 每 Bot 独立 `workspace/`（单文件 ≤ 8 MiB，支持 ≤ 32 KiB `.txt`/`.md` 带冲突检测的在线编辑与副本保存）；全局「文件」视图支持按 Bot 与类型筛选、瀑布流/列表切换与图片灯箱。 |
| **多媒体附件收发** | 聊天支持输入最多 **4 张图片**（PNG/JPEG/WebP，单张 ≤ 4 MiB）与 **8 个文件**（单文件 ≤ 8 MiB）；Bot 回复可附带生成文本（≤ 32 KiB）、浏览器下载或工作区文件（每轮最多 4 个、合计 ≤ 8 MiB）。 |
| **本地加密密码库** | 「应用设置 → 密码库」支持管理**网站登录凭据**（同源 POST 表单自动代填，不向模型暴露密码明文）与自定义**个人资料**字段，由本地 `.application-key` 与 SQLite 加密保存。 |

---

## 快速开始

### 运行前置条件

- 运行环境需安装支持沙箱的 **Chrome、Edge 或 Chromium**。
- **必须以普通用户身份运行**（Botora 不会以 `--no-sandbox` 禁用浏览器沙箱；Ubuntu 24.04 如遇启动问题，请确认系统 user namespace / AppArmor 支持）。

### 方式一：从源码构建并运行

需要 **Go 1.27.4** 与 **Node.js 24.15.0+**。克隆仓库后构建内嵌前端的单一二进制并启动：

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

1. 首次访问网页时在欢迎页设置**管理员密码**。密码至少 8 位，包含大写字母、小写字母、数字和符号。HTTPS 部署请使用服务端启动日志输出的一次性 `#setup=` 链接。可在「应用设置 → 管理员密码」修改，更新后其他会话会失效。
2. **配置模型 API**：在首次设置中点击「配置 API」，选择协议并填写 API 地址与密钥。点击「测试并拉取模型」可获取模型列表，也可手动填写模型 ID。选择模型后点击「保存并继续」。外部模型端点须使用 **HTTPS**，仅本机回环地址允许 HTTP。
3. **创建第一个 Bot**：点击「新建 Bot」并填写名称，保存后即可开始对话。可按需配置外观、模型、MCP、Skill、宿主机权限与定时任务。

---

## 部署与反向代理

Botora 默认仅允许监听回环地址（如 `127.0.0.1`），适合本机使用或配合反向代理进行 HTTPS 公网/内网部署：

1. **HTTPS 反向代理**：使用 Caddy（参考 [deploy/Caddyfile.example](deploy/Caddyfile.example)）或 Nginx 等将外部 HTTPS 与 WebSocket 流量转发至本机监听端口。
2. **配置一致的外部源**：在配置文件中将 `public_origin` 设为实际的 HTTPS 访问地址（如 `https://botora.example.com`，参考 [deploy/botora.mobile-trial.example.json](deploy/botora.mobile-trial.example.json)），以确保 `Origin` 与浏览器安全校验正常通过。

   受信任的本机 HTTPS 反代可以通过 `login_client_ip_header` 提供登录节流使用的客户端 IP。Caddy 可选择 `X-Forwarded-For`，Botora 读取最后一项。Cloudflare Tunnel 可选择 `CF-Connecting-IP`。只在代理会生成或覆盖所选头，且公网请求只能从该入口进入时配置。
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
| [botora.preview.example.json](deploy/botora.preview.example.json) | 预览实例配置（监听 `127.0.0.1:8791`） |
| [botora.service.example](deploy/botora.service.example) | Linux systemd 服务单元模板 |
| [Caddyfile.example](deploy/Caddyfile.example) | Caddy HTTPS 反向代理配置模板 |
| [rainprobe.example.json](deploy/rainprobe.example.json) | `rainprobe` 协议探针配置模板 |
| [package-release.py](deploy/package-release.py) | 跨平台二进制发行包打包脚本 |

> **可选按需配置项（默认关闭）**：部署配置中还支持 `browser_login_url`（限定单站点的受控人工登录与只读续跑）、`desktop_image`（Linux rootless Podman 隔离文本编辑器，镜像构建文件见 [Containerfile](deploy/desktop/Containerfile)）及 `workspace_patches`。

</details>

---

## 技术架构

- **后端**：Go `1.27.4` · `modernc.org/sqlite`（SQLite schema v31）· CloudWeGo Eino ADK · `chromedp` · `mark3labs/mcp-go` · `tetratelabs/wazero`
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
│   ├── store/               # SQLite 存储、结构初始化、队列调度、群聊、记忆与用量统计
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
| `botora serve -config <path> [-open]` | 启动服务（`-open` 可在 Windows 和 macOS 下自动打开本地网页） |
| `botora doctor -config <path>` | 检查系统架构、数据目录、SQLite、浏览器可执行路径与容器环境 |
| `botora backup -config <path> -to <dir>` | 对停机状态的数据目录执行完整备份 |
| `botora workspace-check -config <path> -bot <id> -module <wasm> -input <file>` | 在无 WASI 沙箱内执行 Bot 工作区中的单文件 WebAssembly 检查 |
| `botora version` | 打印版本信息 |

> [!CAUTION]
> 运行完整备份命令前，请先停止服务。备份包含数据库、浏览器资料、Bot 工作区及本地加密密钥，请妥善保管。

新安装直接初始化 schema 31。Botora 启动时可将 schema 1–30 直接升级，先在数据目录的 `migration-backups/` 下保存含 WAL 已提交数据的数据库快照及原始 `.application-key`（如存在），再在一个事务内完成升级。升级失败时，SQLite 会回滚事务，原库仍可由对应版本读取。

旧版应用内更新器只接受相同的 schema 版本。升级到 schema 31 时，请停止服务并手动更新程序，然后启动以执行迁移。

应用内更新通过 Ed25519 验证清单签名，并在安装时从已校验的发行包提取程序。发行工作流使用仓库变量 `BOTORA_UPDATE_PUBLIC_KEY` 内嵌公钥，并验证仓库密钥 `BOTORA_UPDATE_SIGNING_KEY` 生成的签名。自行构建时可以通过进程环境变量 `BOTORA_UPDATE_PUBLIC_KEY` 配置可信公钥。

数据目录中只存在旧版 `bothub.sqlite` 时，Botora 会将它导入为 `botora.sqlite` 并保留原文件。当前默认目录没有数据库时，Botora 会查找 BotHub 的默认目录。使用过自定义数据目录时，可继续在配置文件中指定原来的 `data_dir`。旧版 Bot 专用登录凭据会保留原有授权范围。

对话模型通过「应用设置」中的提供商配置。若页面提示已保存的应用设置无法读取，请重新填写模型 API 和其他所需配置。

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
- **Node.js**：`24.15.0+`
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
| `BOTORA_CHAT_E2E_CONFIG` + `RAINCPA_API_KEY` + `BOTORA_CHAT_E2E_URLS` | 运行 `TestThreeBotsLiveChatBrowsing`（通过 `fixture_model` 配置联测模型，使用逗号分隔的公开 HTTPS 网址） |

</details>

---

## 贡献与相关文档

- 开发约定、前后端契约与提交规范见 [AGENTS.md](AGENTS.md)
- 版本变更记录见 [CHANGELOG.md](CHANGELOG.md)
- 三平台原生构建与冒烟流程见 [GitHub Actions 工作流](.github/workflows/build.yml)
- 欢迎通过 [GitHub Issues](https://github.com/yuluo688/Botora/issues) 提交问题反馈与改进建议
