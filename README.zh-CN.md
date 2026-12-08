<div align="center">

<img src="web/src/assets/botora-logo.png" width="96" alt="Botora Logo" />

<h1>Botora</h1>

<p><strong>自托管的多 Bot AI 工作台：支持多智能体协作、持久浏览器工作区与实时人工接管。</strong></p>

<p>
  <a href="README.md">English</a> ·
  <strong>简体中文</strong> ·
  <a href="https://yuluo688.github.io/Botora/zh-CN/">在线文档与交互预览</a>
</p>

<p>
  <a href="https://github.com/yuluo688/Botora/actions/workflows/build.yml"><img src="https://github.com/yuluo688/Botora/actions/workflows/build.yml/badge.svg" alt="Build &amp; Test" /></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.4" /></a>
  <a href="#支持的模型与运行平台"><img src="https://img.shields.io/badge/Platforms-Windows%20%7C%20macOS%20%7C%20Linux-475569?style=flat-square" alt="Windows | macOS | Linux" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat-square" alt="MIT License" /></a>
</p>

<p>
  <a href="#核心优势">简介</a> ·
  <a href="#主要功能">功能</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#支持的模型与运行平台">模型与平台</a> ·
  <a href="#使用场景">场景</a> ·
  <a href="#文档与官网">文档</a> ·
  <a href="#安全说明">安全</a>
</p>

</div>

---

**Botora** 是一个开箱即用的自托管 AI 工作台，后端由 Go 与纯 Go SQLite（`modernc.org/sqlite`）构建，前端基于 Vue 3 并直接内嵌为单个可执行文件。与传统单轮聊天工具不同，Botora 为每个 Bot 分配独立的对话历史、任务队列、沙箱文件工作区与持久化 Chromium 浏览器资料目录，并支持在任意时刻由人工实时接管浏览器标签页或宿主机桌面。

