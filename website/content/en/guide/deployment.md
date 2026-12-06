# Deployment and maintenance

Start the service, set up an administrator and a model, then add remote access if you need it. You can use an SSH tunnel to open the panel on a server without a desktop.

| Scenario | Deployment |
| --- | --- |
| Use Botora on a personal computer | Use a Windows or macOS installer, or build from source. [Local deployment](#local) |
| Keep Botora running on a Linux server | Install the systemd service so Botora starts at boot. [Linux service](#linux) |
| Connect from a phone or another computer | Use Tailscale for a private network or an HTTPS reverse proxy for your own domain. [Remote access](#remote) |

Installers and signed manifests are published with releases. If the release page has no matching assets yet, use the source deployment steps below. [GitHub Releases](https://github.com/yuluo688/Botora/releases)

## Local deployment {#local}

### Windows and macOS installers {#desktop-packages}

- **Windows**. Choose `botora-setup-windows-amd64.exe` for a 64-bit Intel or AMD PC, or `botora-setup-windows-arm64.exe` for ARM64. Install and run Botora under the same Windows account. Launch it from the Start menu, or use **Open Botora** in the system tray. The default program directory is `%LOCALAPPDATA%\Programs\Botora`. [Download the installer](https://github.com/yuluo688/Botora/releases)
- **macOS**. On macOS 12 or later, download `botora-macos.dmg` for Apple silicon or Intel. Open the disk image, drag Botora into Applications, and launch it from there. The installer uses ad hoc signing. If macOS blocks the first launch, check **System Settings → Privacy & Security** to confirm opening the app. [Download the installer](https://github.com/yuluo688/Botora/releases)

The packaged application starts the service and opens the panel. You can also open `http://127.0.0.1:8787` on the same computer. Use **Quit Botora** from the Windows tray or the Botora menu on macOS to stop the service.

### Run from source or a standalone binary {#standalone}

Build Botora, then create `config.json` in the repository directory. This configuration binds the service to the local loopback interface. [Build commands](./getting-started#source) · [Configuration template](https://github.com/yuluo688/Botora/blob/master/deploy/botora.example.json)

```json
{
  "listen": "127.0.0.1:8787",
  "public_origin": "http://127.0.0.1:8787"
}
```

**Windows PowerShell**

```powershell
.\bin\botora.exe serve -config .\config.json
```

**macOS or Linux**

```bash
./bin/botora serve -config ./config.json
```

Keep the terminal open while Botora runs. Press `Ctrl+C` to stop it. If the port is in use, change it in both `listen` and `public_origin`, then open the panel on the new port. Use an absolute path if you set `data_dir`. Use `browser_executable` to specify Chrome, Edge, or Chromium if automatic detection fails or you want a particular browser.

## Linux service {#linux}

Use an x86-64 or ARM64 host running systemd. Installation requires `sudo` and `curl`. The service runs under the unprivileged `botora` account. The installer reuses active swap or creates and activates a 2 GiB swap file under `/var/lib/botora-swap`. Creating it on Btrfs requires `btrfs-progs` 6.1 or later.

The default service listens on port `8787` on all interfaces. On a public host, block public inbound connections to this port with a firewall or cloud security group before installing, then use an [SSH tunnel](#first-access) for setup.

### Install the service from source {#linux-source}

Install Git, Make, Go 1.27.4, Node.js 24.15.0 or later, and npm. Build as a regular user, then run the system service installer.

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

### Use the release installer {#linux-release}

Once a stable release is available, you can use the online installer. You also need Python 3, OpenSSL 3, and the official 64-hex-character Ed25519 release verification key shown below. [GitHub Releases](https://github.com/yuluo688/Botora/releases)

```bash
curl -fsSL https://raw.githubusercontent.com/yuluo688/Botora/master/install.sh -o botora-install.sh
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash botora-install.sh
```

The installer verifies the signed release manifest and the checksum of the archive for your architecture. It selects the latest stable release by default. Append the release tag to the command to choose a specific version.

### Verify the service {#linux-service}

Both installation methods put the binary at `/opt/botora/botora`, enable `botora.service` at boot, and store data in `/var/lib/botora`.

```bash
systemctl is-active botora.service
systemctl is-enabled botora.service
curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup
```

The first two commands should print `active` and `enabled`. The last returns JSON. `"required": true` means the service is reachable and ready for administrator setup. If the service fails to start, run `sudo journalctl -u botora.service -b -n 80 --no-pager` to read logs from the current boot. Use `sudo systemctl restart botora.service` to restart it.

## First access and setup {#first-access}

- **On the computer running Botora.** With the default HTTP configuration, open `http://127.0.0.1:8787` to reach the setup page.
- **On a server without a desktop.** Open an SSH tunnel from your own computer. Replace `deploy@server.example.com` with the server's SSH user and address, check that port `8787` is free on your computer, and keep the SSH terminal open. Open `http://127.0.0.1:8787` in your local browser.

   ```bash
   ssh -N -L 127.0.0.1:8787:127.0.0.1:8787 deploy@server.example.com
   ```

- **From a remote address you have already configured.** Open the one-time setup link from the startup log or enter the code on the setup page. For the systemd service, use the `journalctl` command above. On macOS, the Botora menu also has **Remote Setup Code**. Keep the code with the administrator completing setup.

Create the administrator when prompted. The password must be at least 8 characters and at most 72 bytes, with an uppercase letter, a lowercase letter, a digit, and a symbol. After signing in, open **Application Settings → Models**, add a provider, test the connection, and save a model. Create a Bot and send it a short message to verify the deployment. [Model setup](./getting-started#first-run)

## Remote access {#remote}

### Private access with Tailscale {#tailscale}

Use this for your own devices or a small team. Connecting devices must join the same Tailnet and have permission to reach the Botora host.

1. From the local panel, open **Application Settings → Remote Access** and turn off **Localhost Only**.
2. Enable MagicDNS and HTTPS certificates in your Tailnet, then choose a connection method.
   - If the host already runs a signed-in Tailscale client, select **Local Tailscale Client (Recommended)** and turn on **Auto-configure Tailscale Serve (HTTPS)**.
   - To give Botora its own Tailscale node, select **Embedded tsnet Node (Clientless)**. Enter a node name and turn on **Enable MagicDNS HTTPS (:443)**. Use a Tailnet auth key or open the authorization link after saving.
3. Select **Save & Apply**. If local client mode prompts for manual configuration, run the generated Serve command on the host.
4. Wait for the connection to be ready, then open the `https://…ts.net` address under **Available Remote URLs** from another signed-in device. Once the connection works, you can turn on **Require HTTPS for Remote Access**.

### Serve your own domain over HTTPS {#public-https}

This example runs Caddy and Botora on the same host. Replace `botora.example.com` with your domain, point its A or AAAA record at the public address that serves Caddy, and allow inbound TCP traffic on ports `80` and `443`. Keep Botora's `8787` port for local connections. [Install Caddy](https://caddyserver.com/docs/install)

1. Configure Botora to accept the public HTTPS address.
   - **Installer-managed deployment.** Keep the existing service configuration. In the local panel, open **Application Settings → Remote Access**, turn off **Localhost Only**, add `https://botora.example.com` under **Allowed IPs or Domains**, and turn on **Require HTTPS for Remote Access**. Block public inbound connections on port `8787` with the host or cloud firewall.
   - **Standalone binary.** Keep `listen` at `127.0.0.1:8787`, set `public_origin` to `https://botora.example.com`, and restart with that configuration. If you previously saved a remote access policy in the panel, add the HTTPS address and turn off local-only access from the local panel before restarting.
2. With a Linux systemd installation of Caddy, add the site block to `/etc/caddy/Caddyfile`. Caddy's default proxy behavior preserves the original Host and forwards the HTTPS scheme. [Repository Caddy template](https://github.com/yuluo688/Botora/blob/master/deploy/Caddyfile.example)

   ```text
   botora.example.com {
       reverse_proxy 127.0.0.1:8787
   }
   ```

3. Validate and reload Caddy, then open the root of the deployed HTTPS domain on another device. Verify that you can sign in and send a message.

   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
   sudo systemctl reload caddy
   ```

For a `502` from Caddy, first check that `/api/setup` returns JSON on the Botora host. If Botora returns `403`, check that the scheme, domain, and any nondefault port exactly match an allowed address.

## Data directory {#data}

Use `data_dir` for standalone deployments that need an explicit location. The default depends on the account running Botora.

| Installation | Default data directory |
| --- | --- |
| Windows | `%LOCALAPPDATA%\Botora` |
| macOS | `~/Library/Application Support/Botora` |
| Linux, regular user | `$XDG_DATA_HOME/botora`, or `~/.local/share/botora` if unset |
| Linux systemd installer | `/var/lib/botora` |

The data directory contains `botora.sqlite`, attachments, Bot workspaces, browser profiles, and the `.application-key` used to decrypt settings. Copy the entire directory for a move or restore. Keep a separate copy of any startup configuration stored outside it.

## Back up and restore {#backup}

Stop Botora before backing up. Exit from the Windows tray or the Botora menu on macOS. For a standalone process, press `Ctrl+C` in its terminal. The `backup` destination must be outside the data directory. Its parent must exist, and the destination itself must be new.

**Linux systemd installer**

```bash
sudo systemctl stop botora.service
sudo install -d -m 0700 -o botora -g botora /var/lib/botora-backups
backup="/var/lib/botora-backups/$(date +%Y%m%d-%H%M%S)"
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora backup -to "$backup"
```

After the backup succeeds, run `sudo systemctl start botora.service`. `XDG_DATA_HOME=/var/lib` matches the default service environment. For a custom service, use its account and configuration.

**Windows installer.** Run this from the same Windows account that runs Botora. The example uses the default program directory.

```powershell
& "$env:LOCALAPPDATA\Programs\Botora\botora.exe" backup -to "$env:USERPROFILE\botora-backup-01"
```

**macOS installer.** Run this from the same macOS account that runs Botora.

```bash
"/Applications/Botora.app/Contents/MacOS/botora" backup -to "$HOME/botora-backup-01"
```

**Standalone binary.** From the directory where you normally start the service, run `./bin/botora backup -config ./config.json -to ./botora-backup-01`. On Windows, use `.\bin\botora.exe` as the executable path.

**Restore a backup**

1. Check that the backup includes `botora.sqlite` and `.application-key`, and use a Botora version that matches the data.
2. Stop the service and rename the existing data directory to preserve a local backup. Copy the entire backup to the original location. Check the account's read and write permissions. The default Linux systemd account is `botora`.
3. Start the service. Verify the existing administrator can sign in and that model settings, a Bot conversation, and workspace files open. Keep backups in a restricted location because they contain the application key and browser profiles.

## Upgrade and troubleshoot {#maintenance}

Stop and back up Botora before upgrading. On Windows, exit from the tray and run the new installer in the existing installation directory. On macOS, quit Botora and replace the application in Applications with the one from the new DMG. On Linux, re-run the same online installer or re-run the system service installer with a newly built binary. Installations that support self-update can check for versions in **Application Settings → Updates**.

The current source uses SQLite schema `v2`. If startup reports a schema mismatch, use the matching older version to back up the data while stopped, then give the new version a separate data directory.

| Symptom | What to check |
| --- | --- |
| The panel fails to open | On Linux, check `systemctl status botora.service` and the logs. For a standalone process, check for a port conflict in the terminal and compare `listen` with the address you opened. |
| Local access works, but remote access fails | Check Tailnet permissions, or the domain's DNS, Caddy, and the firewall. Verify the allowed HTTPS address from the local panel. |
| Login or saving settings reports an invalid origin | Use the exact configured access address. For a reverse proxy, verify that it preserves the host and HTTPS scheme. |
| The service prompts for setup after a restart | Check that the account, `data_dir`, and `-config` still point to the original data. |
| Model requests fail | Verify the protocol, API endpoint, key, and model ID in **Models**, then test the provider. |
| Browser or desktop takeover fails | Check that the service account can launch sandbox-capable Chrome, Edge, or Chromium. Desktop control also requires a graphical session and operating system permissions. [Takeover requirements](./workbench#takeover) |

Run `botora version` to check the binary version. After stopping the service, run `botora doctor -config ./config.json` with its account and configuration to check the data directory, SQLite, browser, and outbound proxy. For the standard Linux service, use `sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora doctor`.
