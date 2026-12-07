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

### 方式一：一键安装（发布后可用）

适用于运行 `systemd` 的 Linux（`x86-64` / `ARM64`），需要 `curl` 及 `root` 或 `sudo` 权限：

```bash
curl -fsSL https://github.com/yuluo688/Botora/releases/latest/download/botora-install-linux.sh | bash
```

- 指定版本：在末尾加上版本参数即可（`... | bash -s -- v1.2.3`）。
- 自动完成 SHA-256 校验、安装到 `/opt/botora` 并配置 `botora.service`（数据在 `/var/lib/botora`，无 swap 时自动创建 2 GiB 交换文件）。
- 后续通过应用内或 `botora update` 升级会自动验证 Ed25519 签名。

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
2. **添加模型提供商**：进入「**应用设置 → 模型配置 → 添加提供商**」，填写接口与密钥并勾选模型（ChatGPT 订阅可选择 **Sign in with ChatGPT (Plus / Pro)**，详见[模型配置指南](models.zh-CN.md)）。
3. **新建 Bot 开始对话**：在侧栏点击「新建 Bot」、设定角色后即可发送任务。

---

## 升级方式

升级前请停机并执行 [`botora backup`](configuration.zh-CN.md#备份与恢复流程) 备份数据目录：

- **Windows**：从托盘退出后运行新版安装包覆盖原目录。
- **macOS**：退出应用后将新版 DMG 中的 `Botora.app` 拖入「应用程序」替换。
- **Linux systemd**：重新运行一键安装命令（源码部署则重跑 `sudo bash deploy/linux/install.sh ./bin/botora`），启动失败时会自动回滚。
- **应用内自更新**：在「**应用设置 → 系统更新**」或执行 `botora update` 即可检查并应用签名更新。
