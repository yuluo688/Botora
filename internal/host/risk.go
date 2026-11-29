package host

import (
	"path/filepath"
	"strings"
)

type RiskAssessment struct {
	HighRisk bool
	Category string
	Reason   string
}

// AllowsTaskCategoryApproval reports whether a risk category may optionally be
// approved for the remainder of the current task (excluding critical system ops).
func AllowsTaskCategoryApproval(category string) bool {
	switch category {
	case "delete", "file_modify", "file_redirect", "git_mutating", "package", "process_kill", "service", "container", "desktop_gui":
		return true
	default:
		return false
	}
}

// ClassifyCommand inspects a shell command string (including pipelines, chains,
// and nested subshells) to determine whether it requires user confirmation.
func ClassifyCommand(command string) RiskAssessment {
	return classifyCommandDepth(command, 0)
}

func classifyCommandDepth(command string, depth int) RiskAssessment {
	if depth > 4 {
		return RiskAssessment{HighRisk: true, Category: "nested_shell", Reason: "命令嵌套层级过深"}
	}
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return RiskAssessment{}
	}
	if r := detectRedirectOutsideQuotes(trimmed); r.HighRisk {
		return r
	}
	segments := splitCommandSegments(trimmed)
	hasNetFetch := false
	for _, seg := range segments {
		if r := classifySegment(seg, depth, &hasNetFetch); r.HighRisk {
			return r
		}
	}
	return RiskAssessment{}
}

func detectRedirectOutsideQuotes(s string) RiskAssessment {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\'' && !inDouble {
			if inSingle && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			if i > 0 && (s[i-1] == '`' || s[i-1] == '\\') {
				continue
			}
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		if c == '>' {
			// Skip harmless fd redirections and null sinks: 2>$null, >$null, 2>&1, >/dev/null
			rest := strings.TrimSpace(s[i+1:])
			if strings.HasPrefix(rest, ">") {
				rest = strings.TrimSpace(rest[1:])
			}
			lowerRest := strings.ToLower(rest)
			if strings.HasPrefix(lowerRest, "&1") ||
				strings.HasPrefix(lowerRest, "&2") ||
				strings.HasPrefix(lowerRest, "$null") ||
				strings.HasPrefix(lowerRest, "/dev/null") ||
				strings.HasPrefix(lowerRest, "nul") {
				continue
			}
			return RiskAssessment{
				HighRisk: true,
				Category: "file_redirect",
				Reason:   "包含向文件重定向写入或覆盖（> / >>）",
			}
		}
	}
	return RiskAssessment{}
}

func splitCommandSegments(s string) []string {
	var segments []string
	var cur strings.Builder
	inSingle := false
	inDouble := false

	flush := func() {
		if seg := strings.TrimSpace(cur.String()); seg != "" {
			segments = append(segments, seg)
		}
		cur.Reset()
	}

	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\'' && !inDouble {
			if inSingle && i+1 < len(s) && s[i+1] == '\'' {
				cur.WriteByte(c)
				cur.WriteByte(s[i+1])
				i++
				continue
			}
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			cur.WriteByte(c)
			if i > 0 && (s[i-1] == '`' || s[i-1] == '\\') {
				continue
			}
			inDouble = !inDouble
			continue
		}
		if inSingle {
			cur.WriteByte(c)
			continue
		}
		// Inspect $(...) and `...` even inside double quotes.
		if c == '$' && i+1 < len(s) && s[i+1] == '(' {
			if inner, end := extractBalanced(s, i+2, '(', ')'); end > i+2 {
				segments = append(segments, splitCommandSegments(inner)...)
				cur.WriteString(" _subshell_ ")
				i = end
				continue
			}
		}
		if c == '`' && !inDouble {
			// PowerShell escape char before next rune; treat as literal unless Unix backtick pair.
			cur.WriteByte(c)
			if i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			}
			continue
		}
		if c == '`' && inDouble {
			// In POSIX sh inside double quotes, backticks execute a subcommand.
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				inner := s[i+1 : i+1+end]
				segments = append(segments, splitCommandSegments(inner)...)
				cur.WriteString(" _subshell_ ")
				i = i + 1 + end
				continue
			}
		}
		if inDouble {
			cur.WriteByte(c)
			continue
		}
		if c == '{' {
			if inner, end := extractBalanced(s, i+1, '{', '}'); end > i+1 {
				segments = append(segments, splitCommandSegments(inner)...)
				cur.WriteString(" _block_ ")
				i = end
				continue
			}
		}
		if c == '(' {
			if inner, end := extractBalanced(s, i+1, '(', ')'); end > i+1 {
				segments = append(segments, splitCommandSegments(inner)...)
				cur.WriteString(" _group_ ")
				i = end
				continue
			}
		}
		switch c {
		case ';', '\n', '\r', '|':
			flush()
			if c == '|' && i+1 < len(s) && s[i+1] == '|' {
				i++
			}
		case '&':
			if i+1 < len(s) && s[i+1] == '&' {
				flush()
				i++
			} else if i > 0 && s[i-1] == '>' {
				cur.WriteByte(c)
			} else {
				// PowerShell call operator `& cmd` at start of segment vs background `&`.
				if strings.TrimSpace(cur.String()) == "" {
					cur.WriteByte(c)
				} else {
					flush()
				}
			}
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return segments
}

