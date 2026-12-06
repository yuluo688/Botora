<p>
  <a href="configuration.md">English</a> ·
  <strong>简体中文</strong>
</p>

# 配置、容量限制与 CLI 参考

Botora 支持零配置直接启动（`botora serve`），也可通过 `-config <路径>` 传入 JSON 配置文件。

## JSON 配置文件字段

配置文件启用严格解码（`DisallowUnknownFields`，出现任何未知字段会拒绝启动）。基础模板见 [`deploy/botora.example.json`](../deploy/botora.example.json)。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `listen` | `:8787` | 主监听地址（`:端口`、回环 IP 或 Tailscale 私网 IP） |
| `public_origin` | `http://127.0.0.1:8787` | 本机管理面板入口，或公网 HTTPS 反向代理对外访问源 |
| `allowed_origins` | 空 | 额外受信任的浏览器 `Origin` 列表（支持 `https://`、回环 HTTP、Tailscale IP 与 `*.ts.net`） |
| `data_dir` | 系统默认目录 | 存放 `botora.sqlite`、`.application-key`、附件、Bot 工作区与浏览器资料的根目录 |
| `browser_executable` | 自动探测 | 自定义 Chrome / Microsoft Edge / Chromium 可执行文件路径 |
| `desktop_video_ip` | 空 | 将桌面接管 WebRTC ICE 候选锁定为指定单播 IP（与 Cloudflare TURN 互斥） |
| `login_client_ip_header` | 空 | HTTPS 反代或 Tailscale Serve 场景下用于登录限流识别的源 IP 请求头（`X-Forwarded-For` 或 `CF-Connecting-IP`） |
| `tailscale` | 空 | 初始 Tailscale 配置（`mode` 支持 `off` / `client` / `tsnet`）；若未在配置文件指定，可在网页端热配置并加密存储 |
| `remote_access` | 空 | 首次部署访问策略（`local_only`、`require_https`、直连 `listen`、`origins`）；在网页保存后以面板设置优先 |
| `limits` | 标准默认上限 | 可选的容量覆盖与 `resource_aware` 按内存自适应缩放（见 [`internal/limits/limits.go`](../internal/limits/limits.go)） |

## 容量限制配置（`limits`）

Botora 默认采用流式磁盘处理并设定了在 2 核 2 GiB 主机上也可安全运行的默认上限。若在 JSON 配置中开启 `"limits": { "resource_aware": true }`，系统会在 `< 2 GiB` 内存主机上自动收紧部分上限、在 `>= 8 GiB` 主机上适当放宽上限；也可按字段单独覆盖：

| JSON 字段名 | 标准默认值 | `< 2 GiB`（`resource_aware`） | `>= 8 GiB`（`resource_aware`） |
| --- | --- | --- | --- |
| `chat_input_file_max_bytes` | `128 MiB` | `64 MiB` | `128 MiB` |
| `chat_input_file_max_count` | `20` | `20` | `20` |
| `chat_input_image_max_bytes` | `16 MiB` | `8 MiB` | `16 MiB` |
| `chat_input_image_max_count` | `10` | `10` | `10` |
| `chat_message_max_total_bytes` | `512 MiB` | `256 MiB` | `1 GiB` |
| `workspace_file_max_bytes` | `2 GiB` | `1 GiB` | `4 GiB` |
| `workspace_text_editor_max_bytes` | `4 MiB` | `2 MiB` | `8 MiB` |
| `bot_attachment_max_bytes` | `256 MiB` | `128 MiB` | `256 MiB` |
| `bot_turn_attachment_total_bytes` | `512 MiB` | `256 MiB` | `1 GiB` |
| `bot_attachment_max_count` | `10` | `10` | `10` |
| `browser_download_attachment_max_bytes` | `256 MiB` | `128 MiB` | `256 MiB` |
| `browser_recording_max_bytes` | `256 MiB` | `128 MiB` | `256 MiB` |
| `screenshot_max_bytes` | `16 MiB` | `16 MiB` | `16 MiB` |
| `host_read_max_bytes` | `128 KiB` | `128 KiB` | `128 KiB` |
| `host_write_max_bytes` | `4 MiB` | `2 MiB` | `4 MiB` |
| `host_edit_max_bytes` | `32 MiB` | `8 MiB` | `64 MiB` |
| `attachment_text_preview_bytes` | `32 KiB` | `32 KiB` | `32 KiB` |
| `attachment_text_preview_total_bytes` | `128 KiB` | `128 KiB` | `128 KiB` |

> 所有字节字段须填写正整数字节数（例如 `134217728` 代表 128 MiB）。全部 27 项可调字段见 [`internal/limits/limits.go`](../internal/limits/limits.go)。

## 运行时环境变量

参考 [`.env.example`](../.env.example)。Botora 直接读取进程环境变量，并在启动 Chromium 或宿主机子进程前自动剔除敏感部署变量（`RAINCPA_API_KEY`、`BOTORA_MODEL_API_KEY`、`BOTORA_UPDATE_GITHUB_TOKEN`）。

- **浏览器与工作区空闲回收**：
  - `BOTORA_BROWSER_IDLE` — 浏览器空闲回收时间（默认 `1m`）。
  - `BOTORA_WORKSPACE_IDLE` — 持久化工作区浏览器空闲回收时间（≤ 4 GiB 内存主机默认 `3m`，其余主机 `10m`）。
  - `BOTORA_WORKSPACE_IDLE_MAX` — 最多保留的空闲工作区浏览器实例数。
- **桌面 WebRTC TURN 中继**：
  - `BOTORA_CLOUDFLARE_TURN_KEY_ID`、`BOTORA_CLOUDFLARE_TURN_API_TOKEN` — 未设置 `desktop_video_ip` 时按需申请 4 小时临时 Cloudflare TURN 凭据。
