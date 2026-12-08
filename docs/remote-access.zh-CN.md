<p>
  <a href="remote-access.md">English</a> ·
  <strong>简体中文</strong>
</p>

# 远程访问与桌面接管

Botora 在桌面端与移动端浏览器中均提供完整适配。你可以仅限本机访问，也可以通过 Tailscale 私网或 HTTPS 反向代理安全地跨设备使用。

## 首次访问与无桌面初始化

- **本机使用**：直接打开 `http://127.0.0.1:8787` 设置管理员密码。
- **Linux 一键安装**：打开安装结束时显示的公网初始化链接，设置管理员密码。若云服务商使用安全组，也需放行 TCP `8787` 入站。
- **通过 SSH 访问无桌面服务器**：从本地终端建立 SSH 端口转发，然后在浏览器打开 `http://127.0.0.1:8787`：

  ```bash
  ssh -N -L 127.0.0.1:8787:127.0.0.1:8787 deploy@server.example.com
  ```

  然后在本地浏览器打开 `http://127.0.0.1:8787` 完成初始化。
- **从已配置的远程地址初始化**：使用启动日志输出的一次性初始化码或 `/#setup=<token>` 链接（Linux 查看 `sudo journalctl -u botora.service -b`，macOS 安装版可在菜单栏点击「远程初始化码」）。

> **明文 HTTP 风险提示：** 通过普通 HTTP 远程访问会明文传输初始化码、管理员密码与会话 Cookie。请使用防火墙限制 `8787` 端口入站来源，或改用 SSH 转发、Tailscale HTTPS 或 TLS 反向代理。

---

## 访问策略配置

可在网页端「**应用设置 → 远程访问**」随时调整（或在配置文件 `remote_access` 中设定初始值）：

- **仅本机访问（`local_only`）**：仅放行本机回环地址。
- **远程强制 HTTPS（`require_https`）**：拒绝非 HTTPS 的远程请求，同时保留本机 `127.0.0.1` 管理入口。
- **允许访问的 IP 或域名（`origins`）**：填写完整 `协议://主机[:端口]` 列表，严格校验请求 `Origin`。
- **HTTP 直连监听地址（`listen`）**：在允许远程 HTTP 时可额外指定绑定网卡的 `IP:端口`。

---

## 通过 Tailscale 私网访问

Botora 在「**应用设置 → 远程访问**」（或配置文件 `tailscale` 字段）支持免重启热切换以下两种模式：

### 模式一：本机 Tailscale 客户端（`client`，推荐）

复用 Windows / macOS / Linux 主机上已安装并登录的 Tailscale 客户端：

1. 在 Tailnet 管理后台开启 **MagicDNS** 与 **HTTPS 证书**。
2. 在「**应用设置 → 远程访问**」关闭「仅本机访问」，选择「**本机 Tailscale 客户端（推荐）**」。
3. 开启「自动配置 Tailscale Serve (HTTPS)」（若提示需手动授权，按页面提示执行生成的 `tailscale serve` 命令），点击「**保存并应用**」。
4. 从同一 Tailnet 下的另一台设备打开「可用远程访问地址」中的 `https://…ts.net` 链接；确认连通后可进一步开启「远程强制 HTTPS」。

启用后，Botora 会自动将本机 Tailscale 私网 IP 加入桌面接管 WebRTC ICE 候选列表。

### 模式二：内置 `tsnet` 节点（`tsnet`，免装客户端）

无需在宿主机安装桌面版 Tailscale，由 Botora 作为独立节点直接加入 Tailnet：

1. 选择「**内置 tsnet 节点（免装客户端）**」，填写节点名（默认 `botora`）并开启 **MagicDNS HTTPS (:443)**。
2. 填写 Tailnet Auth Key，或保存后打开页面生成的浏览器授权链接完成节点认证。
3. 运行后，桌面接管 WebRTC 视频流量将直接桥接至 `tsnet` 虚拟网卡。

---

## 使用独立域名配置 HTTPS 反向代理（Caddy 示例）

建议让 Botora 仅监听回环地址（`"listen": "127.0.0.1:8787"`），由同机 Caddy 终结 `80` / `443` 端口的 TLS 流量：

1. 配置 Botora 允许 `botora.example.com`：
   - **安装器管理的服务**：在本机面板进入「**应用设置 → 远程访问**」，关闭「仅本机访问」，在「允许访问的 IP 或域名」添加 `https://botora.example.com`，开启「远程强制 HTTPS」并保存；同时用防火墙拦截公网对 `8787` 端口的直连。
   - **自行启动的二进制**：在 `config.json` 中保持 `"listen": "127.0.0.1:8787"`，将 `"public_origin"` 设为 `"https://botora.example.com"`（若需在反代后启用按客户端真实 IP 登录限流，可设 `"login_client_ip_header": "X-Forwarded-For"`）。
2. 在 `/etc/caddy/Caddyfile` 添加配置（参考 [`deploy/Caddyfile.example`](../deploy/Caddyfile.example)）：

   ```text
   botora.example.com {
       reverse_proxy 127.0.0.1:8787
   }
   ```

   Caddy 默认会保留原始 `Host` 并转发 `X-Forwarded-Proto: https`。

3. 校验并重载 Caddy：

   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
   sudo systemctl reload caddy
   ```

---

## 宿主机桌面接管与推流依赖

Botora 通过 **WebRTC H.264** 与 DataChannel 传输实时桌面画面及光标位置；当 H.264 采集或编码条件不满足时，会自动降级为 **JPEG 差量帧流**。

### 各平台原生依赖要求

| 平台 | 运行与编码要求 |
| --- | --- |
| **Windows** | 运行于已登录的交互式桌面会话；`PATH` 中需有支持 `ddagrab` 与 `libx264` 的 `ffmpeg`（若存在 `h264_nvenc`、`h264_qsv`、`h264_amf` 会自动优先使用） |
| **macOS 12+** | 需使用 `CGO_ENABLED=1` 编译（ScreenCaptureKit + VideoToolbox + CoreGraphics）；在系统设置授予「屏幕录制」与「辅助功能」权限 |
| **Linux X11** | 活跃 X11 会话（或已授权 Xvfb），保留 `DISPLAY` 与 X 授权；`ffmpeg` 需支持 `x11grab` 与 `libx264`（可选 `h264_vaapi` / `h264_nvenc`）并启用 XTEST；JPEG 降级依赖 `ffmpeg`、`scrot`、`import` 或 `gnome-screenshot` |
| **Linux Wayland** | 需支持 `ScreenCast` / `RemoteDesktop` 的桌面门户（Portal）、PipeWire、GStreamer（带 `pipewiresrc` 插件的 `gst-launch-1.0`）以及 `ffmpeg` |

### 穿透与公网隧道下的 WebRTC 配置

- **Cloudflare TURN 中继**：在 Cloudflare Tunnel 或对称 NAT 无法点对点直连时，配置环境变量 `BOTORA_CLOUDFLARE_TURN_KEY_ID` 与 `BOTORA_CLOUDFLARE_TURN_API_TOKEN`，系统将按需申请 4 小时临时 TURN 凭据。
- **固定出口网卡 IP（`desktop_video_ip`）**：也可在 `config.json` 中显式设置 `desktop_video_ip` 锁定单播候选 IP（与 Cloudflare TURN 互斥）。