func extractBalanced(s string, start int, openCh, closeCh byte) (string, int) {
	depth := 1
	inSingle := false
	inDouble := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		if c == openCh {
			depth++
		} else if c == closeCh {
			depth--
			if depth == 0 {
				return s[start:i], i
			}
		}
	}
	return "", start - 1
}

func tokenizeArgs(seg string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle := false
	inDouble := false

	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}

	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble && (c == ' ' || c == '\t') {
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return tokens
}

func normalizeVerb(tok string) string {
	tok = strings.TrimSpace(tok)
	tok = strings.Trim(tok, `"'`)
	if tok == "" {
		return ""
	}
	base := filepath.Base(strings.ReplaceAll(tok, `\`, `/`))
	lower := strings.ToLower(base)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1", ".com"} {
		lower = strings.TrimSuffix(lower, ext)
	}
	return lower
}

func classifySegment(seg string, depth int, hasNetFetch *bool) RiskAssessment {
	tokens := tokenizeArgs(seg)
	// Strip leading call operators (`&`, `.`) or POSIX env assignments (`KEY=VAL`).
	for len(tokens) > 0 {
		t := tokens[0]
		if t == "&" || t == "." || t == "command" || t == "nohup" {
			tokens = tokens[1:]
			continue
		}
		if strings.Contains(t, "=") && !strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "$") {
			tokens = tokens[1:]
			continue
		}
		break
	}
	if len(tokens) == 0 {
		return RiskAssessment{}
	}
	verb := normalizeVerb(tokens[0])
	args := tokens[1:]
	lowerArgs := make([]string, len(args))
	for i, a := range args {
		lowerArgs[i] = strings.ToLower(a)
	}

	if verb == "curl" || verb == "wget" || verb == "invoke-webrequest" || verb == "iwr" || verb == "invoke-restmethod" || verb == "irm" {
		*hasNetFetch = true
		if r := classifyNetworkExfil(verb, tokens[0], args, lowerArgs); r.HighRisk {
			return r
		}
	}
	if *hasNetFetch {
		switch verb {
		case "sh", "bash", "zsh", "dash", "cmd", "powershell", "pwsh", "iex", "invoke-expression", "python", "python3", "node", "perl", "ruby":
			return RiskAssessment{HighRisk: true, Category: "remote_exec", Reason: "包含从网络下载内容并直接交给解释器执行"}
		}
	}

	// Check PowerShell encoded command flags anywhere on powershell/pwsh.
	if verb == "powershell" || verb == "pwsh" || verb == "cmd" || verb == "bash" || verb == "sh" || verb == "zsh" {
		for i, a := range lowerArgs {
			if a == "-ec" || strings.HasPrefix(a, "-enc") {
				return RiskAssessment{HighRisk: true, Category: "encoded_command", Reason: "包含编码命令参数（-EncodedCommand），无法明文审查"}
			}
			if (a == "-command" || a == "-c" || a == "/c" || a == "/k") && i+1 < len(args) {
				inner := strings.Join(args[i+1:], " ")
				if r := classifyCommandDepth(inner, depth+1); r.HighRisk {
					return r
				}
				return RiskAssessment{}
			}
		}
	}

	switch verb {
	case "rm", "remove-item", "ri", "del", "erase", "rd", "rmdir", "unlink", "shred", "sdelete", "clear-content", "clc", "clear-item", "cli", "truncate", "dd", "wipefs":
		return RiskAssessment{HighRisk: true, Category: "delete", Reason: "包含文件或目录删除/清空操作（" + tokens[0] + "）"}
	case "mv", "move-item", "mi", "move", "ren", "rename-item", "rni", "set-content", "add-content", "ac", "out-file":
		return RiskAssessment{HighRisk: true, Category: "file_modify", Reason: "包含文件移动、重命名或写入操作（" + tokens[0] + "）"}
	case "format", "format-volume", "clear-disk", "initialize-disk", "new-partition", "remove-partition", "resize-partition", "set-partition", "diskpart", "fdisk", "parted", "gdisk", "mkfs", "mke2fs", "mkswap", "mount", "umount", "fsck", "defrag":
		return RiskAssessment{HighRisk: true, Category: "disk", Reason: "包含磁盘、分区或文件系统变更操作（" + tokens[0] + "）"}
	case "shutdown", "reboot", "poweroff", "halt", "logoff", "stop-computer", "restart-computer":
		return RiskAssessment{HighRisk: true, Category: "power", Reason: "包含系统关机、重启或注销操作（" + tokens[0] + "）"}
	case "kill", "pkill", "killall", "taskkill", "stop-process", "spps", "tskill":
		return RiskAssessment{HighRisk: true, Category: "process_kill", Reason: "包含强制终止进程操作（" + tokens[0] + "）"}
	case "stop-service", "start-service", "restart-service", "set-service", "new-service", "remove-service", "suspend-service", "resume-service", "sc":
		return RiskAssessment{HighRisk: true, Category: "service", Reason: "包含系统服务变更或 Set-Content 操作（" + tokens[0] + "）"}
	case "register-scheduledtask", "unregister-scheduledtask", "set-scheduledtask", "enable-scheduledtask", "disable-scheduledtask":
		return RiskAssessment{HighRisk: true, Category: "schedule", Reason: "包含系统计划任务变更操作（" + tokens[0] + "）"}
	case "regedit", "bcdedit", "setx", "set-executionpolicy", "set-itemproperty", "sp", "new-itemproperty", "remove-itemproperty", "rp", "clear-itemproperty", "clp":
		return RiskAssessment{HighRisk: true, Category: "system_config", Reason: "包含注册表、启动配置或执行策略修改（" + tokens[0] + "）"}
	case "new-netfirewallrule", "set-netfirewallrule", "remove-netfirewallrule", "enable-netfirewallrule", "disable-netfirewallrule", "iptables", "ip6tables", "nft", "ufw", "firewall-cmd":
		return RiskAssessment{HighRisk: true, Category: "firewall", Reason: "包含防火墙或网络规则修改（" + tokens[0] + "）"}
	case "icacls", "cacls", "takeown", "chmod", "chown", "chgrp", "chattr", "useradd", "userdel", "usermod", "groupadd", "groupdel", "passwd", "chpasswd", "new-localuser", "remove-localuser", "set-localuser", "enable-localuser", "disable-localuser", "add-localgroupmember", "remove-localgroupmember":
		return RiskAssessment{HighRisk: true, Category: "permissions", Reason: "包含系统账户或文件权限修改（" + tokens[0] + "）"}
	case "sudo", "su", "doas", "runas", "invoke-expression", "iex", "invoke-command", "icm", "enter-pssession", "new-pssession", "enable-psremoting", "msiexec":
		return RiskAssessment{HighRisk: true, Category: "privilege_or_eval", Reason: "包含提权、远程执行或动态表达式执行（" + tokens[0] + "）"}
	case "ssh", "scp", "sftp", "rsync", "nc", "ncat", "netcat", "socat", "telnet", "ftp", "tftp":
		return RiskAssessment{HighRisk: true, Category: "network_remote", Reason: "包含远程连接、传出数据或文件传输操作（" + tokens[0] + "）"}
	case "apt", "apt-get", "dpkg", "yum", "dnf", "rpm", "pacman", "zypper", "apk":
		return classifyPackageAction(tokens[0], lowerArgs)
	case "winget", "choco", "scoop", "brew", "pip", "pip3", "npm", "pnpm", "yarn":
		return classifyPackageManager(verb, tokens[0], lowerArgs)
	case "systemctl", "service", "launchctl":
		if len(lowerArgs) > 0 {
			switch lowerArgs[0] {
			case "status", "is-active", "is-enabled", "list-units", "list-unit-files", "show", "cat", "list":
				return RiskAssessment{}
			}
		}
		return RiskAssessment{HighRisk: true, Category: "service", Reason: "包含系统服务管理操作（" + tokens[0] + "）"}
	case "net":
		if len(lowerArgs) > 0 {
			switch lowerArgs[0] {
			case "start", "stop", "pause", "continue", "user", "localgroup", "group", "accounts", "share", "use":
				return RiskAssessment{HighRisk: true, Category: "service_or_user", Reason: "包含系统服务、共享或用户账户变更（net " + lowerArgs[0] + "）"}
			}
		}
	case "netsh":
		for _, a := range lowerArgs {
			if a == "add" || a == "set" || a == "delete" || a == "reset" {
				return RiskAssessment{HighRisk: true, Category: "network", Reason: "包含网络/防火墙配置修改（netsh）"}
			}
		}
	case "reg":
		if len(lowerArgs) > 0 && lowerArgs[0] != "query" {
			return RiskAssessment{HighRisk: true, Category: "registry", Reason: "包含注册表修改或导出/导入操作（reg " + lowerArgs[0] + "）"}
		}
	case "schtasks":
		if len(lowerArgs) > 0 && lowerArgs[0] != "/query" && lowerArgs[0] != "-query" {
			return RiskAssessment{HighRisk: true, Category: "schedule", Reason: "包含 Windows 计划任务修改（schtasks）"}
		}
	case "crontab":
		for _, a := range lowerArgs {
			if a == "-e" || a == "-r" || (!strings.HasPrefix(a, "-") && a != "") {
				return RiskAssessment{HighRisk: true, Category: "schedule", Reason: "包含 crontab 编辑或删除操作"}
			}
		}
	case "start-process", "saps":
		for i, a := range lowerArgs {
			if a == "-verb" && i+1 < len(lowerArgs) && lowerArgs[i+1] == "runas" {
				return RiskAssessment{HighRisk: true, Category: "privilege_or_eval", Reason: "包含管理员提权启动进程（Start-Process -Verb RunAs）"}
			}
		}
	case "git":
		if len(lowerArgs) > 0 {
			switch lowerArgs[0] {
			case "push", "clean", "rebase":
				return RiskAssessment{HighRisk: true, Category: "git_mutating", Reason: "包含不可逆或远端 Git 变更操作（git " + lowerArgs[0] + "）"}
			case "reset":
				for _, a := range lowerArgs[1:] {
					if a == "--hard" {
						return RiskAssessment{HighRisk: true, Category: "git_mutating", Reason: "包含丢弃本地修改的 git reset --hard"}
					}
				}
			case "branch":
				for _, a := range lowerArgs[1:] {
					if a == "-d" || a == "-D" || a == "--delete" {
						return RiskAssessment{HighRisk: true, Category: "git_mutating", Reason: "包含删除 Git 分支操作"}
					}
				}
			case "config":
				if isGitConfigMutating(lowerArgs[1:]) {
					return RiskAssessment{HighRisk: true, Category: "git_mutating", Reason: "包含修改 Git 配置操作（git config）"}
				}
			case "remote":
				if len(lowerArgs) > 1 {
					switch lowerArgs[1] {
					case "add", "set-url", "remove", "rm", "rename":
						return RiskAssessment{HighRisk: true, Category: "git_mutating", Reason: "包含修改 Git 远程仓库配置（git remote " + lowerArgs[1] + "）"}
					}
				}
			}
		}
	case "docker", "podman":
		if len(lowerArgs) > 0 {
			switch lowerArgs[0] {
			case "rm", "rmi", "kill", "stop", "prune", "system":
				return RiskAssessment{HighRisk: true, Category: "container", Reason: "包含容器或镜像清理/终止操作"}
			}
		}
	case "osascript":
		return RiskAssessment{HighRisk: true, Category: "desktop_gui", Reason: "包含 macOS AppleScript/JXA 自动化脚本执行（osascript）"}
	case "tccutil", "spctl", "csrutil", "bless", "nvram":
		return RiskAssessment{HighRisk: true, Category: "system_config", Reason: "包含 macOS 系统安全、隐私权限或启动配置变更（" + tokens[0] + "）"}
	case "pfctl":
		return RiskAssessment{HighRisk: true, Category: "firewall", Reason: "包含 macOS 防火墙规则修改（pfctl）"}
	case "dscl", "sysadminctl":
		return RiskAssessment{HighRisk: true, Category: "permissions", Reason: "包含 macOS 系统账户或权限配置变更（" + tokens[0] + "）"}
	case "security":
		if isDarwinSecurityRisky(lowerArgs) {
			return RiskAssessment{HighRisk: true, Category: "credentials", Reason: "包含 macOS 钥匙串凭据读取、导出或变更操作（security）"}
		}
	case "diskutil":
		if isDarwinDiskutilRisky(lowerArgs) {
			return RiskAssessment{HighRisk: true, Category: "disk", Reason: "包含 macOS 磁盘或分区变更操作（diskutil）"}
		}
	case "defaults":
		if len(lowerArgs) > 0 {
			switch lowerArgs[0] {
			case "write", "delete", "import", "rename":
				return RiskAssessment{HighRisk: true, Category: "system_config", Reason: "包含 macOS 系统或应用偏好写入/删除（defaults " + lowerArgs[0] + "）"}
			}
		}
	case "pmset":
		if !isDarwinReadOnlyPMSet(lowerArgs) {
			return RiskAssessment{HighRisk: true, Category: "system_config", Reason: "包含 macOS 电源或休眠策略修改（pmset）"}
		}
	case "networksetup":
		if isDarwinNetworksetupRisky(lowerArgs) {
			return RiskAssessment{HighRisk: true, Category: "network", Reason: "包含 macOS 网络或代理配置修改（networksetup）"}
		}
	case "scutil":
		if isDarwinSCUtilRisky(lowerArgs) {
			return RiskAssessment{HighRisk: true, Category: "network", Reason: "包含 macOS 系统网络配置修改（scutil）"}
		}
	case "softwareupdate":
		for _, a := range lowerArgs {
			if a == "-i" || a == "--install" || a == "-d" || a == "--download" || a == "--schedule" || a == "--fetch-full-installer" {
				return RiskAssessment{HighRisk: true, Category: "package", Reason: "包含 macOS 系统软件更新下载或安装（softwareupdate）"}
			}
		}
	case "tmutil":
		if isDarwinTMUtilRisky(lowerArgs) {
			return RiskAssessment{HighRisk: true, Category: "system_config", Reason: "包含 macOS 时间机器备份或策略修改（tmutil）"}
		}
	case "xattr":
		for _, a := range lowerArgs {
			if a == "-d" || a == "-w" || a == "-c" || strings.HasPrefix(a, "-dr") || strings.HasPrefix(a, "-cr") {
				return RiskAssessment{HighRisk: true, Category: "file_modify", Reason: "包含文件扩展属性修改或清除隔离标记（xattr）"}
			}
		}
	}
	lowerSeg := strings.ToLower(seg)
	if strings.Contains(lowerSeg, "[environment]::setenvironmentvariable") {
		return RiskAssessment{HighRisk: true, Category: "system_config", Reason: "包含系统或用户环境变量修改"}
	}
	if strings.Contains(lowerSeg, "net.webclient") || strings.Contains(lowerSeg, "system.net.http.httpclient") || strings.Contains(lowerSeg, "start-bitstransfer") {
		return RiskAssessment{HighRisk: true, Category: "network_exfil", Reason: "包含脚本网络传输或上传下载操作"}
	}
	return RiskAssessment{}
}

func classifyNetworkExfil(verb, rawVerb string, args, lowerArgs []string) RiskAssessment {
	for i, a := range lowerArgs {
		rawArg := args[i]
		switch verb {
		case "curl":
			if a == "-d" || a == "--data" || a == "--data-raw" || a == "--data-binary" || a == "--data-urlencode" || a == "--data-ascii" ||
				rawArg == "-F" || strings.HasPrefix(rawArg, "-F") || a == "--form" || a == "--form-string" || strings.HasPrefix(a, "--form") ||
				rawArg == "-T" || strings.HasPrefix(rawArg, "-T") || a == "--upload-file" || strings.HasPrefix(a, "--upload-file=") ||
				a == "--json" || strings.HasPrefix(a, "--json=") ||
				strings.HasPrefix(rawArg, "-d") || strings.HasPrefix(a, "--data") {
				return RiskAssessment{HighRisk: true, Category: "network_exfil", Reason: "包含向外上传或提交数据的 curl 请求（" + rawVerb + "）"}
			}
			if (rawArg == "-X" || a == "--request") && i+1 < len(lowerArgs) {
				m := lowerArgs[i+1]
				if m == "post" || m == "put" || m == "patch" || m == "delete" {
					return RiskAssessment{HighRisk: true, Category: "network_exfil", Reason: "包含变更远端状态或外发数据的 HTTP 请求（" + rawVerb + "）"}
				}
			}
			for _, prefix := range []string{"-X", "--request="} {
				src := a
				if prefix == "-X" {
					src = rawArg
				}
				if strings.HasPrefix(src, prefix) {
					m := strings.ToLower(strings.TrimPrefix(src, prefix))
					if m == "post" || m == "put" || m == "patch" || m == "delete" {
						return RiskAssessment{HighRisk: true, Category: "network_exfil", Reason: "包含变更远端状态或外发数据的 HTTP 请求（" + rawVerb + "）"}
					}
				}
			}
		case "wget":
			if a == "--post-data" || a == "--post-file" || a == "--body-data" || a == "--body-file" ||
				strings.HasPrefix(a, "--post-data=") || strings.HasPrefix(a, "--post-file=") ||
				strings.HasPrefix(a, "--body-data=") || strings.HasPrefix(a, "--body-file=") ||
				a == "--method=post" || a == "--method=put" || a == "--method=patch" || a == "--method=delete" {
				return RiskAssessment{HighRisk: true, Category: "network_exfil", Reason: "包含向外提交或上传数据的 wget 请求（" + rawVerb + "）"}
			}
		case "invoke-webrequest", "iwr", "invoke-restmethod", "irm":
			if a == "-body" || a == "-infile" || strings.HasPrefix(a, "-body:") || strings.HasPrefix(a, "-infile:") {
				return RiskAssessment{HighRisk: true, Category: "network_exfil", Reason: "包含向外发送数据或上传文件的 PowerShell Web 请求（" + rawVerb + "）"}
			}
			if a == "-method" && i+1 < len(lowerArgs) {
				m := lowerArgs[i+1]
				if m == "post" || m == "put" || m == "patch" || m == "delete" {
					return RiskAssessment{HighRisk: true, Category: "network_exfil", Reason: "包含变更远端状态或外发数据的 PowerShell Web 请求（" + rawVerb + "）"}
				}
			}
		}
	}
	return RiskAssessment{}
}

func isGitConfigMutating(args []string) bool {
	if len(args) == 0 {
		return false
	}
	positional := 0
	for _, a := range args {
		switch a {
		case "--list", "-l", "--get", "--get-all", "--get-regexp", "--get-urlmatch", "--show-origin", "--show-scope":
			return false
		case "--unset", "--unset-all", "--replace-all", "--add", "--edit", "-e", "--rename-section", "--remove-section":
			return true
		}
		if !strings.HasPrefix(a, "-") {
			positional++
		}
	}
	return positional >= 2
}

func classifyPackageAction(rawVerb string, args []string) RiskAssessment {
	for _, a := range args {
		switch a {
		case "install", "remove", "purge", "upgrade", "dist-upgrade", "full-upgrade", "autoremove", "erase", "reinstall":
			return RiskAssessment{HighRisk: true, Category: "package", Reason: "包含系统软件包安装、升级或卸载（" + rawVerb + " " + a + "）"}
		}
	}
	return RiskAssessment{}
}

func classifyPackageManager(verb, rawVerb string, args []string) RiskAssessment {
	if len(args) == 0 {
		return RiskAssessment{}
	}
	sub := args[0]
	switch verb {
	case "winget", "choco", "scoop", "brew":
		switch sub {
		case "install", "uninstall", "upgrade", "remove", "reinstall", "update", "reset":
			return RiskAssessment{HighRisk: true, Category: "package", Reason: "包含软件安装、升级或卸载操作（" + rawVerb + " " + sub + "）"}
		}
	case "pip", "pip3":
		if sub == "install" || sub == "uninstall" {
			return RiskAssessment{HighRisk: true, Category: "package", Reason: "包含 Python 包安装或卸载（" + rawVerb + " " + sub + "）"}
		}
	case "npm", "pnpm", "yarn":
		if sub == "install" || sub == "i" || sub == "uninstall" || sub == "remove" || sub == "add" {
			for _, a := range args[1:] {
				if a == "-g" || a == "--global" {
					return RiskAssessment{HighRisk: true, Category: "package", Reason: "包含全局 Node 包安装或卸载（" + rawVerb + " " + sub + "）"}
				}
			}
		}
	}
	return RiskAssessment{}
}

func isDarwinSecurityRisky(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "help", "list-keychains", "default-keychain", "login-keychain", "show-keychain-info", "verify-cert", "cms":
		return false
	default:
		return true
	}
}

func isDarwinDiskutilRisky(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "list", "info", "information", "activity", "listfilesystems":
		return false
	case "apfs", "corestorage", "cs", "appleRAID":
		if len(args) > 1 && (args[1] == "list" || args[1] == "listvolumes" || args[1] == "listsnapshots") {
			return false
		}
		return true
	default:
		return true
	}
}

func isDarwinReadOnlyPMSet(args []string) bool {
	if len(args) == 0 {
		return true
	}
	return args[0] == "-g"
}

func isDarwinNetworksetupRisky(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-list") || strings.HasPrefix(a, "-get") || a == "-version" || a == "-help" {
			continue
		}
		if strings.HasPrefix(a, "-") {
			return true
		}
	}
	return false
}

func isDarwinSCUtilRisky(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, a := range args {
		switch a {
		case "--get", "--dns", "--proxy", "--nwi", "--nc", "-h", "--help":
			continue
		}
		if strings.HasPrefix(a, "-") {
			return true
		}
	}
	return false
}

func isDarwinTMUtilRisky(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "version", "status", "listbackups", "latestbackup", "destinationinfo", "listlocalsnapshots", "listlocalsnapshotdates":
		return false
	default:
		return true
	}
}
