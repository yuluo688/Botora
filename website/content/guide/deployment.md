# 部署与维护

启动服务后先完成管理员和模型配置，再按需要开通远程访问。没有桌面的服务器可以用 SSH 打开管理面板。

| 场景 | 部署方式 |
| --- | --- |
| 在个人电脑上使用 | Windows 或 macOS 安装包，也可以从源码构建。 [本机运行](#local) |
| 在 Linux 服务器上长期运行 | 安装为 systemd 服务，开机自动启动。 [Linux 常驻部署](#linux) |
| 让手机或另一台电脑访问 | 私网使用 Tailscale，使用域名对外提供服务时配置 HTTPS 反代。 [远程访问](#remote) |

安装包和签名清单随正式版本发布。发布页还没有对应资产时，可直接按下文的源码步骤部署。 [GitHub Releases](https://github.com/yuluo688/Botora/releases)

## 本机运行 {#local}

### Windows 和 macOS 安装包 {#desktop-packages}

- **Windows**。选择 `botora-setup-windows-amd64.exe`（Intel 或 AMD 64 位）或 `botora-setup-windows-arm64.exe`，用要运行 Botora 的 Windows 用户完成安装。从开始菜单启动 Botora，也可通过系统托盘的「打开 Botora」回到面板。默认程序目录为 `%LOCALAPPDATA%\Programs\Botora`。 [下载安装包](https://github.com/yuluo688/Botora/releases)
- **macOS**。macOS 12 或更新版本可使用兼容 Apple 芯片和 Intel 芯片的 `botora-macos.dmg`。打开 DMG，将 Botora 拖入「应用程序」，再从「应用程序」启动。安装包使用临时签名，若 macOS 拦截首次启动，可在「系统设置 → 隐私与安全性」确认打开。 [下载安装包](https://github.com/yuluo688/Botora/releases)

安装包会启动服务并打开面板。也可以在运行 Botora 的电脑上手动打开 `http://127.0.0.1:8787`。停止服务时，在 Windows 托盘或 macOS 的 Botora 菜单选择「退出 Botora」。

### 从源码或单文件运行 {#standalone}

按「从源码构建」编译后，在仓库目录中创建 `config.json`。以下配置让服务只监听本机回环地址。 [构建命令](./getting-started#source) · [配置模板](https://github.com/yuluo688/Botora/blob/master/deploy/botora.example.json)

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

**macOS 或 Linux**

```bash
./bin/botora serve -config ./config.json
```

保留运行服务的终端，按 `Ctrl+C` 停止。若端口被占用，同时修改 `listen` 和 `public_origin` 的端口，并用新端口打开面板。指定 `data_dir` 时宜使用绝对路径。安装了多个浏览器或自动检测失败时，可以用 `browser_executable` 指定 Chrome、Edge 或 Chromium 的可执行文件。

## Linux 常驻部署 {#linux}

适用于支持 systemd 的 x86-64 或 ARM64 主机。安装需要 `sudo` 和 `curl`，服务由普通账户 `botora` 运行。安装器会沿用已启用的交换空间。主机没有 swap 时，会在 `/var/lib/botora-swap` 下创建并启用 2 GiB 交换文件。Btrfs 上创建该文件需要 `btrfs-progs` 6.1 或更新版本。

默认服务监听所有网卡的 `8787`。公网主机在安装前通过防火墙或云安全组拦截该端口的公网入站连接，安装后用 [SSH 转发](#first-access)初始化。

### 从源码安装系统服务 {#linux-source}

准备 Git、Make、Go 1.27.4、Node.js 24.15.0 或更新版本以及 npm。在普通用户终端构建，然后运行安装脚本。

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

### 使用已发布的安装包 {#linux-release}

发行页有正式版时，可以使用在线安装器。另需 Python 3、OpenSSL 3，以及官方发布的 Ed25519 发行公钥（64 个十六进制字符）。下载后使用下方公钥即可验证并安装。 [GitHub Releases](https://github.com/yuluo688/Botora/releases)

```bash
curl -fsSL https://raw.githubusercontent.com/yuluo688/Botora/master/install.sh -o botora-install.sh
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash botora-install.sh
```

脚本会先验证发行清单签名，再校验当前架构的归档摘要。默认选择最新正式版。要安装指定发行版本，可在命令末尾加上相应的 `v版本号`。

### 确认服务已启动 {#linux-service}

两种安装方式都会把程序安装到 `/opt/botora/botora`，将 `botora.service` 配置为开机启动，并使用 `/var/lib/botora` 保存数据。

```bash
systemctl is-active botora.service
systemctl is-enabled botora.service
curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup
```

前两条分别应显示 `active` 和 `enabled`。最后一条返回 JSON，`"required": true` 表示服务已可访问，等待创建管理员。如服务未启动，用 `sudo journalctl -u botora.service -b -n 80 --no-pager` 查看本次开机的日志。日常用 `sudo systemctl restart botora.service` 重启。

## 首次访问与初始化 {#first-access}

- **在运行 Botora 的电脑上访问**。使用默认 HTTP 配置时，打开 `http://127.0.0.1:8787` 即可进入初始化页面。
- **在没有桌面的服务器上初始化**。在本地终端通过 SSH 建立本地端口转发。将下面的 `deploy@server.example.com` 替换为服务器的 SSH 用户和地址，确认本机 `8787` 端口空闲并保持 SSH 会话开启，然后在本地浏览器访问 `http://127.0.0.1:8787`。

   ```bash
   ssh -N -L 127.0.0.1:8787:127.0.0.1:8787 deploy@server.example.com
   ```

- **从已经配置好的远程地址初始化**。用服务启动日志中的一次性初始化链接，或在页面输入初始化码。systemd 服务使用上面的 `journalctl` 命令查看。macOS 安装版也可从 Botora 菜单打开「远程初始化码」。初始化码仅供设置管理员时使用。

按提示创建管理员。密码至少 8 个字符、最多 72 字节，包含大写字母、小写字母、数字和符号。登录后，在「应用设置 → 模型配置」添加提供商、测试连接并保存模型。新建一个 Bot，发一条短消息验证部署。 [模型配置步骤](./getting-started#first-run)

## 远程访问 {#remote}

### Tailscale 私网访问 {#tailscale}

适合自己的电脑、手机或小团队使用。访问设备需要加入同一个 Tailnet，并有权访问运行 Botora 的设备。

1. 从本机面板进入「应用设置 → 远程访问」，关闭「仅本机访问」。
2. 在 Tailnet 中启用 MagicDNS 和 HTTPS 证书，然后选择一种接入方式。
   - 主机已有并已登录 Tailscale 时，选「本机 Tailscale 客户端」，启用「自动配置 Tailscale Serve (HTTPS)」。
   - 希望 Botora 作为独立节点时，选「内置 tsnet 节点」，填写节点名并启用「MagicDNS HTTPS」。可以填写 Tailnet 生成的 Auth Key，也可以在保存后打开授权链接加入 Tailnet。
3. 点击「保存并应用」。本机客户端模式如提示需要手动配置，在主机上执行页面生成的 Serve 命令。
4. 等待状态就绪。从登录了 Tailscale 的另一台设备打开「可用远程访问地址」中的 `https://…ts.net` 地址。确认能访问后，可以开启「远程强制 HTTPS」。

### 用独立域名配置 HTTPS 反向代理 {#public-https}

以下示例把 Caddy 和 Botora 放在同一台主机。将 `botora.example.com` 换成实际域名，把 DNS 的 A 或 AAAA 记录指向 Caddy 对应的公网地址，并允许入站访问 Caddy 的 TCP `80` 和 `443`。Botora 的 `8787` 端口只供本机使用。 [Caddy 安装](https://caddyserver.com/docs/install)

1. 按运行方式设置 Botora 允许的 HTTPS 地址。
   - **安装器管理的服务**。保留现有启动方式。从本机面板进入「应用设置 → 远程访问」，关闭「仅本机访问」，在「允许访问的 IP 或域名」中填 `https://botora.example.com`，开启「远程强制 HTTPS」后保存。用主机或云防火墙拦截发往 `8787` 的公网入站连接。
   - **自行启动的二进制**。保留 `listen` 为 `127.0.0.1:8787`，将 `public_origin` 改为 `https://botora.example.com`，然后用该配置重启。若之前已在面板保存访问策略，先在本机面板允许此 HTTPS 地址并关闭「仅本机访问」。
2. 用 Caddy 的 Linux systemd 安装为例，在 `/etc/caddy/Caddyfile` 添加站点块。默认代理行为会保留原始 Host 并转发 HTTPS 协议信息。 [仓库内的 Caddy 模板](https://github.com/yuluo688/Botora/blob/master/deploy/Caddyfile.example)

   ```text
   botora.example.com {
       reverse_proxy 127.0.0.1:8787
   }
   ```

3. 校验并重新加载 Caddy，再从另一台设备打开实际的 HTTPS 域名根地址，检查登录和发消息是否正常。

   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
   sudo systemctl reload caddy
   ```

如果 Caddy 返回 `502`，先在主机上检查本机 `/api/setup` 能否返回 JSON。Botora 返回 `403` 时，确认实际访问的协议、域名、非默认端口和允许的访问地址完全一致。

## 数据目录 {#data}

独立部署可用 `data_dir` 指定实际位置。默认位置随启动账户而定。

| 安装方式 | 默认数据目录 |
| --- | --- |
| Windows | `%LOCALAPPDATA%\Botora` |
| macOS | `~/Library/Application Support/Botora` |
| Linux 普通用户 | `$XDG_DATA_HOME/botora`，未设置时为 `~/.local/share/botora` |
| Linux systemd 安装脚本 | `/var/lib/botora` |

`botora.sqlite`、附件、Bot 工作区和浏览器资料都在数据目录里。解密设置所用的 `.application-key` 也在其中。迁移或恢复时复制整个目录，并另外保留放在数据目录之外的启动配置。

## 备份与恢复 {#backup}

先停止 Botora。Windows 和 macOS 从托盘或 Botora 菜单退出。用独立二进制运行时，在启动终端按 `Ctrl+C`。使用 `backup` 命令时，目标目录应位于数据目录之外，父目录已存在，目标本身尚未创建。

**Linux systemd 安装脚本版**

```bash
sudo systemctl stop botora.service
sudo install -d -m 0700 -o botora -g botora /var/lib/botora-backups
backup="/var/lib/botora-backups/$(date +%Y%m%d-%H%M%S)"
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora backup -to "$backup"
```

确认备份成功后，用 `sudo systemctl start botora.service` 恢复服务。`XDG_DATA_HOME=/var/lib` 与默认服务的环境一致，使用自管服务时应改用该服务实际的运行账户和配置。

**Windows 安装包**。在安装 Botora 的同一 Windows 账户下运行。下面使用默认程序目录。

```powershell
& "$env:LOCALAPPDATA\Programs\Botora\botora.exe" backup -to "$env:USERPROFILE\botora-backup-01"
```

**macOS 安装包**。在运行 Botora 的同一 macOS 账户下运行。

```bash
"/Applications/Botora.app/Contents/MacOS/botora" backup -to "$HOME/botora-backup-01"
```

**独立二进制**。从平时启动服务的目录运行 `./bin/botora backup -config ./config.json -to ./botora-backup-01`。Windows 用 `.\bin\botora.exe` 作为可执行文件路径。

**恢复步骤**

1. 确认备份含 `botora.sqlite` 和 `.application-key`，并准备与数据版本匹配的 Botora。
2. 停止服务，将现有数据目录重命名并保留作为本地备份。把整个备份复制到原目录的位置，检查运行账户可读写，Linux systemd 默认账户为 `botora`。
3. 启动服务，验证原管理员能登录，原模型设置、某个 Bot 的对话和工作区文件可以打开。将备份保存在访问受限的位置，其中包含应用密钥和浏览器资料。

## 升级与排查 {#maintenance}

升级前停机备份。Windows 退出托盘后，在原安装目录运行新版安装包。macOS 退出后用新版 DMG 替换「应用程序」中的 Botora。Linux 安装脚本版按原部署方式重新执行在线安装器，或使用新编译的二进制重新执行系统服务安装脚本。支持应用内更新的安装可在「应用设置 → 系统更新」检查版本。

当前源码使用 SQLite `v2` 基线。若启动报告数据版本不匹配，先用与原数据匹配的版本停机备份，再为新版准备独立的数据目录。

| 现象 | 检查方法 |
| --- | --- |
| 面板打不开 | Linux 先检查 `systemctl status botora.service` 和日志。独立运行时查看终端是否报端口占用，并对照 `listen` 和访问地址。 |
| 本机正常，远程打不开 | 先检查同 Tailnet 的设备权限，或域名 DNS、Caddy 和防火墙。用本机面板核对允许的 HTTPS 地址。 |
| 保存设置或登录时提示来源无效 | 使用配置中完全一致的访问地址。如果经过反代，确认代理向 Botora 保留访问域名和 HTTPS 协议。 |
| 服务重启后显示需要初始化 | 检查启动账户、`data_dir` 和 `-config` 是否仍指向原数据。 |
| 模型请求失败 | 在「模型配置」核对协议、API 地址、密钥和模型 ID，再测试提供商。 |
| 浏览器或桌面不可接管 | 确认运行账户能启动支持沙箱的 Chrome、Edge 或 Chromium。桌面接管还需要已登录的图形会话与系统权限。 [接管要求](./workbench#takeover) |

`botora version` 查看当前二进制版本。停机后，用与服务相同的运行账户和配置运行 `botora doctor -config ./config.json`，检查数据目录、SQLite、浏览器和出口代理。安装脚本版可运行 `sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora doctor`。
