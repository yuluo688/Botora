<p>
  <strong>English</strong> ·
  <a href="remote-access.zh-CN.md">简体中文</a>
</p>

# Remote Access & Desktop Control

Botora adapts cleanly across desktop and mobile browsers. You can keep access strictly local, connect privately over Tailscale, or expose the panel behind an HTTPS reverse proxy.

## First Access & Headless Initialization

- **On the host machine**: Open `http://127.0.0.1:8787` to set the administrator password.
- **Linux one-click install**: Open the public setup link printed by the installer to set the administrator password. If you use a cloud security group, allow inbound TCP `8787` there as well.
- **Over SSH on a headless server**: Forward port `8787` from your workstation, then open `http://127.0.0.1:8787`:

  ```bash
  ssh -N -L 127.0.0.1:8787:127.0.0.1:8787 deploy@server.example.com
  ```

  Then open `http://127.0.0.1:8787` in your local browser.
- **From a preconfigured remote address**: Copy the one-time setup token or `/#setup=<token>` link printed in the startup logs (`sudo journalctl -u botora.service -b` on Linux, or **Remote Setup Code** in the macOS menu bar app).

> **Plain HTTP warning:** Accessing Botora over plain HTTP transmits the setup token, password, and session cookie in cleartext. Restrict port `8787` to trusted sources or use SSH forwarding, Tailscale HTTPS, or a TLS reverse proxy.

---

## Access Policies

Configure access policies in **Application Settings → Remote Access** (or seed initially via `remote_access` in `config.json`):

- **Localhost Only (`local_only`)**: Rejects remote origins and keeps access bound to local loopback.
- **Require HTTPS for Remote Access (`require_https`)**: Rejects non-HTTPS remote requests while keeping local `127.0.0.1` management available.
- **Allowed IPs or Domains (`origins`)**: Explicit list of full allowed origins (`scheme://host[:port]`) checked against `Origin` headers.
- **HTTP Direct Listen (`listen`)**: Optional extra LAN/interface `IP:port` HTTP listener when remote HTTP is explicitly allowed.

---

## Private Access with Tailscale

Botora supports live, config-free Tailscale hot-configuration under **Application Settings → Remote Access** (or via `tailscale` in `config.json`):

### Mode 1: Local Tailscale Client (`client`, Recommended)

Reuses an installed and signed-in Tailscale app on Windows, macOS, or Linux:

1. Enable **MagicDNS** and **HTTPS certificates** in your Tailnet admin console.
2. In **Application Settings → Remote Access**, turn off **Localhost Only** and choose **Local Tailscale Client (Recommended)**.
3. Enable **Auto-configure Tailscale Serve (HTTPS)** (or run the generated `tailscale serve` command if prompted), then click **Save & Apply**.
4. Open the `https://…ts.net` URL shown under **Available Remote URLs** from another device on your Tailnet, then optionally enable **Require HTTPS for Remote Access**.

Botora automatically adds your Tailscale private IP to WebRTC desktop takeover ICE candidates when active.

### Mode 2: Embedded `tsnet` Node (`tsnet`, Clientless)

Joins your Tailnet directly as a standalone node without installing the Tailscale desktop client:

1. Select **Embedded tsnet Node (Clientless)**, set a node hostname (default `botora`), and enable **MagicDNS HTTPS (:443)**.
2. Provide a Tailnet Auth Key or click **Save & Apply** and open the generated interactive login URL.
3. Once running, desktop takeover WebRTC traffic bridges directly over the `tsnet` UDP interface.

---

## HTTPS Reverse Proxy (Caddy Example)

Keep Botora bound to loopback (`"listen": "127.0.0.1:8787"`) and terminate TLS at Caddy (`80`/`443`):

1. Configure Botora for your domain `botora.example.com`:
   - **Installer-managed service**: In the local panel under **Application Settings → Remote Access**, disable **Localhost Only**, add `https://botora.example.com` to **Allowed IPs or Domains**, and enable **Require HTTPS for Remote Access**. Block public inbound access to `8787`.
   - **Standalone binary**: Set `"listen": "127.0.0.1:8787"` and `"public_origin": "https://botora.example.com"` in `config.json` (plus `"login_client_ip_header": "X-Forwarded-For"` if you want client IP rate-limiting behind the proxy).
2. Add the site block to `/etc/caddy/Caddyfile` (see [`deploy/Caddyfile.example`](../deploy/Caddyfile.example)):

   ```text
   botora.example.com {
       reverse_proxy 127.0.0.1:8787
   }
   ```

   Caddy preserves the original `Host` header and forwards `X-Forwarded-Proto: https` by default.

3. Validate and reload Caddy:

   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
   sudo systemctl reload caddy
   ```

---

## Desktop Takeover & Streaming Requirements

Botora streams live host desktop takeover over **WebRTC H.264** with DataChannel pointer updates, and automatically falls back to **JPEG delta frames** if H.264 capture/encoding is unavailable.

### Platform Requirements

| Platform | Requirements |
| --- | --- |
| **Windows** | Logged-in interactive desktop session; `ffmpeg` in `PATH` with `ddagrab` and `libx264` (hardware encoders `h264_nvenc`, `h264_qsv`, `h264_amf` used automatically when available) |
| **macOS 12+** | Built with `CGO_ENABLED=1` (ScreenCaptureKit + VideoToolbox + CoreGraphics); grant **Screen Recording** and **Accessibility** permissions to Botora |
| **Linux X11** | Active X11 session (or authorized Xvfb) preserving `DISPLAY` and X authority; `ffmpeg` with `x11grab` and `libx264` (optional `h264_vaapi` / `h264_nvenc`) plus XTEST; fallback screenshot tools (`scrot`, `import`, or `gnome-screenshot`) |
| **Linux Wayland** | Desktop portal supporting `ScreenCast` / `RemoteDesktop`, PipeWire, GStreamer (`gst-launch-1.0` with `pipewiresrc`), and `ffmpeg` |

### WebRTC Over Tunnels / Strict NATs

- **Cloudflare TURN Relay**: When direct peer-to-peer UDP fails (for example behind Cloudflare Tunnel or symmetric NAT), set `BOTORA_CLOUDFLARE_TURN_KEY_ID` and `BOTORA_CLOUDFLARE_TURN_API_TOKEN` so Botora requests short-lived 4-hour TURN credentials on demand.
- **Pinned Candidate IP (`desktop_video_ip`)**: Alternatively, set `desktop_video_ip` in `config.json` to pin ICE candidates to a specific unicast interface IP (mutually exclusive with Cloudflare TURN).
