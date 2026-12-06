# 快速开始

**Botora** 是将 Go 服务端、纯 Go SQLite 存储与 Vue 3 Web 界面编译为一体的单文件自托管 AI 工作台。开始部署前，也可以先在[首页交互预览](/zh-CN/#workspace-preview)中直接体验界面。

## 前置条件

- **浏览器（网页自动化与接管必需）**：安装支持标准沙箱的 Google Chrome、Microsoft Edge 或 Chromium（Botora 不会禁用 `--no-sandbox`）。
- **源码构建工具链**：Go `1.27.4`、Node.js `24.15.0`+ 与 npm。
- **非特权用户运行**：Botora 拒绝以 `root`（`euid == 0`）运行，以确保 Chromium 沙箱始终有效。

## 快速安装方式

> **发行包状态：** 当前 Windows、macOS 与 Linux 均可直接从源码构建运行；正式发布版本标签时，安装包与签名归档会同步上传至 [GitHub Releases](https://github.com/yuluo688/Botora/releases)。

- **Windows / macOS / Linux 安装包与服务**：请参阅[安装指南](./installation)了解 `botora-setup-windows-*.exe`、`botora-macos.dmg` 与 Linux 一键安装脚本 `botora-install-linux.sh`（`systemd`）详细步骤。
- **从源码编译单文件运行**：

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
npm --prefix web ci
make build
./bin/botora doctor
./bin/botora serve
```

Windows PowerShell 下：

```powershell
cd web
npm.cmd ci
.\node_modules\.bin\vite.cmd build
cd ..
go build -trimpath -ldflags="-s -w" -o bin/botora.exe ./cmd/botora
.\bin\botora.exe doctor
.\bin\botora.exe serve
```

如需热更新开发模式，参阅[从源码构建](./installation#source)。

## 首次启动配置 {#first-run}

1. **创建管理员密码**。在运行 Botora 的电脑打开 `http://127.0.0.1:8787`（无桌面服务器可通过 SSH 转发 `8787` 端口），设置 8 位以上、不超过 72 字节的密码，须同时包含大写字母、小写字母、数字和符号。
2. **添加模型提供商**。打开「**应用设置 → 模型配置 → 添加提供商**」，选择匹配接口的协议（`OpenAI Responses`、`OpenAI Chat Completions`、`Anthropic Messages` 或 `Google Gemini`），填写 API 地址和密钥，点击「测试并拉取模型」后勾选至少一个模型。
   如使用 ChatGPT 订阅账号，可在回环地址选择 **Sign in with ChatGPT (Plus / Pro)**，或参照[无头服务器 OAuth 指南](./models#chatgpt-oauth)。
3. **新建首个 Bot**。在左侧栏点击「新建 Bot」并设定角色，在对话顶部选择模型，发送一条示例任务，如“请把这些笔记整理成行动清单”。

## 下一步

- 在[工作台指南](./workbench)了解群聊协作、长期记忆、工作区文件与定时任务。
- 在[浏览器与宿主机控制](./host-control)查看实时接管与宿主机权限说明。
- 在[远程访问指南](./remote-access)配置 Tailscale 或 HTTPS 反向代理。
