# Remote Access

Connect to Botora across laptops, phones, or remote workstations via private Tailscale networking or an HTTPS reverse proxy.

## First Access & Headless Initialization {#first-access}

- **On the Botora host**: Open `http://127.0.0.1:8787` to create the administrator account.
- **Linux one-click install**: Open the public setup link printed by the installer to set the administrator password. If you use a cloud security group, allow inbound TCP `8787` there as well.
- **Over SSH on a headless server**: Forward port `8787` from your workstation, then open `http://127.0.0.1:8787`:

  ```bash
  ssh -N -L 127.0.0.1:8787:127.0.0.1:8787 deploy@server.example.com
  ```

- **From a preconfigured remote URL**: Copy the one-time setup code or `/#setup=<token>` URL printed in the startup logs (`sudo journalctl -u botora.service -b` on Linux, or **Remote Setup Code** in the macOS Botora menu).

> **Security notice:** Plain HTTP transmits setup codes, passwords, and session cookies unencrypted. Keep `:8787` firewalled to trusted sources or access over SSH forwarding, Tailscale HTTPS, or a TLS reverse proxy.

---

## Access Policies

Configure policies live in **Application Settings → Remote Access** (or set initial values via `remote_access` in `config.json`):

- **Localhost Only (`local_only`)**: Allows loopback access only.
- **Require HTTPS for Remote Access (`require_https`)**: Rejects remote HTTP requests while keeping `127.0.0.1` loopback management accessible.
- **Allowed IPs or Domains (`origins`)**: Full allowed origins (`https://host[:port]` or allowed HTTP origins).
- **HTTP Direct Listen (`listen`)**: Optional additional interface `IP:port` HTTP listener when remote HTTP is enabled.

---

## Private Access with Tailscale {#tailscale}

Devices connecting via Tailscale must belong to the same Tailnet with ACL permission to reach the host.

1. From the local panel, open **Application Settings → Remote Access** and turn off **Localhost Only**.
2. Enable **MagicDNS** and **HTTPS certificates** in your Tailnet console, then select a mode:
   - **Local Tailscale Client (`client`, Recommended)**: Reuses the installed Tailscale app on Windows, macOS, or Linux. Enable **Auto-configure Tailscale Serve (HTTPS)** (or run the generated `tailscale serve` command if prompted).
   - **Embedded `tsnet` Node (`tsnet`, Clientless)**: Runs Botora as a standalone Tailnet node without installing the Tailscale client. Enter a node hostname (default `botora`), enable **MagicDNS HTTPS (:443)**, and supply a Tailnet Auth Key or open the browser auth link after saving.
3. Click **Save & Apply**, open the `https://…ts.net` URL under **Available Remote URLs** from another device, and optionally turn on **Require HTTPS for Remote Access**.

---

## HTTPS Reverse Proxy (Caddy Example) {#public-https}

Keep Botora bound to loopback (`127.0.0.1:8787`) and terminate TLS at Caddy on ports `80` and `443` ([Caddy template](https://github.com/yuluo688/Botora/blob/master/deploy/Caddyfile.example)):

1. Configure Botora for `https://botora.example.com`:
   - **Installer-managed service**: In **Application Settings → Remote Access**, turn off **Localhost Only**, add `https://botora.example.com` under **Allowed IPs or Domains**, and turn on **Require HTTPS for Remote Access**. Block public inbound traffic to port `8787`.
   - **Standalone binary**: Keep `"listen": "127.0.0.1:8787"`, set `"public_origin": "https://botora.example.com"`, and optionally set `"login_client_ip_header": "X-Forwarded-For"` in `config.json`.
2. Add to `/etc/caddy/Caddyfile`:

   ```text
   botora.example.com {
       reverse_proxy 127.0.0.1:8787
   }
   ```

3. Validate and reload Caddy:

   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
   sudo systemctl reload caddy
   ```

---

## Desktop Streaming over Tunnels & NATs {#turn}

- **Cloudflare TURN Relay**: When direct peer-to-peer WebRTC UDP is blocked (for instance behind Cloudflare Tunnel or symmetric NAT), set `BOTORA_CLOUDFLARE_TURN_KEY_ID` and `BOTORA_CLOUDFLARE_TURN_API_TOKEN` so Botora requests short-lived 4-hour TURN credentials on demand.
- **Pinned Candidate IP (`desktop_video_ip`)**: Pin ICE candidates to a fixed unicast interface IP in `config.json` (mutually exclusive with Cloudflare TURN).
