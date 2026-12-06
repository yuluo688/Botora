<p>
  <a href="installation.md">English</a> ·
  <strong>简体中文</strong>
</p>

# 安装指南

Botora 支持运行于 **Windows**、**macOS** 与 **Linux**，且必须以普通非特权用户运行（程序启动时会拒绝 `root` / `euid == 0`，以确保 Chromium 始终启用标准沙箱）。

> **发行包与源码构建说明：** 当前所有受支持平台均可直接从源码编译运行。打上版本标签发布时，[`.github/workflows/build.yml`](../.github/workflows/build.yml) 流水线会在 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 生成对应平台的安装包、压缩归档与 Ed25519 签名清单。

## 前置条件

- **浏览器（网页自动化与接管必需）**：安装支持标准沙箱的 Google Chrome、Microsoft Edge 或 Chromium（Botora 不会以 `--no-sandbox` 模式启动浏览器）。
- **源码构建工具链**：Go `1.27.4`、Node.js `24.15.0`+ 与 npm。

---

## Windows

### 安装程序（发布后可用）

1. 在 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 下载对应系统架构的安装程序：
   - **64 位 Intel / AMD**：`botora-setup-windows-amd64.exe`
   - **ARM64**：`botora-setup-windows-arm64.exe`
2. 使用日常运行 Botora 的 Windows 账户执行安装（默认按当前用户安装至 `%LOCALAPPDATA%\Programs\Botora`，本地数据保存于 `%LOCALAPPDATA%\Botora`）。
3. 从开始菜单或系统托盘（`botora-tray.exe`）启动 **Botora**。点击托盘菜单中的「打开 Botora」可重新进入网页工作台，选择「退出 Botora」可优雅停止服务。

发布资产中亦包含便携 ZIP 归档（`botora-windows-amd64.zip`、`botora-windows-arm64.zip`），解压即可运行 `botora.exe` 与 `botora-tray.exe`。

> **平台验证状态：** Windows `amd64` 已在 CI 中通过单元测试、构建冒烟与 Chromium E2E 回归测试；Windows `arm64` 仅在 CI 中完成交叉编译，尚未在 ARM64 实机环境中运行验证。

---

## macOS

### 通用 DMG（发布后可用）

1. 在 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 下载 `botora-macos.dmg`（支持 Apple Silicon 与 Intel 的通用二进制镜像，要求 **macOS 12 及以上版本**）。
2. 打开 DMG 后，将 `Botora.app` 拖入「**应用程序**」。
3. 双击 **Botora**，程序会启动后台服务、在菜单栏驻留图标并打开管理面板，数据默认保存在 `~/Library/Application Support/Botora`。

> **签名与权限提示：**
> - 当前打包脚本使用**临时签名（ad hoc signing）**（`codesign --force --sign -`）。首次打开从浏览器下载的应用时，macOS 可能会拦截启动，请在「**系统设置 → 隐私与安全性**」中确认允许打开。
> - 使用桌面接管功能时，需在「**系统设置 → 隐私与安全性**」为 `Botora.app` 授予「**屏幕录制**」与「**辅助功能**」权限。
> - Apple Silicon（`arm64`）已在 CI 中通过单元测试与 CLI 冒烟；`amd64` 为交叉编译。图形化 `.app` 启动及系统权限流转需在物理 Mac 上手工验证。

---

## Linux

支持运行 `systemd` 的 **x86-64（`amd64`）** 与 **ARM64（`arm64`）** Linux 发行版。

