package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"botora/internal/appsettings"
	"botora/internal/chatgptoauth"
	"botora/internal/config"
	"botora/internal/platform"
	"botora/internal/store"
)

func runChatGPTOAuthCLI(ctx context.Context, args []string) error {
	const usage = "用法: botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [选项]"
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	sub := args[0]
	fs := flag.NewFlagSet("chatgpt-oauth "+sub, flag.ContinueOnError)
	cfgFile := fs.String("config", "", "JSON 配置路径")
	accountID := fs.String("account", "", "ChatGPT OAuth 账号 ID")
	label := fs.String("label", "", "账号显示名称")
	inFile := fs.String("in", "", "导入凭据 JSON 文件路径")
	outFile := fs.String("out", "", "导出凭据 JSON 文件路径")
	adoptHostID := fs.Bool("adopt-host-id", false, "导入时替换为文件中的 ext_agent_host_id（默认保留本机 Host ID）")
	reauth := fs.Bool("reauth", false, "对已有账号发起重新授权")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(usage)
	}

	cfg, err := config.Load(*cfgFile)
	if err != nil {
		return err
	}
	unlock, err := platform.LockData(cfg.DataDir)
	if err != nil {
		return err
	}
	defer unlock()
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()

	vault := appsettings.NewVault(db, cfg.DataDir)
	mgr, err := chatgptoauth.NewManager(ctx, vault.ChatGPTOAuthStore(), chatgptoauth.Config{})
	if err != nil {
		return err
	}
	defer mgr.Close()

	switch sub {
	case "host-id":
		hostID, err := mgr.EnsureHostID(ctx)
		if err != nil {
			return err
		}
		fmt.Println(hostID)
		return nil

	case "accounts":
		st, err := mgr.PublicState(ctx, true)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st.Accounts)

	case "login":
		mode := chatgptoauth.FlowModeNewAccount
		if *reauth || *accountID != "" {
			if *accountID == "" {
				return errors.New("使用 -reauth 时请指定 -account")
			}
			mode = chatgptoauth.FlowModeReauthorize
		}
		runCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		flow, err := mgr.StartFlow(runCtx, chatgptoauth.StartFlowOptions{
			Mode:      mode,
			AccountID: *accountID,
			Label:     *label,
			OpenLocal: platform.DesktopBrowserSupported(),
		})
		if err != nil {
			return err
		}
		fmt.Printf("本地回调已就绪: %s\n", flow.RedirectURI)
		if !flow.BrowserOpened {
			fmt.Println("当前环境未自动打开桌面浏览器（无头服务器可通过 ssh -L 1455:127.0.0.1:1455 转发回调端口）。")
		}
		fmt.Printf("请在浏览器打开以下官方授权链接完成登录:\n%s\n", flow.AuthorizeURL)
		waitCtx, cancel := context.WithTimeout(runCtx, 10*time.Minute)
		defer cancel()
		done, err := mgr.WaitFlow(waitCtx, flow.FlowID)
		if err != nil {
			_, _ = mgr.CancelFlow(ctx, flow.FlowID)
			return err
		}
		if done.Status != chatgptoauth.FlowStatusCompleted || done.Account == nil {
			return fmt.Errorf("ChatGPT OAuth 登录失败（%s）: %s", done.Status, done.ErrorMessage)
		}
		fmt.Printf("登录成功: id=%s email=%s client_id=%s status=%s\n", done.Account.ID, done.Account.Email, done.Account.ClientID, done.Account.Status)
		return nil

	case "logout":
		if *accountID == "" {
			return errors.New("请指定 -account")
		}
		acct, warnErr := mgr.RevokeAndSignOut(ctx, *accountID)
		if acct.ID == "" && warnErr != nil {
			return warnErr
		}
		if warnErr != nil {
			fmt.Fprintf(os.Stderr, "警告：远端撤销令牌失败（%v），已清除本地凭据。\n", warnErr)
		}
		fmt.Printf("已退出登录: id=%s status=%s\n", acct.ID, acct.Status)
		return nil

	case "export":
		if *accountID == "" || *outFile == "" {
			return errors.New("导出请同时指定 -account 和 -out")
		}
		raw, err := mgr.ExportAccount(ctx, *accountID)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*outFile, raw, 0600); err != nil {
			return err
		}
		fmt.Printf("已导出加密凭据包到 %s（请安全传输并在目标端导入后删除明文临时文件）\n", *outFile)
		return nil

	case "import":
		if *inFile == "" {
			return errors.New("导入请指定 -in")
		}
		raw, err := os.ReadFile(*inFile)
		if err != nil {
			return err
		}
		defer clear(raw)
		acct, hostMismatch, err := mgr.ImportAccount(ctx, raw, *adoptHostID)
		if err != nil {
			return err
		}
		if hostMismatch {
			fmt.Fprintln(os.Stderr, "注意：保留了目标服务器原有的 ext_agent_host_id（与导出文件中的 Host ID 不同）；若官方因 Host ID 不一致拒绝刷新，建议在服务器通过 SSH 本地端口转发完成登录。")
		}
		fmt.Printf("已导入账号: id=%s email=%s client_id=%s status=%s\n", acct.ID, acct.Email, acct.ClientID, acct.Status)
		return nil

	default:
		return errors.New(usage)
	}
}
