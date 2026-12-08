# 常见问题与排查

## 发行包与平台状态

### 已经有预编译安装包了吗？

发布版本标签后会上传资产至 [GitHub Releases](https://github.com/yuluo688/Botora/releases)。当前尚未发布标签版本时，或需要最新源码构建时，可参考[从源码构建](./installation#source)。

### 哪些平台和架构在 CI 中经过了验证？

- **Windows `amd64`**：已在 CI 运行单元测试、`go vet`、前端检查、CLI 冒烟与 Chromium 浏览器 E2E 测试。
- **Linux `amd64`**：已在 CI 运行单元测试、`go vet`、前端检查与 CLI 冒烟测试。
- **macOS `arm64`**：已在 CI 运行单元测试、`go vet`、前端检查与 `CGO_ENABLED=1` CLI 冒烟测试。
- **交叉编译目标（`windows-arm64`、`linux-arm64`、`darwin-amd64`）**：已在 CI 完成交叉编译，尚未在 CI 的对应目标硬件上执行。
- **桌面 GUI 与 H.264 接管**：依赖真实图形会话与系统权限，需在桌面实机环境中手工验证。

### 需要安装 Docker、PostgreSQL 或 Redis 吗？

不需要。Botora 将编译后的 Vue 界面嵌入单个可执行文件，并使用纯 Go SQLite（`modernc.org/sqlite` WAL 模式）持久化数据。

---

## 常见故障排查

| 现象 | 排查要点 |
| --- | --- |
| **管理面板打不开** | Linux 先查看 `systemctl status botora.service` 与 `journalctl -u botora.service -b -n 80`。独立运行需检查 `:8787` 端口冲突和配置文件未知字段。 |
| **本机正常，远程打不开** | 检查 Tailnet ACL、MagicDNS / HTTPS 证书、域名 DNS、Caddy 与防火墙（`80`/`443` 放行，公网屏蔽 `8787`），并在「**应用设置 → 远程访问**」核对允许地址。 |
| **登录或保存设置报 `403`** | 确保浏览器地址栏的协议、域名、非默认端口与 `public_origin`、`allowed_origins` 或面板设置完全一致，且反代保留了 `Host` 与 `X-Forwarded-Proto: https`。 |
| **Caddy 返回 `502`** | 在主机执行 `curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup` 确认 Botora 服务处于监听状态且端口与反代配置一致。 |
| **重启后提示重新初始化** | 确认运行服务的系统用户、`-config` 参数与 `data_dir` 均指向原位置。 |
| **模型调用失败** | 在「**模型配置**」核对接口协议（`responses` / `chat_completions` / `anthropic` / `gemini`）、API 地址、密钥与模型 ID。OpenAI Responses 兼容接口可用 [`rainprobe`](./models#rainprobe) 探测。 |
| **浏览器无法启动** | 确认服务运行账户可调用支持沙箱的 Chrome、Edge 或 Chromium，或在 `config.json` 设置 `browser_executable`。停机后运行 `botora doctor` 排查。 |
| **桌面接管失败或黑屏** | 检查[浏览器与宿主机控制](./host-control#desktop-streaming)对应的平台要求（交互式桌面会话、FFmpeg/`ddagrab`、macOS 权限、Linux X11/Wayland Portal + PipeWire + GStreamer）。在 Cloudflare Tunnel 或严格 NAT 后方，请配置 Cloudflare TURN 环境变量或 `desktop_video_ip`。 |

### 如何在无桌面或远程服务器完成 ChatGPT OAuth 登录？

可直接在远程网页端发起 **ChatGPT 登录** 授权，并在浏览器登录后将跳转的 `http://127.0.0.1:.../auth/callback?...` 回调链接粘贴回面板完成连接；也可在本地终端通过 SSH 转发 `1455` 端口（`ssh -N -L 1455:127.0.0.1:1455 user@server`）配合 `botora chatgpt-oauth login`，或在本机授权后使用 `export` / `import` 迁移凭据。详见[模型与提供商](./models#chatgpt-oauth)。
