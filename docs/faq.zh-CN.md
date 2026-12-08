<p>
  <a href="faq.md">English</a> ·
  <strong>简体中文</strong>
</p>

# 常见问题与排查

## 常规与发行包说明

### GitHub Releases 上已经发布安装包了吗？

请查看 [GitHub Releases](https://github.com/yuluo688/Botora/releases)。如果尚未发布带版本标签的发行包，Windows、macOS 与 Linux 均可在几分钟内直接从源码编译运行，详见[安装指南](installation.zh-CN.md#从源码构建)。

### 各平台与架构在 CI 中的验证范围是什么？

- **Windows `amd64`**：已在 CI 中运行单元测试、`go vet`、前端检查、CLI 冒烟与 Chromium 浏览器 E2E 测试。
- **Linux `amd64`**：已在 CI 中运行单元测试、`go vet`、前端检查与 CLI 冒烟测试。
- **macOS `arm64`**：已在 CI 中运行单元测试、`go vet`、前端检查与 `CGO_ENABLED=1` CLI 冒烟测试。
- **交叉编译目标（`windows-arm64`、`linux-arm64`、`darwin-amd64`）**：已在 CI 完成交叉编译打包，但尚未在 CI 的对应硬件上实际运行。
- **桌面 GUI / H.264 接管**：依赖真实登录的图形桌面会话与系统权限，需在本地物理或桌面环境中手工验证。

### 运行 Botora 需要外接数据库或 Docker 吗？

不需要。Botora 内嵌编译后的 Vue 前端并使用纯 Go SQLite（`modernc.org/sqlite` WAL 模式），单文件即可直接运行，无需安装 PostgreSQL、Redis 或容器环境。

---

## 启动与初始化排查

### 管理面板打不开怎么办？

- **Linux systemd**：运行 `sudo systemctl status botora.service` 与 `sudo journalctl -u botora.service -b -n 80 --no-pager` 查看日志。
- **独立运行**：检查终端是否提示端口被占用（`:8787`），或配置文件存在未知字段（`DisallowUnknownFields`）。确认 `listen`、`public_origin` 与浏览器打开的地址一致。
- **Linux root 下的 Chromium 启动**默认使用 `--no-sandbox`。如果 Bot 显式设置 `no_sandbox: false`，Chromium 可能拒绝启动。下次启动时可省略该参数，使用 Linux root 下的默认值。

### 重启服务后提示重新初始化管理员密码？

检查每次启动使用的操作系统账户、`-config` 路径与 `data_dir` 是否一致。切换运行账户会导致默认数据目录位置改变。

### 启动报 SQLite 数据库版本不匹配？

当前源码使用 SQLite `v2` 基线（`internal/store/schema.go`）。遇到早期预发布 `v1` 数据目录时新版会直接拒绝打开而不会静默破坏旧库；请先使用对应旧版本停机备份，再为新版指定独立的新 `data_dir`。

---

## 远程访问与反向代理问题

### 本机可以打开，但远程设备无法访问？

- **Tailscale 场景**：检查双方设备是否登录同一 Tailnet、ACL 是否允许互访；使用 `https://*.ts.net` 时需在管理后台开启 **MagicDNS** 与 **HTTPS 证书**。
- **自定义域名反代**：核对域名 DNS `A`/`AAAA` 解析、服务器防火墙（开放 `80`/`443` 给 Caddy、对公网屏蔽 `8787`），并在「**应用设置 → 远程访问 → 允许访问的 IP 或域名**」中添加完整 `https://域名`。

### 登录或保存设置返回 `403`（请求来源无效）？

Botora 对变更与登录请求执行严格的 `Origin` 校验，请确认：
1. 浏览器地址栏的协议、域名与非默认端口与 `public_origin`、`allowed_origins` 或面板中配置的允许地址完全一致。
2. 反向代理保留了原始 `Host` 请求头并正确透传 `X-Forwarded-Proto: https`（Caddy 默认满足）。

### Caddy 返回 `502 Bad Gateway`？

在服务器上执行 `curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup`。若无响应，说明 Botora 未启动或监听端口与 Caddy `reverse_proxy` 配置不一致。

---

## 模型与 ChatGPT OAuth

### 模型调用失败或超时？

1. 在「**应用设置 → 模型配置**」确认所选协议与接口真实匹配（`OpenAI Responses` / `OpenAI Chat Completions` / `Anthropic Messages` / `Google Gemini`）。
2. 点击「**测试并拉取模型**」验证接口地址、密钥与模型 ID。
3. 针对 OpenAI Responses 接口兼容性排查，可运行 [`rainprobe`](models.zh-CN.md#模型接口探针rainprobe) 工具探测。

### 如何在无桌面或远程服务器上登录 ChatGPT OAuth？

可直接在远程网页端完成登录：在 **ChatGPT 登录** 中发起授权、打开授权页登录后，将浏览器跳转的 `http://127.0.0.1:.../auth/callback?...` 回调链接粘贴回面板即可。也可通过 SSH 转发 `1455` 端口（`ssh -N -L 1455:127.0.0.1:1455 user@server`）配合网页或 `botora chatgpt-oauth login` 自动回调，或在本机授权后用 `export` / `import` 迁移凭据。详见[模型配置指南](models.zh-CN.md#chatgpt-oauth)。

---

## 浏览器与桌面接管

### 浏览器自动化或接管无法启动？

- 确认运行 Botora 的账户可访问支持沙箱的 Chrome、Microsoft Edge 或 Chromium，或在 `config.json` 中通过 `browser_executable` 显式指定路径。
- 停机后运行 `botora doctor -config <file>`，查看浏览器发现、出口代理启动与浏览器版本诊断信息。
- 确认主机可用内存充足（单个工作区浏览器默认预留 `224 MiB` 内存余量）。

### 桌面接管报错或无法推流 H.264？

- **Windows**：必须在已登录的交互式桌面会话运行（不能在非交互 Session 0 下运行），且 `PATH` 中需包含支持 `ddagrab` 与 `libx264` 的 `ffmpeg`。
- **macOS**：需使用 `CGO_ENABLED=1` 构建，并在「系统设置 → 隐私与安全性」授予「屏幕录制」与「辅助功能」权限。
- **Linux**：需运行于图形 X11（保留 `DISPLAY`、带 `x11grab` 的 `ffmpeg` 与 XTEST）或 Wayland（支持 `ScreenCast`/`RemoteDesktop` 的门户、PipeWire、GStreamer `pipewiresrc` 与 `ffmpeg`）会话。
- **经 Cloudflare Tunnel 或对称 NAT 访问**：配置 `BOTORA_CLOUDFLARE_TURN_KEY_ID` 与 `BOTORA_CLOUDFLARE_TURN_API_TOKEN` 启用中继穿透，或在直连私网场景配置 `desktop_video_ip`。
