# 远程访问

通过 Tailscale 私网或 HTTPS 反向代理，在电脑、手机或远程工作站安全访问 Botora。

## 首次访问与无桌面初始化 {#first-access}

- **在运行 Botora 的设备上**：直接打开 `http://127.0.0.1:8787` 设置管理员密码。
- **Linux 一键安装**：打开安装结束时显示的公网初始化链接，设置管理员密码。若云服务商使用安全组，也需放行 TCP `8787` 入站。
- **通过 SSH 访问无桌面服务器**：从本地终端建立 SSH 端口转发，然后在浏览器打开 `http://127.0.0.1:8787`：

  ```bash
  ssh -N -L 127.0.0.1:8787:127.0.0.1:8787 deploy@server.example.com
  ```

- **从已配置好的远程地址初始化**：复制启动日志输出的一次性初始化码或 `/#setup=<token>` 链接（Linux 运行 `sudo journalctl -u botora.service -b`，macOS 可在菜单栏选择「远程初始化码」）。

> **安全提醒：** 普通 HTTP 会明文传输初始化码、管理员密码与会话 Cookie。请限制 `:8787` 访问来源，或通过 SSH 转发、Tailscale HTTPS 与 TLS 反向代理访问。

---

## 访问策略

在「**应用设置 → 远程访问**」实时配置（或通过配置文件 `remote_access` 预设）：

- **仅本机访问（`local_only`）**：仅允许回环地址访问。
- **远程强制 HTTPS（`require_https`）**：拒绝远程 HTTP 请求，同时保留 `127.0.0.1` 管理入口。
- **允许访问的 IP 或域名（`origins`）**：完整受信任 Origin 列表（`https://host[:port]` 或允许的 HTTP 地址）。
- **HTTP 直连监听地址（`listen`）**：开启远程 HTTP 时可选的附加网卡监听地址。

---

## 通过 Tailscale 私网访问 {#tailscale}

访问设备须加入同一 Tailnet 并具备访问目标主机的权限。

1. 在本机面板进入「**应用设置 → 远程访问**」，关闭「仅本机访问」。
2. 在 Tailnet 管理后台启用 **MagicDNS** 与 **HTTPS 证书**，选择接入模式：
   - **本机 Tailscale 客户端（`client`，推荐）**：复用主机已安装并登录的 Tailscale。开启「自动配置 Tailscale Serve (HTTPS)」（必要时按页面提示执行生成的 `tailscale serve` 命令）。
   - **内置 `tsnet` 节点（`tsnet`，免装客户端）**：由 Botora 作为独立节点直接加入 Tailnet。填写节点名称（默认 `botora`），开启 **MagicDNS HTTPS (:443)**，填入 Tailnet Auth Key 或在保存后打开页面授权链接。
3. 点击「**保存并应用**」，在其他登录同一 Tailnet 的设备上打开「可用远程访问地址」中的 `https://…ts.net`，确认连通后可开启「远程强制 HTTPS」。

---

## 使用独立域名配置 HTTPS 反向代理（Caddy 示例）{#public-https}

将 Botora 监听保持在回环地址（`127.0.0.1:8787`），由 Caddy 负责 `80` / `443` 端口的 TLS 终结（[仓库 Caddy 模板](https://github.com/yuluo688/Botora/blob/master/deploy/Caddyfile.example)）：

1. 配置允许 `https://botora.example.com`：
   - **安装器部署**：在本机「**应用设置 → 远程访问**」关闭「仅本机访问」，将 `https://botora.example.com` 添加到「允许访问的 IP 或域名」，并开启「远程强制 HTTPS」。用防火墙封锁 `8787` 公网入站访问。
   - **独立二进制**：保持 `"listen": "127.0.0.1:8787"`，设置 `"public_origin": "https://botora.example.com"`（如需登录限流识别真实客户 IP，可加设 `"login_client_ip_header": "X-Forwarded-For"`）。
2. 在 `/etc/caddy/Caddyfile` 添加配置：

   ```text
   botora.example.com {
       reverse_proxy 127.0.0.1:8787
   }
   ```

3. 校验并重载 Caddy：

   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
   sudo systemctl reload caddy
   ```

---

## 穿透与隧道环境下的桌面推流 {#turn}

- **Cloudflare TURN 中继**：在 Cloudflare Tunnel 或对称 NAT 阻断 WebRTC UDP 直连时，配置 `BOTORA_CLOUDFLARE_TURN_KEY_ID` 与 `BOTORA_CLOUDFLARE_TURN_API_TOKEN`，系统将按需申请 4 小时临时 TURN 凭据。
- **固定候选网卡 IP（`desktop_video_ip`）**：也可在 `config.json` 指定固定单播 IP 限制 ICE 候选地址（与 Cloudflare TURN 互斥）。
