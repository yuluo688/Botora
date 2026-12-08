# 备份、恢复与维护

通过离线数据备份、规范升级流程与 `botora doctor` 诊断保障实例稳定运行。

## 默认数据目录 {#data}

未在配置文件中指定 `data_dir` 时，`botora.sqlite`（WAL 模式，`v2` 基线）、`.application-key`、附件、Bot 工作区及 Chromium 资料存放于：

| 安装方式 | 默认数据目录 |
| --- | --- |
| **Windows** | `%LOCALAPPDATA%\Botora` |
| **macOS** | `~/Library/Application Support/Botora` |
| **Linux（直接运行）** | `$XDG_DATA_HOME/botora`，未设置时为 `~/.local/share/botora` |
| **Linux systemd 安装脚本** | `/var/lib/botora` |

若在数据目录外保存了独立 `config.json`，迁移时需另行备份。

## 备份与恢复 {#backup}

执行 `backup` 前请先停止服务（从 Windows 托盘或 macOS 菜单栏退出、`systemctl stop botora.service`，或在独立终端按 `Ctrl+C`）。目标目录须位于 `data_dir` 之外，其父目录须已存在且目标目录本身尚未创建。

**Linux systemd**：

```bash
sudo systemctl stop botora.service
sudo install -d -m 0700 -o botora -g botora /var/lib/botora-backups
backup="/var/lib/botora-backups/$(date +%Y%m%d-%H%M%S)"
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora backup -to "$backup"
sudo systemctl start botora.service
```

**Windows 安装包（PowerShell）**：

```powershell
& "$env:LOCALAPPDATA\Programs\Botora\botora.exe" backup -to "$env:USERPROFILE\botora-backup-01"
```

**macOS 应用包**：

```bash
"/Applications/Botora.app/Contents/MacOS/botora" backup -to "$HOME/botora-backup-01"
```

**独立二进制**：

```bash
./bin/botora backup -config ./config.json -to ./botora-backup-01
```

### 从备份恢复

1. 确认备份完整包含 `botora.sqlite` 与 `.application-key`，并准备匹配 `v2` 数据基线的 Botora。
2. 停止服务，将现有 `data_dir` 重命名保留作为本地备份。
3. 将备份目录复制到原 `data_dir` 路径，确认运行账户读写权限（Linux systemd 默认为 `botora:botora`），启动服务。
4. 登录并核对模型设置、对话历史与工作区文件，并妥善限制备份文件访问权限。

## 升级方式

升级前请停机并备份：

- **Windows**：从托盘退出后在原安装目录运行新版安装包。
- **macOS**：退出应用后将新版 DMG 中的 `Botora.app` 拖入「应用程序」替换。
- **Linux systemd**：重新运行 [Linux 发行包安装脚本](./installation#linux) 或 `sudo bash deploy/linux/install.sh ./bin/botora`。
- **应用内自更新**：在可写安装路径（及配置了 `RestartForceExitStatus=42` 的 systemd 服务）中，可通过「**应用设置 → 系统更新**」或 `botora update` 检查并应用签名更新。

> **数据库基线：** 当前版本使用 SQLite `v2` 基线。如遇早期预发布 `v1` 数据报版本不匹配，请用匹配旧版本停机备份后再为新版配置独立的数据目录。

## 诊断命令

查看版本号：

```bash
botora version
```

停机后使用服务运行账户与配置运行 `botora doctor`，核查数据目录、SQLite、浏览器与出口代理：

```bash
./bin/botora doctor -config ./config.json
# Linux systemd 服务：
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora doctor
```

## 卸载方式 {#uninstall}

- **Windows**：在 Windows「**设置 → 应用**」卸载 **Botora**（可在向导中选择保留或删除 `%LOCALAPPDATA%\Botora`）。
- **macOS**：退出 **Botora** 后将 `Botora.app` 移到废纸篓（除非手动删除，否则数据保留在 `~/Library/Application Support/Botora`）。
- **Linux systemd**：运行 [`uninstall.sh`](./installation#linux-uninstall) 默认仅卸载服务与程序并保留 `/var/lib/botora` 与 `/var/lib/botora-swap`；追加 `--purge` 可删除用户数据，追加 `--remove-swap` 可删除 Botora 创建的 Swap。
