# 快速开始

Botora 是自托管的 AI 自动化工作台。文档对应当前开发版本，实际功能以所使用的版本为准。

## 运行环境

- Windows、macOS 或 Linux。
- 安装支持沙箱的 Chrome、Edge 或 Chromium。
- 使用普通用户身份运行，不要禁用浏览器沙箱。

## Linux 命令行安装

支持运行 systemd 的 x86-64 和 ARM64 Linux，需要 `curl`、Python 3 和 OpenSSL 3。从可信的项目源码获取 `install.sh`，并将维护者通过可信渠道提供的 64 个十六进制字符的 Ed25519 公钥导出为环境变量 `BOTORA_UPDATE_PUBLIC_KEY`。

```bash
bash install.sh
```

安装器先验证发行清单签名，再校验对应架构的归档摘要，然后启动 Botora 并配置开机启动。默认使用最新正式版，也可以运行 `bash install.sh v1.2.3` 指定发行标签。主机已有启用的 swap 时会沿用，否则创建并启用 2 GiB 交换文件。[GitHub Releases](https://github.com/yuluo688/Botora/releases)

## 从源码构建

需要 Go 1.27.4 和 Node.js 24.15.0 或以上版本。具有仓库访问权限的用户可以按以下步骤在 Linux 或 macOS 上构建：

```bash
git clone https://github.com/yuluo688/Botora.git
cd Botora
make build
cp deploy/botora.example.json config.json
./bin/botora serve -config config.json
```

默认访问地址为 `http://127.0.0.1:8787`。

Windows 构建方法和发行包信息请参考项目仓库的 README。

## 首次使用

1. 设置管理员密码。
2. 在应用设置中配置模型服务商、API 地址与密钥，测试连接后选择模型。
3. 创建第一个 Bot，开始对话。

外部模型服务应使用 HTTPS。请妥善保管模型密钥，不要将其提交到 Git 仓库。

## 下一步

阅读[核心功能](./features)，了解浏览器、电脑控制与自动化能力。