> **平台验证状态：** Linux `amd64` 已在 CI 中通过单元测试与 CLI 冒烟；Linux `arm64` 为交叉编译。X11 / Wayland 桌面接管依赖活跃的图形会话与系统媒体组件（详见[远程访问与桌面接管](remote-access.zh-CN.md#宿主机桌面接管与推流依赖)）。

### 方式一：在线安装器（发布后可用）

需要 `curl`、Python 3、OpenSSL 3 与 `sudo`。从可信项目源码获取 [`install.sh`](../install.sh)，并导出官方 64 位十六进制 Ed25519 验签公钥：

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

如需指定发行标签：

```bash
bash install.sh v1.2.3
```

`install.sh` 将依次执行：
1. 通过 HTTPS 下载 `manifest.json` 与 `manifest.json.sig`，并使用 `BOTORA_UPDATE_PUBLIC_KEY` 验证 Ed25519 签名。
2. 下载对应架构的 `botora-linux-<arch>.tar.gz` 并核对 SHA-256 摘要。
3. 调用 `deploy/linux/install.sh` 创建普通系统用户 `botora`、安装 `/opt/botora/botora` 与 `/usr/local/bin/botora`、注册 `botora.service`，并将数据保存在 `/var/lib/botora`。
4. 若主机已有启用的交换空间（含 `zram`）则沿用；否则在 `/var/lib/botora-swap/swapfile` 创建并启用 2 GiB 交换文件（Btrfs 文件系统要求 `btrfs-progs` 6.1+）。

### 方式二：从源码安装为 Systemd 服务

若发布页尚无可用二进制资产，可直接作为普通用户构建并安装系统服务：

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

> **防火墙提示：** 默认 systemd 服务监听 `:8787`（全部网卡），以便通过反代或 SSH 转发访问。在公网服务器上安装前，请先通过主机防火墙或云安全组拦截公网对 `8787` 端口的直接入站流量，并通过 SSH 本地端口转发完成初始化（见[远程访问指南](remote-access.zh-CN.md#首次访问与无桌面初始化)）。

### 检查服务状态

```bash
systemctl is-active botora.service
systemctl is-enabled botora.service
curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup
```

查看当前启动日志：

```bash
sudo journalctl -u botora.service -b -n 80 --no-pager
```

---

## 从源码构建

确认已安装 Go `1.27.4` 与 Node.js `24.15.0`+ 后克隆仓库：

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### 开发模式（前端热更新）

1. 启动 Vite 开发服务器：

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. 另开终端启动 Go 预览服务端：

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. 打开浏览器访问 **`http://localhost:5173`**（请勿改用 `127.0.0.1`，以匹配 [`web/vite.config.ts`](../web/vite.config.ts) 中的代理与 Origin 校验）。开发预览数据保存在 `./data/ui-dev-preview`。

### 构建生产单文件二进制

**Linux 与 macOS**（macOS 下 `Makefile` 会自动启用 `CGO_ENABLED=1` 与 `MACOSX_DEPLOYMENT_TARGET=12.0` 以编译原生桌面采集与 AppKit 菜单栏，需先安装 Xcode 命令行工具 / C 编译器）：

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
go build -trimpath -ldflags="-s -w" -o bin/rainprobe.exe ./cmd/rainprobe
go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/botora-tray.exe ./cmd/botora-tray
```

准备只监听本机的 `config.json` 并完成体检与启动：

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

1. **设置管理员密码**：在运行 Botora 的设备上打开 `http://127.0.0.1:8787`（远程主机请使用 SSH 端口转发或启动日志中的一次性初始化链接/码）。密码须为 8 个字符以上、不超过 72 字节，并同时包含大写字母、小写字母、数字和符号。
2. **添加模型提供商**：进入「**应用设置 → 模型配置 → 添加提供商**」，选择协议（`OpenAI Responses`、`OpenAI Chat Completions`、`Anthropic Messages` 或 `Google Gemini`），填入 API 地址与密钥，点击「测试并拉取模型」后勾选至少一个模型。如使用 ChatGPT 订阅账号，可选择 **Sign in with ChatGPT (Plus / Pro)**（详见[模型配置指南](models.zh-CN.md)）。
3. **创建 Bot 并开始对话**：在侧栏点击「新建 Bot」，设定角色并在对话顶部选择模型，发送第一条任务消息即可开始协作。

---

## 升级方式

升级前请务必停止服务并执行 [`botora backup`](configuration.zh-CN.md#备份与恢复流程) 备份数据目录：

- **Windows 安装包版**：从托盘退出 Botora，再于原安装目录运行新版安装包。
- **macOS DMG 版**：退出菜单栏 Botora，打开新版 DMG 并将 `Botora.app` 拖入「应用程序」覆盖替换。
- **Linux Systemd 版**：重新运行 `install.sh`（源码构建则重新执行 `sudo bash deploy/linux/install.sh ./bin/botora`）。脚本会在新版本启动失败时自动回滚至原二进制。
- **应用内自更新**：在「**应用设置 → 系统更新**」或命令行 `botora update` 中可检查并应用经 Ed25519 签名的官方更新（支持可写程序目录及配置了 `RestartForceExitStatus=42` 的 systemd 服务）。
