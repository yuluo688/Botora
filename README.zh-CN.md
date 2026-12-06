<div align="center">

<img src="web/src/assets/botora-logo.png" width="96" alt="Botora Logo" />

<h1>Botora</h1>

<p><strong>自托管的多 Bot AI 协作、持久浏览器工作区接管与宿主机可控执行工作台</strong></p>

<p>
  <a href="README.md">English</a> ·
  <strong>简体中文</strong> ·
  <a href="https://yuluo688.github.io/Botora/">在线文档与交互预览</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.4" />
  <img src="https://img.shields.io/badge/Vue-3.5%20%7C%20TS%206-4FC08D?style=flat-square&logo=vue.js&logoColor=white" alt="Vue 3.5 | TypeScript 6" />
  <img src="https://img.shields.io/badge/SQLite-WAL%20(modernc)-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite WAL" />
  <img src="https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-475569?style=flat-square" alt="Windows | macOS | Linux" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat-square" alt="MIT License" /></a>
</p>

<p>
  <a href="#核心能力">核心能力</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#配置与环境变量">配置与环境变量</a> ·
  <a href="#cli-与运维命令">CLI 与运维</a> ·
  <a href="#部署与远程访问">部署与远程访问</a> ·
  <a href="#安全模型">安全模型</a> ·
  <a href="#相关文档">相关文档</a> · <a href="LICENSE">MIT 许可证</a>
</p>

</div>

**Botora**（当前版本 `1.0.0-dev`）是一个开箱即用的自托管 AI 工作台。后端基于 **Go + 纯 Go SQLite（`modernc.org/sqlite`）+ Eino ADK** 构建，前端基于 **Vue 3 + TypeScript + 原生分层 CSS** 编译并内嵌至单个 Go 可执行文件中，提供多语言界面（**简体中文 / 繁體中文 / English / 日本語**），在桌面端与移动端浏览器中统一提供多 Bot 对话、群聊协作、持久化浏览器工作区接管、宿主机及桌面实时操控、结构化记忆、定时任务与扩展生态。

