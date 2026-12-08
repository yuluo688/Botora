# Backup, Restore & Maintenance

Keep your Botora instance reliable with clean data backups, safe upgrades, and `botora doctor` diagnostics.

## Data Directory Locations {#data}

When `data_dir` is unset in config, Botora stores `botora.sqlite` (WAL mode, schema `v2`), `.application-key`, attachments, Bot workspaces, and Chromium profiles in:

| Installation | Default Data Directory |
| --- | --- |
| **Windows** | `%LOCALAPPDATA%\Botora` |
| **macOS** | `~/Library/Application Support/Botora` |
| **Linux (direct launch)** | `$XDG_DATA_HOME/botora`, or `~/.local/share/botora` |
| **Linux systemd installer** | `/var/lib/botora` |

Keep a separate copy of any external `config.json` file stored outside `data_dir`.

## Back Up & Restore {#backup}

Stop Botora before running `backup` (quit from the Windows tray or macOS menu bar, stop `botora.service`, or press `Ctrl+C` for standalone runs). The destination must be outside `data_dir`, have an existing parent directory, and not yet exist.

**Linux systemd**:

```bash
sudo systemctl stop botora.service
sudo install -d -m 0700 -o botora -g botora /var/lib/botora-backups
backup="/var/lib/botora-backups/$(date +%Y%m%d-%H%M%S)"
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora backup -to "$backup"
sudo systemctl start botora.service
```

**Windows installer (PowerShell)**:

```powershell
& "$env:LOCALAPPDATA\Programs\Botora\botora.exe" backup -to "$env:USERPROFILE\botora-backup-01"
```

**macOS app bundle**:

```bash
"/Applications/Botora.app/Contents/MacOS/botora" backup -to "$HOME/botora-backup-01"
```

**Standalone binary**:

```bash
./bin/botora backup -config ./config.json -to ./botora-backup-01
```

### Restoring a Backup

1. Verify the backup contains `botora.sqlite` and `.application-key`, and use a matching Botora version (`v2` schema).
2. Stop Botora and rename the current `data_dir` aside as a safety copy.
3. Copy the backup directory into the original `data_dir` path, check permissions for the service user (`botora:botora` on systemd), and start Botora.
4. Confirm you can sign in and access models, chats, and workspace files. Keep backups encrypted or access-restricted.

## Upgrading

Stop and back up Botora before upgrading:

- **Windows**: Quit from the tray and run the new installer targeting the same directory.
- **macOS**: Quit from the menu bar and replace `Botora.app` in **Applications** from the new DMG.
- **Linux systemd**: Re-run the [Linux release installer](./installation#linux) or `sudo bash deploy/linux/install.sh ./bin/botora`.
- **In-app self-update**: Writable installations (and systemd units with `RestartForceExitStatus=42`) can check and apply Ed25519-signed updates in **Application Settings → Updates** or with `botora update`.

> **Schema compatibility:** Current Botora requires SQLite schema `v2`. If startup reports a schema mismatch against an older pre-release `v1` database, back up with the matching older build and initialize the new version with a separate `data_dir`.

## Diagnostics

Check the installed binary version:

```bash
botora version
```

With the service stopped, run `botora doctor` under the service account and configuration to verify SQLite, Chromium discovery, and the outbound egress proxy:

```bash
./bin/botora doctor -config ./config.json
# Or for Linux systemd:
sudo -u botora env XDG_DATA_HOME=/var/lib /opt/botora/botora doctor
```

## Uninstalling {#uninstall}

- **Windows**: Uninstall **Botora** from Windows **Settings → Apps** (choose whether to keep or remove `%LOCALAPPDATA%\Botora`).
- **macOS**: Quit **Botora** and move `Botora.app` to the Trash (data stays in `~/Library/Application Support/Botora` unless deleted).
- **Linux systemd**: Run [`uninstall.sh`](./installation#linux-uninstall) to remove the service and binary while keeping `/var/lib/botora` and `/var/lib/botora-swap` by default; pass `--purge` to delete user data and `--remove-swap` to remove Botora's swap file.
