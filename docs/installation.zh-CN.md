<p>
  <a href="installation.md">English</a> ·
  <strong>简体中文</strong>
</p>

# 安装指南

Botora 支持 **Windows**、**macOS** 与 **Linux**。以 Linux root 运行 Botora 时，Chromium 默认关闭沙箱。systemd 安装脚本使用独立的 `botora` 服务账户。

> **说明：** 当前可直接从源码构建运行；打上正式版本标签后，安装包会发布在 [GitHub Releases](https://github.com/yuluo688/Botora/releases)。

## 前置条件

- **浏览器**：Google Chrome、Microsoft Edge 或 Chromium（Linux ARM64 建议安装 `chromium`）。
- **源码构建（仅自己编译时需要）**：Go `1.27.4`、Node.js `24.15.0`+ 与 npm。

---

## Windows

1. 从 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 下载安装程序：`botora-setup-windows-amd64.exe`（64 位）或 `botora-setup-windows-arm64.exe`（ARM64），也可选择便携 ZIP 包。
2. 运行安装（默认装在 `%LOCALAPPDATA%\Programs\Botora`，数据存在 `%LOCALAPPDATA%\Botora`）。
3. 从开始菜单或系统托盘启动 **Botora**。

> **状态：** `amd64` 已通过 CI 单元测试与浏览器测试；`arm64` 为交叉编译，暂未实机验证。

---

## macOS

1. 从 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 下载 `botora-macos.dmg`（支持 Apple Silicon 与 Intel，需 **macOS 12+**）。
2. 打开镜像将 `Botora.app` 拖入「**应用程序**」后启动（数据存在 `~/Library/Application Support/Botora`）。

> **状态：** DMG 使用临时签名，首次打开可能需在「**系统设置 → 隐私与安全性**」允许运行；桌面接管需授予「屏幕录制」与「辅助功能」权限。`arm64` 已通过 CI CLI 验证，`amd64` 为交叉编译，图形启动与权限需在真机确认。

---

## Linux

### 方式一：使用发行包安装

在运行 `systemd` 的 Linux（`x86-64` 或 `ARM64`）上，以 `root` 或具有 `sudo` 权限的账户使用官网短地址安装最新 Stable。

```bash
curl -fsSL --proto '=https' -o botora.sh https://yuluo688.github.io/Botora/install.sh && bash botora.sh
```

安装最新 Beta 时加 `--beta`。

```bash
curl -fsSL --proto '=https' -o botora.sh https://yuluo688.github.io/Botora/install.sh && bash botora.sh --beta
```

官网访问失败时可使用下面的 jsDelivr 命令，或将短地址替换为 GitHub Raw 地址。要安装 Beta，在命令末尾加 `--beta`。[GitHub Raw](https://raw.githubusercontent.com/yuluo688/Botora/master/install.sh)

```bash
curl -fsSL --proto '=https' -o botora.sh https://cdn.jsdelivr.net/gh/yuluo688/Botora@master/install.sh && bash botora.sh
```

指定已发布的版本时，运行 `bash botora.sh v1.2.3` 并替换为所需标签。

jsDelivr 仅分发安装脚本，版本信息、发行归档和校验文件仍默认来自 GitHub Releases。jsDelivr 的 `@master` 分支缓存可持续 12 小时。需要某次已知提交的脚本时，可将 `@master` 换成完整的提交 SHA。[jsDelivr 缓存规则](https://github.com/jsdelivr/jsdelivr#caching)

#### 发行包镜像

使用 `--add-mirror` 加入可信的 HTTPS 镜像，可重复指定多个。脚本会在约 5 秒内并行检测 GitHub 和这些镜像，以少量实际下载测速，并显示响应时间和速度。GitHub 的版本信息和 SHA-256 摘要可用时优先采用。

```bash
bash botora.sh --add-mirror https://mirror.example.com/Botora/releases --beta
```

如需直接指定下载源并跳过测速，使用 `--mirror`。

```bash
bash botora.sh --mirror https://mirror.example.com/Botora/releases v1.2.3
```

将示例地址替换为自己的镜像基址。镜像需提供 `/download/<tag>/SHA256SUMS` 和 `/download/<tag>/botora-linux-<arch>.tar.gz`。镜像用于发现最新 Stable 时，`/latest` 需重定向到以 `/tag/<tag>` 结尾的地址。最新 Beta 使用 `/download/channel-beta/manifest.json`。只同步归档和校验文件的镜像可配合指定版本使用，也可在其他源能解析版本时加入自动选线。

下载失败或速度连续 30 秒低于 1 KiB/s 时，脚本可自动切换线路。只有重新核对所选版本的 SHA-256 一致，才会在新线路上续传。去掉镜像选项即可直接使用 GitHub。归档与校验文件由各下载源提供，请只添加可信镜像。

下载会显示文件大小、速度和预计剩余时间，最多尝试三次。中断后，用原账户和脚本先前显示的版本号重跑，即可从 `${XDG_CACHE_HOME:-$HOME/.cache}/botora` 中的临时文件继续下载。脚本在解压前校验 SHA-256，然后运行所选发行包自带的服务安装脚本。

systemd 安装脚本会更新 `/opt/botora` 中的程序，保留 `/var/lib/botora` 中的数据。主机未启用 swap 时会创建 2 GiB 交换文件。新版服务启动或就绪检查失败时，脚本会恢复原二进制和服务状态。若安装被强制终止，重跑安装脚本可恢复未完成的程序替换。应用内升级与 `botora update` 会校验 Ed25519 签名。

一键安装脚本会识别公网地址并检查 Botora 是否允许该地址通过 HTTP 访问，然后在活动的 UFW 或 firewalld 中放行 TCP `8787`。首次安装会直接显示初始化码和链接，打开链接即可设置管理员密码。云服务器的安全组也需要放行 TCP `8787` 入站。如果公网访问不可用，脚本会显示本机地址 `http://127.0.0.1:8787`，可在服务器本机打开或通过 SSH 转发。

#### 断开 SSH 后继续安装

需要后台安装时，先只执行上方命令中 `&&` 前的 `curl`，再启动安装服务。可在脚本路径后添加 `--beta`、版本号或镜像选项。

```bash
log=$(mktemp "$PWD/botora.XXXXXX.log") &&
sudo systemd-run --unit=botora-install --collect \
  -p "StandardOutput=append:$log" -p StandardError=inherit /bin/bash "$PWD/botora.sh" &&
tail -F "$log"
```

下载进度和初始化链接会写到命令创建的私有 `botora.*.log` 文件。重新连接 SSH 后，用 `tail -F` 继续查看同一个文件。若后台任务本身无法启动，运行 `sudo journalctl -u botora-install.service -n 50 --no-pager`。

> **状态：** `amd64` 已通过 CI 单元测试与 CLI 检查，`arm64` 为交叉编译；桌面接管需活跃的 X11 / Wayland 会话（见[远程访问与桌面接管](remote-access.zh-CN.md#宿主机桌面接管与推流依赖)）。

### 方式二：从源码安装服务

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

> **防火墙提示：** 默认服务监听 `:8787`。公网服务器请先在防火墙拦截 `8787` 端口外部访问，再通过 [SSH 转发](remote-access.zh-CN.md#首次访问与无桌面初始化)初始化。

查看服务状态与日志（含远程初始化码）：

```bash
systemctl status botora.service
sudo journalctl -u botora.service -b -n 50 --no-pager
```

---

## 从源码构建

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### 开发模式

1. 启动前端：

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. 另开终端启动后端：

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. 打开 **`http://localhost:5173`**（请勿改用 `127.0.0.1`）。

### 构建生产单文件

**Linux 与 macOS**（需 `make`；macOS 需先安装 Xcode 命令行工具）：

```bash
npm --prefix web ci
make build
```

**Windows（PowerShell）**：

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/botora-tray.exe ./cmd/botora-tray
```

快速自检并按本机配置启动（`config.json`）：

```json
{
  "listen": "127.0.0.1:8787",
  "public_origin": "http://127.0.0.1:8787"
}
```

```bash
./bin/botora doctor -config ./config.json
./bin/botora serve -config ./config.json
```

---

## 首次启动配置

1. **设置管理员密码**：在运行 Botora 的设备打开 `http://127.0.0.1:8787`（远程主机请使用 SSH 端口转发或启动日志中的一次性初始化链接/码）。
2. **添加模型提供商**：进入「**应用设置 → 模型配置 → 添加提供商**」，填写接口与密钥并勾选模型（ChatGPT 订阅可选择 **ChatGPT 登录**，详见[模型配置指南](models.zh-CN.md)）。
3. **新建 Bot 开始对话**：在侧栏点击「新建 Bot」、设定角色后即可发送任务。

---

## 升级方式

升级前请停机并执行 [`botora backup`](configuration.zh-CN.md#备份与恢复流程) 备份数据目录：

- **Windows**：从托盘退出后运行新版安装包覆盖原目录。
- **macOS**：退出应用后将新版 DMG 中的 `Botora.app` 拖入「应用程序」替换。
- **Linux systemd**：重新运行发行包安装脚本。源码部署可重跑 `sudo bash deploy/linux/install.sh ./bin/botora`。启动失败时会自动回滚。
- **应用内自更新**：在「**应用设置 → 系统更新**」或执行 `botora update` 即可检查并应用签名更新。

---

## 卸载方式

- **Windows**：在 Windows「**设置 → 应用**」中卸载 **Botora**。卸载向导默认保留 `%LOCALAPPDATA%\Botora`，也可按需选择删除本地数据。
- **macOS**：从菜单栏退出 **Botora**，将「应用程序」中的 `Botora.app` 移到废纸篓；数据保留在 `~/Library/Application Support/Botora`，如需清理请手动删除。
- **Linux systemd**：

  运行官方卸载脚本会停止并移除 `botora.service`、`/opt/botora` 与 `/usr/local/bin/botora`，同时默认保留用户数据（`/var/lib/botora`）、备份目录（`/var/lib/botora-backups`）以及 Botora 创建的 Swap（`/var/lib/botora-swap`）：

  ```bash
  curl -fsSL --proto '=https' -o botora-uninstall.sh https://yuluo688.github.io/Botora/uninstall.sh && bash botora-uninstall.sh
  ```

  官网访问失败时可使用 jsDelivr 或 [GitHub Raw](https://raw.githubusercontent.com/yuluo688/Botora/master/uninstall.sh)，也可在克隆的源码目录或解压后的 Linux 发行包中直接执行 `bash uninstall.sh`：

  ```bash
  curl -fsSL --proto '=https' -o botora-uninstall.sh https://cdn.jsdelivr.net/gh/yuluo688/Botora@master/uninstall.sh && bash botora-uninstall.sh
  ```

  > **彻底卸载（`--purge`）：** 执行前请先用 [`botora backup`](configuration.zh-CN.md#备份与恢复流程) 备份重要数据。传入 `--purge` 会永久删除 `/var/lib/botora`、`/var/lib/botora-backups`、安装脚本下载缓存（`${XDG_CACHE_HOME:-$HOME/.cache}/botora`）以及 `botora` 系统账户。

  ```bash
  bash botora-uninstall.sh --purge
  ```

  即使传入 `--purge`，Botora 创建的 Swap（`/var/lib/botora-swap` 与对应 systemd swap 单元）仍会默认保留，避免低内存服务器因关闭交换空间触发 OOM。如需一并停用并删除，请显式追加 `--remove-swap`（可单独使用或与 `--purge` 组合）：

  ```bash
  bash botora-uninstall.sh --purge --remove-swap
  ```

  安装脚本此前在 UFW 或 firewalld 中放行的 TCP `8787` 规则默认保持不动，脚本会在输出中给出检测提示以便按需手动清理。
