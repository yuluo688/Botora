package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"botora/internal/appsettings"
	"botora/internal/buildinfo"
	"botora/internal/config"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/updater"
)

func runUpdateCLI(args []string) error {
	if len(args) == 0 {
		return errors.New("用法: botora update [check|download|apply|keygen|sign] [选项]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "keygen":
		fs := flag.NewFlagSet("update keygen", flag.ContinueOnError)
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		pub, priv, err := updater.GenerateKeyPair()
		if err != nil {
			return err
		}
		fmt.Printf("BOTORA_UPDATE_PUBLIC_KEY=%s\nBOTORA_UPDATE_SIGNING_KEY=%s\n", pub, priv)
		return nil

	case "sign":
		fs := flag.NewFlagSet("update sign", flag.ContinueOnError)
		manifestPath := fs.String("manifest", "", "manifest.json 路径")
		keyEnv := fs.String("key-env", "BOTORA_UPDATE_SIGNING_KEY", "包含 Ed25519 私钥的环境变量名")
		outPath := fs.String("out", "", "签名输出路径（默认 <manifest>.sig）")
		release := fs.Bool("release", false, "要求签名匹配发行二进制内嵌的公钥")
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if *manifestPath == "" {
			return errors.New("请通过 -manifest 指定 manifest.json")
		}
		privHex := strings.TrimSpace(os.Getenv(*keyEnv))
		if privHex == "" {
			return fmt.Errorf("环境变量 %s 未设置签名私钥", *keyEnv)
		}
		priv, err := updater.ParsePrivateKeyHex(privHex)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(*manifestPath)
		if err != nil {
			return err
		}
		manifest, err := updater.ParseManifest(data)
		if err != nil {
			return err
		}
		sig, err := updater.SignManifest(data, priv)
		if err != nil {
			return err
		}
		if *release {
			if manifest.SchemaVersion != store.SchemaVersion() || manifest.MinSchemaVersion != store.MinSchemaVersion {
				return errors.New("发行清单的数据库版本与构建基线不一致")
			}
			pub, err := updater.ParsePublicKeyHex(updater.DefaultPublicKeyHex)
			if err != nil {
				return err
			}
			if err := updater.VerifyManifestSignature(data, sig, pub); err != nil {
				return fmt.Errorf("发行签名与内嵌公钥不匹配: %w", err)
			}
		}
		target := *outPath
		if target == "" {
			target = *manifestPath + ".sig"
		}
		if err := os.WriteFile(target, []byte(sig+"\n"), 0644); err != nil {
			return err
		}
		fmt.Println("已生成签名:", target)
		return nil

	case "check", "download", "apply":
		fs := flag.NewFlagSet("update "+sub, flag.ContinueOnError)
		cfgFile := fs.String("config", "", "JSON 配置路径")
		channel := fs.String("channel", "", "覆盖已保存的更新渠道（stable|beta）")
		mirror := fs.String("mirror", "", "覆盖已保存的 HTTPS 下载镜像前缀")
		manifestURL := fs.String("manifest-url", "", "覆盖清单地址")
		targetExe := fs.String("target", "", "目标主程序路径（默认当前可执行文件）")
		skipBackup := fs.Bool("skip-backup", false, "跳过更新前数据备份")
		yes := fs.Bool("yes", false, "确认应用更新")
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		cfg, err := config.Load(*cfgFile)
		if err != nil {
			return err
		}
		channelSet, mirrorSet := false, false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "channel":
				channelSet = true
			case "mirror":
				mirrorSet = true
			}
		})
		*channel = strings.TrimSpace(*channel)
		if channelSet && *channel != updater.ChannelStable && *channel != updater.ChannelBeta {
			return errors.New("更新渠道仅支持 stable 或 beta")
		}
		if !channelSet || !mirrorSet {
			prefs, err := loadUpdatePreferences(cfg.DataDir)
			if err != nil {
				return fmt.Errorf("读取更新偏好失败: %w", err)
			}
			if !channelSet {
				*channel = prefs.Channel
			}
			if !mirrorSet {
				*mirror = prefs.MirrorURL
			}
		}
		exePath := *targetExe
		if exePath == "" {
			if resolved, err := os.Executable(); err == nil {
				exePath = resolved
			}
		}
		opts := updater.Options{
			CurrentVersion:      buildinfo.Version,
			Commit:              buildinfo.Commit,
			SchemaVersion:       store.SchemaVersion(),
			DataDir:             cfg.DataDir,
			ExecPath:            exePath,
			ConfigPath:          *cfgFile,
			Channel:             *channel,
			MirrorURL:           *mirror,
			ManifestURLOverride: *manifestURL,
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		if sub == "apply" {
			env := updater.DetectEnvironment(exePath, buildinfo.Version, false)
			if env.Kind == updater.KindMacOSApp {
				return updater.ErrMacOSAppManualUpdate
			}
			staged, err := updater.LoadStaged(cfg.DataDir, opts)
			if err != nil {
				return err
			}
			if staged == nil {
				res, err := updater.Check(ctx, opts)
				if err != nil {
					return err
				}
				if !res.UpdateAvailable {
					fmt.Println("当前已是最新版本:", buildinfo.Version)
					return nil
				}
				if !res.SchemaCompatible {
					return updater.ErrSchemaMismatch
				}
				s, err := updater.Download(ctx, opts, res, nil)
				if err != nil {
					return err
				}
				staged = &s
			}
			if !*yes {
				fmt.Printf("准备将 %s 更新到 %s（安装形态: %s），请加 -yes 确认执行。\n", buildinfo.Version, staged.Manifest.Version, staged.InstallKind)
				return nil
			}
			unlock, err := platform.LockData(cfg.DataDir)
			if err != nil {
				return fmt.Errorf("请先停止正在运行的 Botora 再执行更新: %w", err)
			}
			unlock()
			return updater.ApplyStaged(ctx, updater.HelperConfig{
				Kind:          env.Kind,
				TargetExe:     env.ExecPath,
				DataDir:       cfg.DataDir,
				ConfigPath:    *cfgFile,
				OldVersion:    buildinfo.Version,
				Relaunch:      false,
				Staged:        *staged,
				SkipBackup:    *skipBackup,
				SchemaVersion: opts.SchemaVersion,
			})
		}

		res, err := updater.Check(ctx, opts)
		if err != nil {
			return err
		}
		if sub == "check" {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(res)
		}
		if !res.UpdateAvailable {
			fmt.Println("当前已是最新版本:", buildinfo.Version)
			return nil
		}
		if !res.SchemaCompatible {
			return updater.ErrSchemaMismatch
		}
		staged, err := updater.Download(ctx, opts, res, func(pct int, downloaded, total int64) {
			if pct%25 == 0 || pct == 100 {
				fmt.Fprintf(os.Stderr, "下载进度: %d%% (%d/%d)\n", pct, downloaded, total)
			}
		})
		if err != nil {
			return err
		}
		fmt.Printf("已下载并校验 %s -> %s\n", staged.Manifest.Version, staged.AssetPath)
		return nil

	default:
		return fmt.Errorf("未知 update 子命令 %q（支持 check|download|apply|keygen|sign）", sub)
	}
}

