# 配置与 CLI 参考

Botora 支持开箱即用的默认配置（`botora serve`），也可通过 `-config <路径>` 指定严格校验的 JSON 配置文件。

## JSON 配置字段

配置文件启用 `DisallowUnknownFields` 严格解码，未知字段会在启动时直接报错。配置模板见 [`deploy/botora.example.json`](https://github.com/yuluo688/Botora/blob/master/deploy/botora.example.json)。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `listen` | `:8787` | 主监听地址（`:端口`、回环 IP 或 Tailscale 私网 IP） |
| `public_origin` | `http://127.0.0.1:8787` | 本机面板入口或公网 HTTPS 反代对外访问源 |
| `allowed_origins` | 空 | 额外受信任的浏览器 `Origin` 列表（`https://`、回环 HTTP、Tailscale IP、`*.ts.net`） |
| `data_dir` | 系统数据目录 | `botora.sqlite`、`.application-key`、附件、工作区与浏览器资料根目录 |
| `browser_executable` | 自动探测 | 自定义 Chrome、Edge 或 Chromium 可执行文件路径 |
| `desktop_video_ip` | 空 | 固定桌面 WebRTC ICE 候选 IP（与 Cloudflare TURN 互斥） |
| `login_client_ip_header` | 空 | HTTPS 反代场景可选的 `X-Forwarded-For` 或 `CF-Connecting-IP`（用于登录限流） |
| `tailscale` | 空 | 初始 Tailscale 配置（`mode`：`off` / `client` / `tsnet`）；省略时可在网页热配置 |
| `remote_access` | 空 | 初始远程访问策略（`local_only`、`require_https`、`listen`、`origins`）；网页保存后以面板为准 |
| `limits` | 标准默认上限 | 容量覆盖与 `resource_aware` 内存自适应缩放 |

## 容量限制配置（`limits`）{#limits}

Botora 默认采用适合 2 核 2 GiB 主机的流式传输安全上限。开启 `"limits": { "resource_aware": true }` 后，系统会在 `< 2 GiB` 与 `>= 8 GiB` 主机上自动缩放部分字段；也可逐项覆盖（完整 27 项字段见 [`internal/limits/limits.go`](https://github.com/yuluo688/Botora/blob/master/internal/limits/limits.go)）：

| JSON 字段 | 标准默认值 | `< 2 GiB`（`resource_aware`） | `>= 8 GiB`（`resource_aware`） |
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

## 环境变量

参考 [`.env.example`](https://github.com/yuluo688/Botora/blob/master/.env.example)。敏感部署变量（`RAINCPA_API_KEY`、`BOTORA_MODEL_API_KEY`、`BOTORA_UPDATE_GITHUB_TOKEN`）会在派生 Chromium 或宿主机子进程前自动剥离。

- **浏览器与工作区回收**：`BOTORA_BROWSER_IDLE`（默认 `1m`）、`BOTORA_WORKSPACE_IDLE`（≤ 4 GiB 内存默认 `3m`，其余 `10m`）、`BOTORA_WORKSPACE_IDLE_MAX`
- **Cloudflare TURN 中继**：`BOTORA_CLOUDFLARE_TURN_KEY_ID`、`BOTORA_CLOUDFLARE_TURN_API_TOKEN`
- **自更新与诊断**：`BOTORA_UPDATE_PUBLIC_KEY`、`BOTORA_UPDATE_MANIFEST_URL`、`BOTORA_UPDATE_STARTUP_DELAY`、`BOTORA_UPDATE_CHECK_INTERVAL`、`BOTORA_UPDATE_GITHUB_API_BASE`、`BOTORA_UPDATE_GITHUB_TOKEN`、`BOTORA_TRACE_TURNS`、`GOMEMLIMIT`
- **探针工具**：`RAINCPA_API_KEY`

## CLI 子命令

- `botora serve [-config <file>] [-open]`：启动服务（`-open` 仅在本地回环 HTTP 模式下自动打开浏览器）。
- `botora doctor [-config <file>]`：检查运行身份、初始化/校验 SQLite `v2`、探测 Chromium 与出口代理。
- `botora backup [-config <file>] -to <dir>`：停机后生成 SQLite、`.application-key`、附件、工作区与浏览器资料的一致性备份。
- 使用 `botora workspace-check [-config <file>] -bot <id> -module <wasm> -input <file>` 在指定 Bot 工作区运行无 WASI 的 Wasm 检查模块。
- `botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [选项]`：在命令行管理 ChatGPT Plus / Pro OAuth 账号与迁移。
- `botora update <check|download|apply|keygen|sign> [选项]`：检查、下载并应用 Ed25519 签名更新，或生成/签名清单。
- `botora version`：输出构建版本号。
- `rainprobe [-config deploy/rainprobe.example.json] [-key-file <path>] [-timeout 90s]`：针对 OpenAI Responses 接口执行两轮合成工具调用探测。