> 在线试用工作台界面与查看完整图文指南：[Botora 在线文档与交互预览](https://yuluo688.github.io/Botora/)。

<p align="center">
  <img src="docs/images/workspace-zh.png" alt="Botora 多 Bot 工作台与文件在线预览" width="100%" />
</p>

<table>
  <tr>
    <td width="50%" align="center"><strong>多 Bot 群聊协作</strong></td>
    <td width="50%" align="center"><strong>浏览器实时人工接管</strong></td>
  </tr>
  <tr>
    <td><img src="docs/images/group-chat-zh.png" alt="Botora 多 Bot 群聊协作" /></td>
    <td><img src="docs/images/browser-takeover-zh.png" alt="Botora 浏览器实时人工接管" /></td>
  </tr>
</table>

---

## 核心能力

### 1. 多 Bot 工作台与个性化形象

- **按 Bot 隔离与动态并行调度**：首次初始化后可按需创建多个 Bot（或通过对话由 Bot 创建/调整其他 Bot）。每个 Bot 拥有独立对话记录、任务队列、`workspace/` 文件目录及 `browser-workspace/` Chromium 资料目录；调度器遵循**单 Bot 串行、跨 Bot 并行**，并行度依据宿主机 CPU 与可用内存自适应调节，资源紧张时优先回收闲置浏览器实例。
- **动态 SVG 与自定义头像**：内置 V2 形象系统支持 **18 种配色 × 12 种 3D 造型 × 2 种材质（`flat` / `volume`）× 16 种眼神表情**，同时支持为 Bot 与群聊上传自定义图片头像，支持状态联动动效、置顶与归档/恢复（归档后保留历史对话与文件并自动停用其定时任务，可随时恢复）。
- **忙时自动排队与快捷插话**：Bot 执行任务期间发送普通消息会自动进入队列并支持随时取消、重排或立即插话发送（桌面端支持 `Ctrl+Enter` / macOS `Command+Enter` 直接发送）。
- **结构化长期记忆与摘要**：支持对话上下文超预算自动摘要与历史检索；支持按 Bot / 群聊作用域保存 `fact`、`preference`、`episodic`、`procedural`、`lesson` 等结构化记忆，支持手动管理、对话自动提炼及周期衰减清理。

### 2. 多协议模型路由、ChatGPT OAuth 与用量统计

- **原生四协议适配与免 Key 订阅认证**：在 Web 端「应用设置 → 模型配置」中管理多组服务商与模型，支持：
  - **OpenAI Responses**（默认）
  - **OpenAI Chat Completions**
  - **Anthropic Messages**
  - **Google Gemini**
  - **ChatGPT OAuth（Plus / Pro）**：支持通过官方 PKCE 浏览器回调授权直接同步与使用账号可用模型，支持令牌自动保活与多账号切换。
- **推理控制、容错与成本可观测**：支持模型探测、上下文长度配置、推理深度（`none` / `minimal` / `low` / `medium` / `high` / `xhigh` / `max`）、每 Bot 独立绑定模型及备用模型降级重试；内置全局与单任务 Token 用量统计（支持今日 / 近 7 天 / 近 30 天 / 全部聚合视图）。

### 3. 多 Bot 群聊与跨 Bot 协作

- **群聊协作（2–64 名成员）**：支持「自由讨论（`discuss`）」与「`@` 点名（`mention`）」两种模式，可配置最大轮次，支持随时暂停、继续或提前终止讨论。
- **单聊跨 Bot 协同**：Bot 可在单聊中调用只读咨询（`ask_other_bot`）向其他 Bot 询问信息，或通过任务委派（`delegate_to_bot`）派发后台任务并获取执行结果。

### 4. 持久浏览器工作区与 CDP 人工接管

- **持久化会话与受控出口代理**：每个 Bot 在 `<data_dir>/bots/<bot_id>/browser-workspace` 与 `browser-downloads` 独立保存 Cookie 与站点状态，默认 `1440 × 810` 视口，配合内置受控公开网页 CONNECT 出口代理与视觉/元素识别执行网页操作。
- **共享同一会话的人机接管**：在右侧「画面」面板随时接管当前工作区浏览器标签页，或接管闲置保留的浏览器会话；支持页面切换、滚动截屏、密码库同源表单安全代填与交互确认卡片，交还控制权后 AI 重新观察页面继续执行。
- **检查点与重启恢复**：动作执行前记录 `assistant_checkpoints` 幂等凭证，服务重启后可恢复未完成任务并避免重复产生副作用。

### 5. 宿主机控制与桌面 H.264 接管

- **三级权限策略**：每个 Bot 独立配置 `host_control`：`standard`（默认，高危与受控操作弹确认卡片审批）、`full`（放行除 Botora 数据目录外的宿主机操作，禁止由聊天内工具直接提升）、`off`（禁用全部宿主机工具）。
- **系统与桌面工具**：提供宿主机状态监控、文件检索与读写编辑、命令执行（Windows PowerShell / Unix `sh`，默认 30s、最长 300s 超时）、后台进程管理（`host_background`）、桌面截图与键鼠/窗口/剪贴板/应用启动工具。
- **低延迟桌面接管**：支持 WebRTC H.264 视频推流与 DataChannel 鼠标指针传输，不支持或不可用时自动降级到 JPEG 差量帧流：

| 平台 | 原生桌面视频 / 控制依赖 |
| --- | --- |
| **Windows** | 运行于已登录桌面会话，需在 `PATH` 提供支持 `ddagrab` 与 `libx264`（可选 NVENC / QSV / AMF 硬编）的 FFmpeg |
| **macOS** | macOS 12+ 且使用 `CGO_ENABLED=1` 构建；在系统设置授予「屏幕录制」与「辅助功能」权限（ScreenCaptureKit + VideoToolbox + CoreGraphics） |
| **Linux X11** | 处于桌面会话（或已授权 Xvfb），保留 `DISPLAY` 与 X 授权，需带 `x11grab` 与 `libx264` 的 FFmpeg 及 XTEST 支持 |
| **Linux Wayland** | 需要支持 ScreenCast / RemoteDesktop 的桌面门户（Portal）、PipeWire、GStreamer `pipewiresrc` 与 FFmpeg |

### 6. 定时任务、扩展生态、工作区文件与附件

- **定时任务（Routines）**：支持 `once`、`interval`、`daily`、`weekly` 四种周期（含 IANA 时区）及 `bot`（模型执行）/ `reminder`（固定站内提醒）两种类型，支持错峰重试与执行历史查看。
- **扩展与规则引擎**：支持接入 `Stdio`、`SSE`、`Streamable HTTP` MCP 服务；支持 `data_dir/skills/<id>/SKILL.md` 管理、对话辅助生成 Skill 草稿、沙盒试运行、安全扫描验证与发布；内置事件规则引擎、Hook 注册表与内部异步事件总线。
- **工作区与附件限制**：
  - Bot 专属 `workspace/` 经 `os.Root` 严格限制路径逃逸，单文件下载上限 **8 MiB**；支持 ≤ **32 KiB** 的 UTF-8 `.txt`/`.md` 文件带版本冲突检测的在线浏览与副本保存；支持通过 `botora workspace-check` 运行无 WASI 的 WebAssembly 模块检查。
  - 单轮聊天输入支持最多 **4 张图片**（单张 ≤ 4 MiB）与 **8 个文件**（单文件 ≤ 8 MiB）；Bot 回复最多附带 **4 个附件**（每个 ≤ 8 MiB）。

---

## 快速开始

### 运行前置要求

- **浏览器**：本机需安装支持标准沙箱的 Google Chrome、Microsoft Edge 或 Chromium（Botora 不会以 `--no-sandbox` 启动浏览器）。
- **源码构建环境**：Go `1.27.4`、Node.js（推荐 `24.x`）与 npm。

### Linux 命令行安装

支持运行 systemd 的 x86-64 和 ARM64 Linux，安装工具需要 `curl`、Python 3 和 OpenSSL 3。从可信的项目源码获取 `install.sh`，并设置官方发布的 64 位十六进制 Ed25519 验签公钥 `BOTORA_UPDATE_PUBLIC_KEY`：

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

脚本自动识别架构，先验证签名清单，再校验归档摘要。可运行 `bash install.sh v1.2.3` 指定发行标签。 [GitHub Releases](https://github.com/yuluo688/Botora/releases)

安装器以普通用户身份运行 Botora，配置 systemd 开机启动，并将数据保存在 `/var/lib/botora`。此部署的二进制由 root 管理，更新时重新运行安装脚本。升级前先停机备份数据。新版本启动失败时，安装脚本会尝试恢复原二进制。在本机打开 `http://127.0.0.1:8787` 完成初始化，远程初始化码可通过 `sudo journalctl -u botora.service` 查看。

主机已有启用的 swap（包括 zram）时会沿用。否则安装器会在 `/var/lib/botora-swap/swapfile` 创建 2 GiB 交换文件，立即启用并配置重启后自动加载。Btrfs 上创建交换文件需要 `btrfs-progs` 6.1 或更新版本。

从源码构建后也可以在仓库根目录运行 `sudo bash deploy/linux/install.sh ./bin/botora`。

### macOS 图形安装

从 GitHub 发布页下载 `botora-macos.dmg`。打开磁盘映像后，将 `Botora.app` 拖入「应用程序」，再双击 Botora。通用安装包支持 Apple 芯片与 Intel 芯片，要求 macOS 12 或更新版本。

应用会启动服务并打开浏览器。可以从菜单栏的 Botora 菜单打开面板、查看首次远程设置需要的初始化码，或退出服务。升级时先退出 Botora，再用新版 DMG 中的应用替换，数据保存在 `~/Library/Application Support/Botora`。

当前构建使用临时签名。通过浏览器下载后，首次打开时 macOS 可能要求在「系统设置 → 隐私与安全性」中确认。

### 方式一：从源码运行开发环境

1. **安装前端依赖并启动前端开发服务器**：

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. **启动后端预览实例**（另开终端）：

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. 打开浏览器访问 **`http://localhost:5173`**（本地开发请勿改用 `127.0.0.1:5173`），按引导设置管理员密码后即可使用。

### 方式二：构建单文件生产二进制

```bash
# 构建前端产物到 internal/httpapi/ui/dist/，并编译 botora 与 rainprobe
make build
```

Windows PowerShell 下：

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
```

首次运行环境体检与启动服务：

```bash
./bin/botora doctor
./bin/botora serve
```

---

## 配置与环境变量

### JSON 配置文件字段

配置文件采用严格解码（`DisallowUnknownFields`，未知字段直接报错），模板见 [deploy/botora.example.json](deploy/botora.example.json)：

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `listen` | `:8787` | 主监听地址，默认接受所有网卡上的 HTTP 请求。可显式绑定回环 IP 或 Tailscale 私网 IP |
| `public_origin` | `http://127.0.0.1:8787` | 本机面板入口。部署反向代理时可显式填写其 HTTPS 源 |
| `allowed_origins` | 空 | 可选的额外受信任浏览器 Origin 列表（支持 `https://`、回环 HTTP、Tailscale 私网 IP 与 `*.ts.net`） |
| `data_dir` | 系统用户数据目录 | SQLite 数据库、加密设置、Bot 工作区与 Chromium 资料根目录 |
| `browser_executable` | 自动探测 | 自定义 Chrome / Edge / Chromium 可执行文件路径 |
| `desktop_video_ip` | 空 | 限制桌面接管 WebRTC ICE 候选地址的指定单播 IP（如 Tailscale 私网 IP，与 Cloudflare TURN 互斥） |
| `login_client_ip_header` | 空 | 在 HTTPS 反代或 Tailscale Serve 场景可用，支持 `X-Forwarded-For` 或 `CF-Connecting-IP` 用于登录限流客户端识别 |
| `tailscale` | 空 | 可选的 Tailscale 接入配置（`mode` 支持 `off` / `client` / `tsnet`）；若不在配置文件中指定，则可在网页端「应用设置 → 远程访问」实时热配置并加密持久化 |
| `remote_access` | 空 | 可选的首次部署访问策略，支持 `local_only`、`require_https`、直连 `listen` 和允许访问的 `origins`。网页保存访问策略后以保存的设置为准 |
| `limits` | 按主机内存选择默认值 | 可按字段覆盖容量上限，例如 `workspace_file_max_bytes`。计量单位与可用字段见 [容量配置](internal/limits/limits.go) |

### 常用运行时环境变量

可用变量见 [.env.example](.env.example)。将需要的变量注入启动 Botora 的进程或服务，程序直接读取进程环境。

- **浏览器与工作区回收**：`BOTORA_BROWSER_IDLE`（默认 `1m`）、`BOTORA_WORKSPACE_IDLE`（按主机内存默认 `3m` 或 `10m`）、`BOTORA_WORKSPACE_IDLE_MAX`
- **桌面 TURN 中继**：`BOTORA_CLOUDFLARE_TURN_KEY_ID`、`BOTORA_CLOUDFLARE_TURN_API_TOKEN`（未设 `desktop_video_ip` 时按需申请 4 小时临时 TURN 凭据）
- **自更新与诊断**：`BOTORA_UPDATE_STARTUP_DELAY`、`BOTORA_UPDATE_CHECK_INTERVAL`、`BOTORA_UPDATE_MANIFEST_URL`、`BOTORA_UPDATE_PUBLIC_KEY`、`BOTORA_UPDATE_GITHUB_API_BASE`、`BOTORA_UPDATE_GITHUB_TOKEN`、`BOTORA_TRACE_TURNS`、`GOMEMLIMIT`
- **模型探针**：`RAINCPA_API_KEY`（供 `cmd/rainprobe` 使用；服务端向 Chromium 与宿主机子进程启动环境时会自动剔除敏感变量）

---

## CLI 与运维命令

- `botora serve [-config <file>] [-open]`：启动 Botora 服务端（`-open` 仅在本地 HTTP 模式自动打开网页）。
- `botora doctor [-config <file>]`：检查系统身份、初始化/校验 SQLite（`v2` 基线）、检测 Chromium 与出口代理可用性。
- `botora backup [-config <file>] -to <dir>`：停机后生成完整数据目录的一致性备份，含 SQLite、附件、浏览器资料和应用密钥。
- `botora workspace-check [-config <file>] -bot <id> -module <wasm> -input <file>`：以普通用户权限运行指定 Bot 工作区内的无 WASI WebAssembly 检查模块。
- `botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [选项]`：在命令行管理 ChatGPT Plus / Pro OAuth 授权登录、凭据导出与服务器迁移导入。
- `botora update [check|download|apply|keygen|sign]`：管理端到端自升级与 Ed25519 Manifest 签名。
- `botora version`：输出构建版本号（`internal/buildinfo.Version`）。
- `rainprobe -config <file> [-key-file <path>] [-timeout 90s]`：针对 OpenAI Responses 兼容接口执行两轮合成工具调用探测。

数据库基线为 `v2`。使用预发布 `v1` 数据时，请先用对应的旧版本停机备份，再为新版配置新数据目录。新版在启动时拒绝打开旧基线，原目录可继续由对应版本使用。

---

## 部署与远程访问

- **访问策略**：默认通过任意可达的 IP 或域名接受 HTTP 请求，使用 `8787` 端口。在「**应用设置 → 远程访问**」可以启用「仅本机访问」、强制远程 HTTPS，或填写允许访问的 IP 与域名。Botora 以普通用户运行。
  - **IP 或域名直连**：默认监听 `8787`。需要另开直连端口时再填写「HTTP 直连监听地址」。要限制访问地址时，在「允许访问的 IP 或域名」每行填写一个带协议和实际访问端口的完整地址。
  - **远程强制 HTTPS**：开启后拒绝远程 HTTP 请求。使用 Tailscale HTTPS 或保留原始 Host 并设置 `X-Forwarded-Proto: https` 的本机 HTTPS 反代。本机 HTTP 入口仍可用于管理。
- **内置 Tailscale 远程访问（Windows / macOS / Linux 支持 Web 端免改配置热接入）**：
  - 在 Web 端「**应用设置 → 远程访问**」（或配置文件 `tailscale` 字段）支持两种模式实时热切换，同时始终保留本机 `127.0.0.1` 访问可用：
    - **本机客户端模式（`client`，推荐）**：自动发现本机 Tailscale 虚拟网卡并支持在 `100.x.y.z` / `*.ts.net` 开启 WireGuard 端到端加密的私网 HTTP 直连，也支持自动配置或复制 `tailscale serve --bg` HTTPS 反代命令，并将私网 IP 动态加入桌面接管 WebRTC ICE 候选白名单。
    - **内置节点模式（`tsnet`）**：无需安装桌面版 Tailscale 客户端，直接作为独立节点加入 Tailnet（支持加密保存 `Auth Key` 或界面弹出一次性浏览器授权链接，默认提供私网 `:80` HTTP，可另行开启 MagicDNS `:443` HTTPS，并将 WebRTC H.264 流量直接桥接至 `tsnet` UDP 虚拟网卡）。
- **反代与系统服务模板**：仓库内置 [Caddyfile.example](deploy/Caddyfile.example) 与 [botora.service.example](deploy/botora.service.example)（已配置 `RestartForceExitStatus=42` 对接更新退出重启流程）。
- **首次初始化**：远程浏览器打开 Botora 后，从启动日志复制一次性初始化码，并在网页设置管理员密码。日志中提供的一次性初始化链接也能直接打开。本机回环地址可以直接初始化。
- **Tailscale / Tunnel 桌面接管**：
  - 若经 Cloudflare Tunnel 或公网反代且无法点对点直连，可配置 `BOTORA_CLOUDFLARE_TURN_KEY_ID` 与 `BOTORA_CLOUDFLARE_TURN_API_TOKEN` 启用中继穿透；手工指定固定出口网卡时也可设置 `desktop_video_ip`。
- **跨平台打包**：发版归档与 Manifest 由 [package-release.py](deploy/package-release.py) 生成。使用 Python 3 和 [许可证声明生成脚本](deploy/third-party-notices.py) 根据发布二进制及前端锁文件生成 `THIRD_PARTY_NOTICES.txt`，随归档和安装包分发。安装包脚本见 [Windows](deploy/windows/build-installer.ps1) 和 [macOS](deploy/macos/build-dmg.py)。Windows 构建脚本默认获取 Inno Setup 7.1.1，商业构建需使用符合 Inno Setup 授权条件的编译器。

### 无桌面服务器通过 IP 初始化

在可信内网运行 `botora serve`，浏览器打开 `http://服务器IP:8787`，输入启动日志中的初始化码并设置管理员密码。HTTP 会明文传输初始化码、密码和会话。将 8787 端口限制在可信来源。跨公网访问时使用 HTTPS 反向代理或 Tailscale 加密连接。

---

## 安全模型

- **鉴权与会话**：单管理员密码采用 Bcrypt 哈希。登录后浏览器使用 `HttpOnly`、`SameSite=Strict` 同源会话 Cookie，HTTPS 请求自动带 `Secure` 标志。登录、变更和控制连接校验 `Origin`，已登录的变更请求同时校验 `X-CSRF-Token`。
- **HTTP 安全响应头**：全站返回 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`X-Frame-Options: DENY` 及严格 CSP（`default-src 'self'; object-src 'none'; frame-ancestors 'none'`）。
- **本机密钥隔离**：`<data_dir>/.application-key` 与 AES-GCM 加密模型 API Key、MCP 敏感 Env/Headers、网站登录密码库与个人密码库（读取设置与密码库接口不回显密码明文，登录表单凭据代填不暴露明文给模型）。
- **AI 工具污点与确认隔离**：网页内容、搜索结果、文件读取、剪贴板、MCP 返回与跨 Bot 消息被标记为不可信污点数据，触发高危或管理类操作时强制通过交互确认卡片征询人工批准。

---

## 相关文档

- [Botora 在线文档与交互预览](https://yuluo688.github.io/Botora/) — 在线体验工作台界面与分步骤图文教程
- [源码架构指南](docs/CODE_GUIDE.md) — 分层架构图、后端包职责、核心调用链与状态机详解
- [开发与协作规范](AGENTS.md) — 本地源码环境、前后端契约、构建测试与工程红线
- [参与贡献](CONTRIBUTING.md)、[行为准则](CODE_OF_CONDUCT.md) 和 [安全问题报告](SECURITY.md)
- [MIT 许可证](LICENSE)。第三方组件依照各自的许可分发。