func loadUpdatePreferences(dataDir string) (updater.Preferences, error) {
	db, err := store.OpenReadOnly(dataDir)
	if errors.Is(err, os.ErrNotExist) {
		return (appsettings.Settings{}).UpdatePrefs(), nil
	}
	if err != nil {
		return updater.Preferences{}, err
	}
	defer db.Close()
	saved, _, err := appsettings.NewVault(db, dataDir).Load()
	if err != nil {
		return updater.Preferences{}, err
	}
	return saved.UpdatePrefs(), nil
}

func runUpdateHelperCLI(args []string) error {
	fs := flag.NewFlagSet("update-helper", flag.ContinueOnError)
	parentPID := fs.Int("parent-pid", 0, "旧服务进程 PID")
	trayPID := fs.Int("tray-pid", 0, "托盘进程 PID")
	kind := fs.String("kind", "", "安装形态")
	targetExe := fs.String("target", "", "目标主程序路径")
	dataDir := fs.String("data-dir", "", "数据目录")
	cfgPath := fs.String("config", "", "配置文件路径")
	oldVersion := fs.String("old-version", "", "更新前版本")
	digest := fs.String("manifest-digest", "", "调用方已校验的清单摘要")
	relaunch := fs.Bool("relaunch", true, "更新后重启")
	openPanel := fs.Bool("open", false, "重启后打开网页")
	healthURL := fs.String("health-url", "", "启动健康探活地址")
	backupParent := fs.String("backup-parent", "", "备份父目录")
	skipBackup := fs.Bool("skip-backup", false, "跳过备份")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *dataDir == "" || *targetExe == "" || *digest == "" {
		return errors.New("update-helper 缺少必要参数")
	}
	absData, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	staged, err := updater.LoadStaged(absData, updater.Options{SchemaVersion: store.SchemaVersion()})
	if err != nil {
		return fmt.Errorf("读取暂存更新失败: %w", err)
	}
	if staged == nil || fmt.Sprintf("%x", sha256.Sum256(staged.Document)) != *digest {
		return errors.New("已批准的更新候选已改变")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	return updater.RunUpdateHelper(ctx, updater.HelperConfig{
		ParentPID:     *parentPID,
		TrayPID:       *trayPID,
		Kind:          updater.InstallKind(*kind),
		TargetExe:     *targetExe,
		DataDir:       absData,
		ConfigPath:    *cfgPath,
		OldVersion:    *oldVersion,
		Relaunch:      *relaunch,
		OpenPanel:     *openPanel,
		HealthURL:     *healthURL,
		BackupParent:  *backupParent,
		SkipBackup:    *skipBackup,
		Staged:        *staged,
		SchemaVersion: store.SchemaVersion(),
	})
}
