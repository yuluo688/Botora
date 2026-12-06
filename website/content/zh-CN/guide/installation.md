# 安装指南

Botora 运行于 **Windows**、**macOS** 与 **Linux**，且必须以普通非特权用户启动（程序会拒绝 `root` / `euid == 0` 运行，以确保 Chromium 始终保持完整沙箱隔离）。

> **发行包与源码说明：** 所有受支持平台当前均可直接从源码编译运行；版本标签发布时，[`.github/workflows/build.yml`](https://github.com/yuluo688/Botora/blob/master/.github/workflows/build.yml) 流水线会在 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 生成对应平台的安装包、压缩归档与 Ed25519 签名清单。

## 前置条件

- **浏览器**：支持标准沙箱的 Google Chrome、Microsoft Edge 或 Chromium。
- **源码构建环境**：Go `1.27.4`、Node.js `24.15.0`+ 与 npm。

---

## Windows {#windows}

1. 从 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 下载对应架构的安装包：
   - **64 位 Intel / AMD**：`botora-setup-windows-amd64.exe`
   - **ARM64**：`botora-setup-windows-arm64.exe`
2. 以日常运行 Botora 的 Windows 用户执行安装（默认安装至 `%LOCALAPPDATA%\Programs\Botora`，本地数据保存在 `%LOCALAPPDATA%\Botora`）。
3. 从开始菜单或系统托盘（`botora-tray.exe`）启动 **Botora**。托盘菜单提供「打开 Botora」与「退出 Botora」。

发布资产亦提供便携 ZIP 归档（`botora-windows-amd64.zip`、`botora-windows-arm64.zip`）。

> **验证状态：** Windows `amd64` 已在 CI 通过单元测试、构建冒烟与 Chromium E2E 测试；Windows `arm64` 在 CI 完成交叉编译，尚未在 ARM64 实机运行。

---

## macOS {#macos}

1. 从 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 下载 `botora-macos.dmg`（Apple Silicon 与 Intel 通用镜像，要求 **macOS 12 及以上版本**）。
2. 打开 DMG 后将 `Botora.app` 拖入「**应用程序**」。
3. 双击启动 **Botora**，应用会自动启动服务、加载菜单栏入口并打开网页面板，数据保存于 `~/Library/Application Support/Botora`。

> **签名与权限说明：**
> - 发行版 DMG 使用**临时签名（ad hoc signing）**（`codesign --force --sign -`）。首次打开从浏览器下载的应用时，macOS 可能提示需要在「**系统设置 → 隐私与安全性**」中手动确认打开。
> - 使用桌面接管需授予 `Botora.app`「**屏幕录制**」与「**辅助功能**」权限。
> - Apple Silicon（`arm64`）已在 CI 通过单元测试与 CLI 冒烟；`amd64` 为 CI 交叉编译。图形化 `.app` 启动与系统权限流程需在物理 Mac 上手工验证。

---

## Linux {#linux}

支持运行 `systemd` 的 **x86-64（`amd64`）** 与 **ARM64（`arm64`）** Linux 发行版。

> **验证状态：** Linux `amd64` 已在 CI 通过单元测试与 CLI 冒烟；Linux `arm64` 为 CI 交叉编译。图形桌面接管依赖活跃的 X11 / Wayland 会话（见[浏览器与宿主机控制](./host-control#desktop-streaming)）。

### 在线安装脚本（发布后可用）

需要 `curl`、Python 3、OpenSSL 3 与 `sudo`。从可信仓库获取 [`install.sh`](https://github.com/yuluo688/Botora/blob/master/install.sh) 并导出官方 64 位十六进制 Ed25519 公钥：

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

可传入版本号（如 `bash install.sh v1.2.3`）指定版本。安装器会自动验证 `manifest.json.sig` 与归档 SHA-256 摘要，安装 `/opt/botora/botora` 与 `/usr/local/bin/botora` 并以 `botora` 普通用户运行 `botora.service`（数据目录 `/var/lib/botora`）；若主机未启用 swap，则创建并启用 2 GiB `/var/lib/botora-swap/swapfile`（Btrfs 需 `btrfs-progs` 6.1+）。

### 从源码安装 Systemd 服务 {#linux-source}

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
sudo bash deploy/linux/install.sh ./bin/botora
```

> **防火墙提示：** 默认服务监听全部网卡 `:8787`。公网主机请先在防火墙拦截 `8787` 端口公网入站连接，再通过 [SSH 本地转发](./remote-access#first-access)初始化。

确认服务运行状态：

```bash
systemctl is-active botora.service
systemctl is-enabled botora.service
curl --noproxy '*' -fsS http://127.0.0.1:8787/api/setup
```

查看启动日志（及远程初始化码）：

```bash
sudo journalctl -u botora.service -b -n 80 --no-pager
```

---

## 从源码构建 {#source}

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### 开发模式（Vite + Go）

1. 启动前端开发服务器：

   ```bash
   npm --prefix web ci
   npm --prefix web run dev
   ```

2. 另开终端启动后端服务：

   ```bash
   go run ./cmd/botora serve -config deploy/botora.source-dev.example.json
   ```

3. 打开 **`http://localhost:5173`**（请勿改用 `127.0.0.1`）。

### 构建生产单文件二进制

**Linux 与 macOS**（需安装 `make`；macOS 桌面采集需安装 Xcode 命令行工具 / C 编译器，`Makefile` 自动设置 `CGO_ENABLED=1` 与 `MACOSX_DEPLOYMENT_TARGET=12.0`）：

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

使用仅监听本机的 `config.json` 运行体检与服务：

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

继续阅读[模型与提供商](./models)或[首次启动配置](./getting-started#first-run)。