- **自更新与诊断**：
  - `BOTORA_UPDATE_PUBLIC_KEY` — 可选覆盖的 64 位十六进制 Ed25519 自更新验签公钥（官方发行二进制已默认内置）。
  - `BOTORA_UPDATE_MANIFEST_URL` — 覆盖更新清单 HTTPS 地址。
  - `BOTORA_UPDATE_STARTUP_DELAY`、`BOTORA_UPDATE_CHECK_INTERVAL` — 后台更新检查启动延迟与轮询周期。
  - `BOTORA_UPDATE_GITHUB_API_BASE`、`BOTORA_UPDATE_GITHUB_TOKEN` — 私有仓库更新检查所需 API 地址与 Token。
  - `BOTORA_TRACE_TURNS` — 设为非空以输出更详细的对话轮次追踪日志。
  - `GOMEMLIMIT` — 覆盖 Go 软堆内存上限（未设置时默认取物理内存的 1/4，并限制在 `128 MiB` 至 `4 GiB` 之间，为并发 Chromium 预留内存）。
- **探针 CLI**：
  - `RAINCPA_API_KEY` — 未传入 `-key-file` 时供 `cmd/rainprobe` 读取。

---

## 默认数据目录

未在配置中指定 `data_dir` 时，默认数据目录随安装方式和运行用户确定：

| 安装方式 | 默认 `data_dir` |
| --- | --- |
| **Windows** | `%LOCALAPPDATA%\Botora` |
| **macOS** | `~/Library/Application Support/Botora` |
| **Linux（普通用户）** | `$XDG_DATA_HOME/botora`，未设置时为 `~/.local/share/botora` |
| **Linux systemd 安装脚本** | `/var/lib/botora` |

该目录保存 `botora.sqlite`（WAL 模式，Schema 基线 `v2`）、`.application-key`、`.botora.lock`、上传附件、各 Bot 的 `workspace/` 目录与 `bots/<bot_id>/browser-workspace/` 浏览器资料。

---

## CLI 与运维命令

- **`botora serve [-config <file>] [-open]`**
  启动 Botora 服务端；当 `public_origin` 为本地回环 HTTP 时，`-open` 会自动打开浏览器面板。
- **`botora doctor [-config <file>]`**
  检查 OS/架构、运行用户与 `data_dir`，校验/初始化 SQLite（`v2`），并检测 Chromium、出口代理与浏览器启动版本。
- **`botora backup [-config <file>] -to <dir>`**
  创建数据目录的一致性离线备份（包含 `botora.sqlite`、`.application-key`、附件、工作区与浏览器资料）。执行前请先停止运行中的 Botora；`<dir>` 必须位于 `data_dir` 之外，其父目录须已存在且目标目录本身尚未创建。
- **`botora workspace-check [-config <file>] -bot <id> -module <wasm> -input <file>`**
  以普通用户身份在指定 Bot 工作区内运行无 WASI 的 WebAssembly 检查模块（`tetratelabs/wazero`）。
- **`botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [选项]`**
  通过命令行管理 ChatGPT Plus / Pro OAuth 账号授权与凭据导出/导入（见[模型配置指南](models.zh-CN.md#chatgpt-oauth)）。
- **`botora update <check|download|apply|keygen|sign> [选项]`**
  管理 Ed25519 签名验证的自更新流程（`-channel stable|beta`、`-mirror`、`-manifest-url`、`-yes`、`-skip-backup`），或执行密钥生成与清单签名（`keygen`、`sign`）。
- **`botora version`**（或 `--version`）
  输出当前构建的 `buildinfo.Version`。
- **`rainprobe [-config deploy/rainprobe.example.json] [-key-file <path>] [-timeout 90s]`**
  对 OpenAI Responses 兼容接口执行两轮合成工具调用探测。

---

## 备份与恢复流程

### 创建离线备份

1. **停止 Botora**：
   - **Windows / macOS**：在托盘或菜单栏选择「退出 Botora」。
   - **Linux systemd**：运行 `sudo systemctl stop botora.service`。
   - **独立终端进程**：在终端按 `Ctrl+C`。
2. **执行 `botora backup`**：

**Linux systemd**：

```bash
sudo install -d -m 0700 -o botora -g botora /var/lib/botora-backups
backup="/var/lib/botora-backups/$(date +%Y%m%d-%H%M%S)"
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora backup -to "$backup"
sudo systemctl start botora.service
```

**Windows 安装包（PowerShell）**：

```powershell
& "$env:LOCALAPPDATA\Programs\Botora\botora.exe" backup -to "$env:USERPROFILE\botora-backup-01"
```

**macOS 应用包**：

```bash
"/Applications/Botora.app/Contents/MacOS/botora" backup -to "$HOME/botora-backup-01"
```

**独立二进制**：

```bash
./bin/botora backup -config ./config.json -to ./botora-backup-01
```

### 从备份恢复

1. 确认备份目录完整包含 `botora.sqlite` 与 `.application-key`，并准备匹配 `v2` 数据基线的 Botora 可执行文件。
2. 停止当前服务并将原有 `data_dir` 重命名保留作为本地安全副本。
3. 将备份目录整体复制到原 `data_dir` 位置，核对运行账户读写权限（Linux systemd 默认为 `botora:botora`），然后启动服务。
4. 使用原管理员密码登录，核对模型配置、Bot 对话历史和工作区文件是否恢复正常。

> **安全提示：** 备份目录包含 `.application-key` 与持久化浏览器 Cookie，请将备份存放在权限严格受限的位置。
