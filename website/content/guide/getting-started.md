# 快速开始

Botora 支持 Windows、macOS 和 Linux。发行包发布后会出现在 [GitHub Releases](https://github.com/yuluo688/Botora/releases)，也可以[从源码构建](#source)。想先熟悉界面，可以在[官网试用交互预览](/#workspace-preview)。

运行时请使用普通用户身份。使用浏览器自动化需要安装支持标准沙箱的 Chrome、Edge 或 Chromium。

## Windows 安装 {#windows}

1. 在 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 选择与设备匹配的安装程序。Intel 或 AMD 64 位设备使用 `botora-setup-windows-amd64.exe`，ARM64 设备使用 `botora-setup-windows-arm64.exe`。
2. 运行安装程序，然后从开始菜单打开 Botora。也可通过系统托盘打开面板。

## macOS 安装 {#macos}

1. 在 [GitHub Releases](https://github.com/yuluo688/Botora/releases) 下载 `botora-macos.dmg`。通用安装包支持 Apple 芯片和 Intel 芯片，要求 macOS 12 或更新版本。
2. 打开 DMG，将 Botora 拖到「应用程序」，然后双击启动。Botora 会启动服务并在浏览器打开面板。

当前构建使用临时签名。首次打开从浏览器下载的应用时，macOS 可能会要求在「系统设置 → 隐私与安全性」中确认。

## Linux 命令行安装 {#linux}

支持运行 systemd 的 x86-64 和 ARM64 Linux，需要 `curl`、Python 3 和 OpenSSL 3。从可信的项目源码获取 `install.sh`，并设置官方发布的 64 个十六进制字符 Ed25519 公钥 `BOTORA_UPDATE_PUBLIC_KEY`：

```bash
export BOTORA_UPDATE_PUBLIC_KEY=4c8be72721d72ce77b2621afc6bf69ec8418a38dddbe8dfe717700c46cab378b
bash install.sh
```

安装器先验证发行清单签名，再校验对应架构的归档摘要，然后启动 Botora 并配置开机启动。默认使用最新正式版，也可以运行 `bash install.sh v1.2.3` 指定发行标签。主机已有启用的 swap 时会沿用，否则创建并启用 2 GiB 交换文件。

如果还没有发布包，或尚未取得验签公钥，可以直接[从源码安装为 systemd 服务](./deployment#linux-source)。

## 从源码构建 {#source}

需要 Go 1.27.4 和 Node.js 24.15.0 或以上版本。先下载源码：

```sh
git clone https://github.com/yuluo688/Botora.git
cd Botora
```

### Linux 和 macOS

安装 Make。macOS 还需要 C 编译器来构建桌面接管功能。

```sh
npm --prefix web ci
make build
./bin/botora serve -config deploy/botora.example.json
```

### Windows

在 PowerShell 中运行：

```powershell
npm.cmd --prefix web ci
npm.cmd --prefix web run build
go build -trimpath -o .\bin\botora.exe ./cmd/botora
.\bin\botora.exe serve -config deploy/botora.example.json
```

## 首次使用 {#first-run}

1. **初始化管理员**。在运行 Botora 的电脑上打开 `http://127.0.0.1:8787`，按提示设置管理员密码。密码至少 8 个字符、最多 72 字节，并包含大写字母、小写字母、数字和符号。通过远程地址首次连接时，使用服务启动日志中的一次性初始化码或链接。
2. **添加模型**。打开「应用设置 → 模型配置 → 添加提供商」。选择与服务商接口匹配的协议，填写 API 地址和密钥。点击「测试并拉取模型」，然后勾选至少一个模型，也可以手动添加模型 ID。保存后可将常用模型设为全局默认。
3. **开始对话**。从侧栏新建一个 Bot，为它设置角色。打开对话，在顶部选择模型，试着发送一个小任务，例如“请把这些笔记整理成行动清单”。

如果使用 ChatGPT Plus / Pro 认证，可在添加提供商时选择「Sign in with ChatGPT (Plus / Pro)」。在运行 Botora 的电脑上通过本机回环地址打开面板完成授权，然后同步并选择可用模型。

完成首次配置后，阅读[工作台使用](./workbench)学习接管、文件和定时任务，或参阅[部署与维护](./deployment)配置远程访问与备份。