> **在线体验界面：** 安装前即可打开 [交互式工作台预览](https://yuluo688.github.io/Botora/zh-CN/#workspace-preview)，试用示例 Bot、群聊协作、工作区文件与定时任务界面。

### 工作台与文件在线预览

![Botora 多 Bot 工作台与文件在线预览](docs/images/workspace-zh.png)

### 多 Bot 群聊协作

![Botora 多 Bot 群聊协作](docs/images/group-chat-zh.png)

### 浏览器实时人工接管

![Botora 浏览器实时人工接管](docs/images/browser-takeover-zh.png)

---

## 核心优势

Botora 面向需要跨网页登录、本地文件、定时运行与多角色协作的实际任务而设计：

- **多智能体协作与任务委派**：可同时运行多个独立 Bot（单 Bot 串行、跨 Bot 自适应并发），支持 2–64 名成员的群聊协作，以及单聊内的只读咨询（`ask_other_bot`）与后台任务委派（`delegate_to_bot`）。
- **独立持久化浏览器工作区**：每个 Bot 拥有独立的 `browser-workspace/` Chromium 资料目录，完整保留 Cookie 与登录态，并通过内置受控公开网页出口代理访问网络。
- **浏览器与宿主机实时人工接管**：在「画面」面板随时接管当前浏览器标签页或宿主机桌面（WebRTC H.264，支持自动降级为 JPEG 差量帧），完成登录、二次验证或人工确认后交还控制权，Bot 重新观察画面继续执行。
- **多协议模型接入与 ChatGPT OAuth**：原生支持 OpenAI Responses、OpenAI Chat Completions、Anthropic Messages、Google Gemini 以及 ChatGPT OAuth（Plus / Pro），支持按 Bot 绑定模型、推理深度调节、备用模型降级与用量统计。
- **轻量化单文件自托管**：纯 Go SQLite（WAL 模式）加内嵌前端单文件分发，无需外接数据库，适合个人电脑与低配服务器部署。
- **跨设备远程访问**：桌面端与移动端统一适配的 Web 界面，内置 Tailscale（本机客户端 / 免客户端 `tsnet`）及 HTTPS 反向代理支持。
- **长期记忆、定时任务与扩展生态**：分作用域结构化记忆、上下文自动压缩、多周期定时任务与提醒、MCP 服务接入以及沙盒安全验证的 Skill 技能系统。

---

## 主要功能

### 多 Bot 工作台与个性化形象

- **按 Bot 隔离运行**：独立的对话记录、任务队列、`os.Root` 沙箱 `workspace/` 目录与 `browser-workspace/` 浏览器资料目录。
- **忙时自动排队与快捷插话**：Bot 执行期间发送的消息自动进入队列，支持取消、重排或通过 `Ctrl+Enter`（macOS 为 `Command+Enter`）立即插话。
- **动态 SVG 与自定义头像**：内置 V2 形象系统支持 **18 种颜色 × 12 种造型 × 2 种材质风格 × 9 种眼神表情**，并支持自定义上传头像、置顶与归档/恢复。

### 群聊协作与跨 Bot 协同

- **群聊模式（2–64 名成员）**：支持「自由讨论（`discuss`）」与「仅 `@` 触发（`mention`）」两种协作方式，可设置最大轮次，支持随时暂停、继续与结束。
- **只读咨询与任务委派**：单聊中 Bot 可调用 `ask_other_bot` 向其他 Bot 咨询建议，或通过 `delegate_to_bot` 派发后台子任务。

### 持久浏览器与宿主机控制

- **浏览器接管与自动填充**：默认 `1440 × 810` 视口，支持多标签页切换、幂等检查点恢复（`assistant_checkpoints`），以及同源网站密码库自动填充（凭据明文不会暴露给模型）。
- **三级宿主机权限（`host_control`）**：按 Bot 独立配置为 `standard`（高危操作弹确认卡片审批）、`full`（允许数据目录外宿主机操作，禁止由聊天工具直接提权）或 `off`。
- **宿主机与桌面能力**：资源监控、宿主机文件检索读写、有限超时命令执行（Windows PowerShell / Unix `sh`，默认 30s、最长 300s）、后台进程（`host_background`）与低延迟桌面接管。

### 长期记忆、定时任务、文件与扩展

- **结构化长期记忆**：支持 `fact`、`preference`、`episodic`、`procedural`、`lesson` 记忆类型，支持自动提炼、历史检索、上下文自动摘要与周期衰减清理。
- **定时任务（Routines）**：支持 `once`、`interval`、`daily`、`weekly` 四种周期（含 IANA 时区），支持 `bot` 执行任务与 `reminder` 提醒。
- **扩展生态**：支持 `Stdio`、`SSE`、`Streamable HTTP` 协议的 MCP 服务；支持 `SKILL.md` 技能管理、对话起草、沙盒试运行与安全扫描验证；内置事件规则引擎与 Hook。
- **工作区与附件容量**：默认支持单轮对话上传最多 **20 个文件**（单文件 ≤ 128 MiB）与 **10 张图片**（单张 ≤ 16 MiB，总计 ≤ 512 MiB），工作区单文件传输上限 **2 GiB**，在线文本编辑上限 **4 MiB**，Bot 单轮最多附带 **10 个附件**（单个 ≤ 256 MiB），均可通过 `limits` 配置调整（详见[配置与 CLI 手册](docs/configuration.zh-CN.md)）。
- **多语言界面**：支持简体中文、繁体中文、English、日本語。

---

## 快速开始

### 前置条件

- 网页自动化需要安装 Google Chrome、Microsoft Edge 或 Chromium。
- **源码构建工具链**：Go `1.27.4`、Node.js `24.15.0`+ 与 npm。

> **发行包说明：** Windows、macOS 与 Linux 均支持直接从源码构建运行；打上版本标签发布时，构建流水线会在 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 生成 Windows 安装包（`botora-setup-windows-*.exe`）、macOS 通用镜像（`botora-macos.dmg`）、Linux 归档、一键安装脚本 `botora-install-linux.sh` 与卸载脚本 `botora-uninstall-linux.sh`。

### 方式一：从源码运行开发环境

1. 安装前端依赖并启动 Vite 开发服务器：

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. 在另一个终端启动后端预览服务：

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. 打开浏览器访问 **`http://localhost:5173`**（请使用 `localhost`，不要改用 `127.0.0.1`，以匹配 Vite 代理与 Origin 校验规则），按页面引导设置管理员密码。

### 方式二：构建单文件生产二进制

**Linux / macOS**（需安装 `make`；macOS 桌面采集需安装 Xcode 命令行工具 / C 编译器）：

```bash
npm --prefix web ci
make build
./bin/botora doctor
./bin/botora serve
```

**Windows（PowerShell）**：

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
.\bin\botora.exe doctor
.\bin\botora.exe serve
```

### 方式三：平台安装包与 Linux Systemd 服务

在运行 `systemd` 的 Linux（`x86-64` 或 `ARM64`）上，以 `root` 或具有 `sudo` 权限的账户使用官网短地址安装最新 Stable。

```bash
curl -fsSL --proto '=https' -o botora.sh https://yuluo688.github.io/Botora/install.sh && bash botora.sh
```

安装最新 Beta 时加 `--beta`。

```bash
curl -fsSL --proto '=https' -o botora.sh https://yuluo688.github.io/Botora/install.sh && bash botora.sh --beta
```

官网访问失败时可使用下面的 jsDelivr 命令，或将短地址替换为 GitHub Raw 地址。要安装 Beta，在命令末尾加 `--beta`。[GitHub Raw](https://raw.githubusercontent.com/yuluo688/Botora/master/install.sh)

```bash
curl -fsSL --proto '=https' -o botora.sh https://cdn.jsdelivr.net/gh/yuluo688/Botora@master/install.sh && bash botora.sh
```

指定已发布的版本时，运行 `bash botora.sh v1.2.3` 并替换为所需标签。

jsDelivr 仅分发安装脚本，版本信息、发行归档和校验文件仍默认来自 GitHub Releases。jsDelivr 的 `@master` 分支缓存可持续 12 小时。需要某次已知提交的脚本时，可将 `@master` 换成完整的提交 SHA。[jsDelivr 缓存规则](https://github.com/jsdelivr/jsdelivr#caching)

通过 `--add-mirror` 添加可信的 HTTPS 发行包镜像并参与自动选线，或通过 `--mirror` 直接指定一个镜像并跳过测速。镜像格式见下方安装指南。

需要后台安装时，先只执行上方命令中 `&&` 前的 `curl`，再启动安装服务。可在脚本路径后添加 `--beta`、版本号或镜像选项。

```bash
log=$(mktemp "$PWD/botora.XXXXXX.log") &&
sudo systemd-run --unit=botora-install --collect \
  -p "StandardOutput=append:$log" -p StandardError=inherit /bin/bash "$PWD/botora.sh" &&
tail -F "$log"
```

如需卸载 Linux systemd 服务并默认保留用户数据（`/var/lib/botora`）与 Botora 创建的 Swap：

```bash
curl -fsSL --proto '=https' -o botora-uninstall.sh https://yuluo688.github.io/Botora/uninstall.sh && bash botora-uninstall.sh
```

追加 `--purge` 可删除用户数据、备份、下载缓存与 `botora` 系统账户；追加 `--remove-swap` 可一并移除 `/var/lib/botora-swap`。

**Windows**（`botora-setup-windows-amd64.exe` / `-arm64.exe`）、**macOS**（`botora-macos.dmg`）与 **Linux systemd**（含 jsDelivr / GitHub Raw 卸载入口、源码部署、升级与卸载说明）的完整步骤，请参阅 **[安装指南](docs/installation.zh-CN.md)**。

### 首次初始化

1. Linux 一键安装后，打开输出中的初始化链接设置管理员密码。安装脚本会检测公网地址并尝试放行主机的 TCP `8787`。云服务器也需要在安全组放行该端口。本机运行则打开 `http://127.0.0.1:8787`。
2. 进入「**应用设置 → 模型配置 → 添加提供商**」，选择对应协议（或选择 **ChatGPT 登录**），测试连通性并勾选模型。
3. 在左侧栏新建 Bot、设定角色，即可开始发送任务。

---

## 支持的模型与运行平台

### 模型协议与认证方式

| 协议 / 认证 | 说明 |
| --- | --- |
| **OpenAI Responses** | 默认协议，支持 OpenAI 官方及兼容 Responses 接口 |
| **OpenAI Chat Completions** | 标准 `/v1/chat/completions` 兼容服务商 |
| **Anthropic Messages** | 原生 `/v1/messages` 接口与思考参数配置 |
| **Google Gemini** | 原生 `generateContent` 接口 |
| **ChatGPT OAuth（Plus / Pro）** | 官方 PKCE 回调授权，支持令牌自动保活、多账号切换与命令行迁移 |

所有协议均支持按 Bot 独立选择模型、设置推理深度（`none` / `minimal` / `low` / `medium` / `high` / `xhigh` / `max`）、配置上下文窗口、设置备用模型以及统计 Token 用量。详见 **[模型配置指南](docs/models.zh-CN.md)**。

### 运行平台与验证状态

| 平台 | 分发形态 | 桌面接管依赖 | CI / 验证状态 |
| --- | --- | --- | --- |
| **Windows**（`amd64`、`arm64`） | Inno Setup 安装包、便携 ZIP、托盘守护 | DXGI（`ddagrab`）+ FFmpeg（`libx264` / NVENC / QSV / AMF） | `amd64` 已在 CI 通过单元测试、构建冒烟及 Chromium E2E；`arm64` 在 CI 交叉编译（未在 ARM64 实机执行） |
| **Linux**（`amd64`、`arm64`） | 单文件 / `.tar.gz`、systemd（`botora-install-linux.sh`） | X11（`x11grab` + XTEST）或 Wayland（Portal + PipeWire + GStreamer + FFmpeg） | `amd64` 已在 CI 通过单元测试与构建冒烟；`arm64` 在 CI 交叉编译；图形桌面接管需在具备桌面会话的主机手工验证 |
| **macOS 12+**（`arm64`、`amd64`） | 通用 `Botora.app` DMG（临时签名） | 原生 `CGO_ENABLED=1` ScreenCaptureKit + VideoToolbox + CoreGraphics | `arm64` 已在 CI 通过单元测试与 CLI 冒烟；`amd64` 在 CI 交叉编译；图形包启动与系统录制/辅助功能权限需在物理 Mac 上确认 |

---

## 使用场景

- **需人工参与的网页业务自动化**：由 Bot 在持久化浏览器中自动执行查询、填报或后台巡检；遇到登录、二次验证或最终提交确认时，通过「画面」面板一键接管，完成后交还继续。
- **多角色研究、撰写与审核流水线**：在群聊或任务委派中分别配置检索 Bot、写作 Bot 与代码/校验 Bot，各自保留独立工作区与最合适的模型。
- **个人服务器与跨设备私有 AI 助手**：以 systemd 服务常驻运行于个人主机或 VPS，通过 Tailscale 或 Caddy HTTPS 在手机与电脑上安全访问，定时汇总日报或工作区变更。
- **受控本地文件与命令行协同**：将宿主机控制维持在 `standard` 确认卡片模式下，由 Bot 协助排查日志、整理文档草稿或执行受审批命令。

---

## 文档与官网

访问 **[Botora 在线文档与交互预览](https://yuluo688.github.io/Botora/zh-CN/)**，或直接阅读仓库内的独立文档：

| 文档 | 内容范围 |
| --- | --- |
| [安装指南](docs/installation.zh-CN.md) | Windows、macOS、Linux（`botora-install-linux.sh` / `uninstall.sh` 与 systemd）、源码构建、升级与卸载 |
| [模型配置指南](docs/models.zh-CN.md) | 四大协议、ChatGPT OAuth（网页端与无头命令行）、推理与备用模型、`rainprobe` |
| [配置与 CLI 手册](docs/configuration.zh-CN.md) | JSON 配置字段、`limits` 容量覆盖、环境变量、CLI 运维命令、备份与恢复 |
| [远程访问与桌面接管](docs/remote-access.zh-CN.md) | 访问策略、Tailscale（`client` / `tsnet`）、Caddy HTTPS、TURN、分平台桌面推流要求 |
| [安全架构与配置](docs/security.zh-CN.md) | 鉴权/CSRF/CSP、AES-GCM 密钥库、污点追踪、`host_control`、沙箱隔离与签名更新 |
| [常见问题与排查](docs/faq.zh-CN.md) | 发行包状态、远程 `403`/`502`、浏览器与桌面接管、OAuth 与 SQLite `v2` 排查 |
| [源码架构指南](docs/CODE_GUIDE.zh-CN.md) | 分层架构、后端包职责、核心执行链路与任务状态机 |

---

## 安全说明

Botora 支持以 `root`（`euid == 0`）运行。Bot 可以在打开网页或搜索时通过 `no_sandbox` 选择 Chromium 沙箱模式。新启动的浏览器在 Linux root 下默认关闭沙箱，在其他环境默认开启。

- **认证与 Web 安全**：Bcrypt 管理员密码、`HttpOnly` + `SameSite=Strict` 会话 Cookie（HTTPS 下带 `Secure`）、变更请求校验 `Origin` 与 `X-CSRF-Token`、全站返回严格 CSP（`default-src 'self'; object-src 'none'; frame-ancestors 'none'`）。
- **本地加密保险库**：模型密钥、MCP 凭据、网站登录密码库、个人资料库与 OAuth 令牌均经 `<data_dir>/.application-key` 以 AES-GCM 加密存储；网站自动填充仅向同源页面注入，不向模型暴露明文。
- **提示词注入隔离**：来自网页、搜索、文件、剪贴板、MCP 与跨 Bot 消息的内容自动标记为不可信污点数据，触发高危操作前强制弹出人工确认卡片。
- **工作区与更新安全**：`os.Root` 防止工作区路径逃逸，`wazero` 执行无 WASI 检查模块；自动更新支持 Ed25519 签名与 SHA-256 校验。

详细说明请参阅 **[安全架构与配置](docs/security.zh-CN.md)**；如发现安全漏洞，请遵循 **[SECURITY.md](SECURITY.md)** 私下报告。

---

## 贡献指南

欢迎提交 Issue 与 Pull Request！开始开发前请阅读 **[CONTRIBUTING.md](CONTRIBUTING.md)** 中的本地环境、验证命令与提交流程，并遵守 **[行为准则](CODE_OF_CONDUCT.md)**。

如需了解项目模块划分与执行链路，请参阅 **[源码架构指南](docs/CODE_GUIDE.zh-CN.md)**。

---

## 开源许可证

Botora 基于 **[MIT 许可证](LICENSE)** 开源。第三方组件依照各自许可证分发（发布打包时将生成 `THIRD_PARTY_NOTICES.txt`）。
