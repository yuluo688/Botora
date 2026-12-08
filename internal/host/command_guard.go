package host

import (
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const maxShellGuardDepth = 4

type guardWord struct {
	text    string
	dynamic bool
}

var protectedOSRootDirs = map[string]struct{}{
	"/bin":   {},
	"/boot":  {},
	"/dev":   {},
	"/etc":   {},
	"/home":  {},
	"/lib":   {},
	"/lib64": {},
	"/opt":   {},
	"/proc":  {},
	"/root":  {},
	"/run":   {},
	"/sbin":  {},
	"/srv":   {},
	"/sys":   {},
	"/usr":   {},
	"/var":   {},
}

var blockDevicePrefixes = []string{
	"/dev/sd",
	"/dev/vd",
	"/dev/xvd",
	"/dev/hd",
	"/dev/nvme",
	"/dev/mmcblk",
	"/dev/md",
	"/dev/dm-",
	"/dev/mapper/",
}

var botoraCriticalFiles = map[string]struct{}{
	"botora.sqlite":     {},
	"botora.sqlite-wal": {},
	"botora.sqlite-shm": {},
	".botora.lock":      {},
}

// CheckFullAutoCommand applies narrow, non-interactive safety guardrails for
// host_control=full shell execution without blocking normal automation.
func CheckFullAutoCommand(command, cwd, dataDir, workspace string) error {
	if runtime.GOOS == "windows" {
		return checkWindowsFullAutoCommand(command, dataDir, workspace)
	}
	if err := CheckShellCommand(command, cwd, dataDir, workspace); err != nil {
		return err
	}
	var resolvedData, resolvedWS, resolvedCwd string
	if dataDir != "" {
		resolvedData = evalLongestPrefix(dataDir)
	}
	if workspace != "" {
		resolvedWS = evalLongestPrefix(workspace)
	}
	if cwd != "" {
		resolvedCwd = evalLongestPrefix(cwd)
	}
	if resolvedData != dataDir || resolvedWS != workspace || resolvedCwd != cwd {
		return CheckShellCommand(command, resolvedCwd, resolvedData, resolvedWS)
	}
	return nil
}

func checkWindowsFullAutoCommand(command, dataDir, workspace string) error {
	if dataDir == "" {
		return nil
	}
	lower := strings.ToLower(command)
	if strings.Contains(lower, ".application-key") {
		normData := normalizeGuardPath(dataDir, "")
		normWS := normalizeGuardPath(workspace, "")
		if normData != "" && (normWS == "" || !guardPathWithin(normData+"/.application-key", normWS)) {
			return errors.New("安全红线拦截：全自动命令禁止直接访问或修改 Botora 加密密钥（.application-key）")
		}
	}
	return nil
}

// CheckShellCommand parses a POSIX/Bash shell command into an AST and rejects
// only unambiguous catastrophic operations or direct tampering with Botora's
// critical internal state/key files.
func CheckShellCommand(command, cwd, dataDir, workspace string) error {
	return checkShellCommandAST(command, cwd, dataDir, workspace, 0)
}

func checkShellCommandAST(command, cwd, dataDir, workspace string, depth int) error {
	if depth > maxShellGuardDepth {
		return errors.New("安全红线拦截：嵌套 shell -c 层级过深")
	}
	parser := syntax.NewParser(syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(command), "")
	if err != nil {
		// Do not guess or reject commands that fail AST parsing; let the target shell handle them.
		return nil
	}

	normCwd := normalizeGuardPath(cwd, "")
	normData := normalizeGuardPath(dataDir, "")
	normWS := normalizeGuardPath(workspace, "")

	var guardErr error
	syntax.Walk(file, func(node syntax.Node) bool {
		if guardErr != nil || node == nil {
			return false
		}
		switch n := node.(type) {
		case *syntax.FuncDecl:
			if isForkBombFunc(n) {
				guardErr = errors.New("安全红线拦截：检测到 fork 炸弹模式")
				return false
			}
		case *syntax.Redirect:
			if err := checkRedirect(n, normCwd, normData, normWS); err != nil {
				guardErr = err
				return false
			}
		case *syntax.CallExpr:
			if err := checkCallExpr(n, normCwd, normData, normWS, depth); err != nil {
				guardErr = err
				return false
			}
		}
		return true
	})
	return guardErr
}

func isForkBombFunc(fn *syntax.FuncDecl) bool {
	if fn == nil || fn.Body == nil {
		return false
	}
	names := make(map[string]struct{})
	if fn.Name != nil && fn.Name.Value != "" {
		names[fn.Name.Value] = struct{}{}
	}
	for _, lit := range fn.Names {
		if lit != nil && lit.Value != "" {
			names[lit.Value] = struct{}{}
		}
	}
	if len(names) == 0 {
		return false
	}

	found := false
	syntax.Walk(fn.Body, func(node syntax.Node) bool {
		if found || node == nil {
			return false
		}
		stmt, ok := node.(*syntax.Stmt)
		if !ok || !stmt.Background {
			return true
		}
		bin, ok := stmt.Cmd.(*syntax.BinaryCmd)
		if !ok || (bin.Op != syntax.Pipe && bin.Op != syntax.PipeAll) {
			return true
		}
		selfCalls := 0
		syntax.Walk(bin, func(inner syntax.Node) bool {
			call, ok := inner.(*syntax.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			w := extractGuardWord(call.Args[0])
			if !w.dynamic {
				if _, match := names[w.text]; match {
					selfCalls++
				}
			}
			return true
		})
		if selfCalls >= 2 {
			found = true
			return false
		}
		return true
	})
	return found
}

func checkRedirect(r *syntax.Redirect, normCwd, normData, normWS string) error {
	if r == nil || r.Word == nil {
		return nil
	}
	w := extractGuardWord(r.Word)
	if w.dynamic || w.text == "" {
		return nil
	}
	target := normalizeGuardPath(expandLeadingTilde(w.text), normCwd)
	if isBotoraSecretKeyPath(target, normData, normWS) {
		return fmt.Errorf("安全红线拦截：禁止通过重定向访问 Botora 加密密钥（%s）", target)
	}
	switch r.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.AppClob, syntax.RdrAll, syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob, syntax.RdrInOut:
		if isCriticalBlockDevice(target) {
			return fmt.Errorf("安全红线拦截：禁止直接重定向写入物理块设备（%s）", target)
		}
		if isBotoraCriticalStatePath(target, normData, normWS) {
			return fmt.Errorf("安全红线拦截：禁止直接重定向覆盖 Botora 内部状态文件（%s）", target)
		}
	}
	return nil
}

func checkCallExpr(call *syntax.CallExpr, normCwd, normData, normWS string, depth int) error {
	if call == nil || len(call.Args) == 0 {
		return nil
	}
	words := make([]guardWord, 0, len(call.Args))
	for _, arg := range call.Args {
		words = append(words, extractGuardWord(arg))
	}
	words = unwrapCommandWrappers(words)
	if len(words) == 0 || words[0].dynamic || words[0].text == "" {
		return nil
	}

	cmdName := guardPathBase(words[0].text)
	args := words[1:]

	// Recursively inspect nested inline shell invocations (sh -c / bash -lc / ...).
	if isPosixShellName(cmdName) {
		if script, ok := extractInlineShellScript(args); ok && !script.dynamic && script.text != "" {
			if err := checkShellCommandAST(script.text, normCwd, normData, normWS, depth+1); err != nil {
				return err
			}
		}
	}

	// Never allow reading/copying/modifying Botora's master encryption key via shell args.
	for _, arg := range args {
		if arg.dynamic || arg.text == "" {
			continue
		}
		p := resolveArgPath(arg.text, normCwd)
		if isBotoraSecretKeyPath(p, normData, normWS) {
			return fmt.Errorf("安全红线拦截：禁止直接访问或修改 Botora 加密密钥（%s）", p)
		}
	}

	switch cmdName {
	case "rm", "rmdir", "unlink":
		return checkDeleteCommand(args, normCwd, normData, normWS)
	case "chmod", "chown", "chgrp":
		return checkPermCommand(cmdName, args, normCwd, normData, normWS)
	case "mkfs", "mke2fs", "wipefs", "blkdiscard":
		return checkBlockFormatCommand(cmdName, args)
	case "dd":
		return checkDDCommand(args, normCwd, normData, normWS)
	case "mv", "truncate", "shred":
		return checkMutatingStateArgs(cmdName, args, normCwd, normData, normWS)
	case "cp", "ln":
		return checkCopyDestBotoraState(cmdName, args, normCwd, normData, normWS)
	default:
		if strings.HasPrefix(cmdName, "mkfs.") {
			return checkBlockFormatCommand(cmdName, args)
		}
	}
	return nil
}

func checkDeleteCommand(args []guardWord, normCwd, normData, normWS string) error {
	for _, arg := range positionalArgs(args, nil) {
		if arg.dynamic || arg.text == "" {
			continue
		}
		p := resolveArgPath(arg.text, normCwd)
		if p == "/" || p == "/*" || p == "/." {
			return errors.New("安全红线拦截：禁止删除系统根目录 /")
		}
		if strings.HasSuffix(p, "/*") {
			parent := strings.TrimSuffix(p, "/*")
			if parent == "" {
				return errors.New("安全红线拦截：禁止执行根目录通配删除 /*")
			}
			if _, protected := protectedOSRootDirs[parent]; protected {
				return fmt.Errorf("安全红线拦截：禁止清空系统顶层目录（%s/*）", parent)
			}
			if guardPathEqual(parent, normData) {
				return fmt.Errorf("安全红线拦截：禁止清空 Botora 数据目录（%s/*）", normData)
			}
			continue
		}
		if _, protected := protectedOSRootDirs[p]; protected {
			return fmt.Errorf("安全红线拦截：禁止删除系统顶层目录（%s）", p)
		}
		if guardPathEqual(p, normData) {
			return fmt.Errorf("安全红线拦截：禁止删除 Botora 数据目录（%s）", p)
		}
		if isBotoraCriticalStatePath(p, normData, normWS) {
			return fmt.Errorf("安全红线拦截：禁止删除 Botora 内部状态文件（%s）", p)
		}
	}
	return nil
}

func checkPermCommand(cmdName string, args []guardWord, normCwd, normData, normWS string) error {
	pos := positionalArgs(args, map[string]bool{})
	hasReference := false
	for _, a := range args {
		if !a.dynamic && (a.text == "--reference" || strings.HasPrefix(a.text, "--reference=")) {
			hasReference = true
			break
		}
	}
	startIdx := 1
	if hasReference {
		startIdx = 0
	}
	for i := startIdx; i < len(pos); i++ {
		arg := pos[i]
		if arg.dynamic || arg.text == "" {
			continue
		}
		p := resolveArgPath(arg.text, normCwd)
		if p == "/" || p == "/*" {
			return fmt.Errorf("安全红线拦截：禁止对根目录 / 执行 %s", cmdName)
		}
		if isBotoraCriticalStatePath(p, normData, normWS) {
			return fmt.Errorf("安全红线拦截：禁止修改 Botora 内部状态文件权限（%s）", p)
		}
	}
	return nil
}

func checkBlockFormatCommand(cmdName string, args []guardWord) error {
	for _, arg := range positionalArgs(args, nil) {
		if arg.dynamic || arg.text == "" {
			continue
		}
		p := normalizeGuardPath(arg.text, "")
		if isCriticalBlockDevice(p) {
			return fmt.Errorf("安全红线拦截：禁止对物理块设备执行 %s（%s）", cmdName, p)
		}
	}
	return nil
}

func checkDDCommand(args []guardWord, normCwd, normData, normWS string) error {
	for _, arg := range args {
		if arg.dynamic {
			continue
		}
		if !strings.HasPrefix(arg.text, "of=") {
			continue
		}
		outTarget := strings.TrimPrefix(arg.text, "of=")
		if outTarget == "" {
			continue
		}
		p := resolveArgPath(outTarget, normCwd)
		if isCriticalBlockDevice(p) {
			return fmt.Errorf("安全红线拦截：禁止使用 dd 直接覆写物理块设备（%s）", p)
		}
		if guardPathEqual(p, normData) || isBotoraCriticalStatePath(p, normData, normWS) {
			return fmt.Errorf("安全红线拦截：禁止使用 dd 覆写 Botora 内部状态文件（%s）", p)
		}
	}
	return nil
}

func checkMutatingStateArgs(cmdName string, args []guardWord, normCwd, normData, normWS string) error {
	for _, arg := range positionalArgs(args, nil) {
		if arg.dynamic || arg.text == "" {
			continue
		}
		p := resolveArgPath(arg.text, normCwd)
		if guardPathEqual(p, normData) && (cmdName == "mv" || cmdName == "truncate" || cmdName == "shred") {
			return fmt.Errorf("安全红线拦截：禁止对 Botora 数据目录执行 %s（%s）", cmdName, p)
		}
		if isBotoraCriticalStatePath(p, normData, normWS) {
			return fmt.Errorf("安全红线拦截：禁止直接通过 %s 操作 Botora 内部状态文件（%s）", cmdName, p)
		}
	}
	return nil
}

func checkCopyDestBotoraState(cmdName string, args []guardWord, normCwd, normData, normWS string) error {
	pos := positionalArgs(args, map[string]bool{"-t": true, "--target-directory": true})
	// Also inspect -t / --target-directory values directly.
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.dynamic {
			continue
		}
		var dirVal string
		if a.text == "-t" && i+1 < len(args) && !args[i+1].dynamic {
			dirVal = args[i+1].text
		} else if strings.HasPrefix(a.text, "--target-directory=") {
			dirVal = strings.TrimPrefix(a.text, "--target-directory=")
		}
		if dirVal != "" {
			p := resolveArgPath(dirVal, normCwd)
			if guardPathEqual(p, normData) {
				return fmt.Errorf("安全红线拦截：禁止使用 %s 直接覆盖 Botora 数据目录根路径（%s）", cmdName, p)
			}
		}
	}
	if len(pos) < 2 {
		return nil
	}
	dest := pos[len(pos)-1]
	if dest.dynamic || dest.text == "" {
		return nil
	}
	p := resolveArgPath(dest.text, normCwd)
	if isBotoraCriticalStatePath(p, normData, normWS) {
		return fmt.Errorf("安全红线拦截：禁止使用 %s 覆盖 Botora 内部状态文件（%s）", cmdName, p)
	}
	return nil
}

func isPosixShellName(name string) bool {
	switch name {
	case "sh", "bash", "dash", "zsh", "ash", "ksh":
		return true
	default:
		return false
	}
}

func extractInlineShellScript(args []guardWord) (guardWord, bool) {
	sawC := false
	skipNext := false
	for i := 0; i < len(args); i++ {
		if skipNext {
			skipNext = false
			continue
		}
		a := args[i]
		if a.dynamic {
			if sawC {
				return a, true
			}
			return guardWord{}, false
		}
		if a.text == "--" {
			if sawC && i+1 < len(args) {
				return args[i+1], true
			}
			return guardWord{}, false
		}
		if strings.HasPrefix(a.text, "-") && len(a.text) > 1 && !strings.HasPrefix(a.text, "--") {
			if a.text == "-o" {
				skipNext = true
				continue
			}
			if strings.ContainsRune(a.text[1:], 'c') {
				sawC = true
			}
			continue
		}
		if strings.HasPrefix(a.text, "+") && len(a.text) > 1 {
			if a.text == "+o" {
				skipNext = true
			}
			continue
		}
		if sawC {
			return a, true
		}
		// First non-flag argument is a script file path, not an inline -c command.
		return guardWord{}, false
	}
	return guardWord{}, false
}

func unwrapCommandWrappers(words []guardWord) []guardWord {
	for len(words) > 0 {
		if words[0].dynamic || words[0].text == "" {
			return words
		}
		cmd := guardPathBase(words[0].text)
		switch cmd {
		case "sudo":
			words = skipCommandFlags(words[1:], map[string]bool{
				"-u": true, "-g": true, "-h": true, "-p": true, "-r": true,
				"-t": true, "-U": true, "-C": true, "-D": true, "-T": true,
				"--user": true, "--group": true, "--host": true, "--prompt": true, "--role": true, "--type": true,
			})
		case "env":
			rest := skipCommandFlags(words[1:], map[string]bool{
				"-u": true, "-C": true, "-S": true, "--unset": true, "--chdir": true,
			})
			for len(rest) > 0 && !rest[0].dynamic && strings.Contains(rest[0].text, "=") && !strings.HasPrefix(rest[0].text, "-") {
				rest = rest[1:]
			}
			words = rest
		case "command":
			for _, w := range words[1:] {
				if !w.dynamic && w.text == "--" {
					break
				}
				if !w.dynamic && (w.text == "-v" || w.text == "-V") {
					// Querying command resolution only, not executing.
					return nil
				}
			}
			words = skipCommandFlags(words[1:], nil)
		case "nohup", "time", "setsid":
			words = skipCommandFlags(words[1:], nil)
		case "nice":
			words = skipCommandFlags(words[1:], map[string]bool{"-n": true, "--adjustment": true})
		case "ionice":
			words = skipCommandFlags(words[1:], map[string]bool{"-c": true, "-n": true, "-p": true, "-P": true, "-u": true})
		case "stdbuf":
			words = skipCommandFlags(words[1:], map[string]bool{"-i": true, "-o": true, "-e": true})
		case "timeout":
			rest := skipCommandFlags(words[1:], map[string]bool{"-k": true, "-s": true, "--kill-after": true, "--signal": true})
			if len(rest) == 0 {
				return nil
			}
			// Skip the timeout duration operand.
			words = rest[1:]
		default:
			return words
		}
	}
	return words
}

func skipCommandFlags(args []guardWord, takesArg map[string]bool) []guardWord {
	i := 0
	for i < len(args) {
		a := args[i]
		if a.dynamic {
			return args[i:]
		}
		if a.text == "--" {
			return args[i+1:]
		}
		if !strings.HasPrefix(a.text, "-") || len(a.text) == 1 {
			return args[i:]
		}
		if takesArg != nil && takesArg[a.text] {
			i += 2
			continue
		}
		i++
	}
	return nil
}

func positionalArgs(args []guardWord, takesArg map[string]bool) []guardWord {
	var out []guardWord
	afterDoubleDash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !afterDoubleDash && !a.dynamic {
			if a.text == "--" {
				afterDoubleDash = true
				continue
			}
			if strings.HasPrefix(a.text, "-") && len(a.text) > 1 {
				if takesArg != nil && takesArg[a.text] {
					i++
				}
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

func extractGuardWord(w *syntax.Word) guardWord {
	if w == nil {
		return guardWord{}
	}
	var b strings.Builder
	dynamic := false
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(unescapeUnquotedLit(p.Value))
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, qp := range p.Parts {
				if lit, ok := qp.(*syntax.Lit); ok {
					b.WriteString(unescapeDoubleQuotedLit(lit.Value))
				} else {
					dynamic = true
				}
			}
		default:
			dynamic = true
		}
	}
	return guardWord{text: b.String(), dynamic: dynamic}
}

func unescapeUnquotedLit(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func unescapeDoubleQuotedLit(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			if next == '"' || next == '\\' || next == '$' || next == '`' || next == '\n' {
				i++
				b.WriteByte(next)
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func expandLeadingTilde(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	rest := strings.TrimLeft(p[1:], `/\`)
	if rest == "" {
		return home
	}
	return strings.TrimRight(strings.ReplaceAll(home, "\\", "/"), "/") + "/" + rest
}

func resolveArgPath(raw, normCwd string) string {
	return normalizeGuardPath(expandLeadingTilde(raw), normCwd)
}

func normalizeGuardPath(raw, normCwd string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\\", "/")
	isAbs := strings.HasPrefix(s, "/") || isWindowsDrivePath(s)
	if !isAbs && normCwd != "" {
		s = strings.TrimRight(normCwd, "/") + "/" + s
	}
	cleaned := path.Clean(s)
	if len(cleaned) > 1 {
		cleaned = strings.TrimRight(cleaned, "/")
	}
	return cleaned
}

func isWindowsDrivePath(p string) bool {
	return len(p) >= 3 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' && p[2] == '/'
}

func guardPathBase(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	return path.Base(s)
}

func guardPathWithin(target, dir string) bool {
	if target == "" || dir == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		target = strings.ToLower(target)
		dir = strings.ToLower(dir)
	}
	if target == dir {
		return true
	}
	if dir == "/" {
		return strings.HasPrefix(target, "/")
	}
	return strings.HasPrefix(target, dir+"/")
}

func guardPathEqual(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func isCriticalBlockDevice(p string) bool {
	for _, prefix := range blockDevicePrefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func isBotoraSecretKeyPath(normTarget, normData, normWS string) bool {
	if normData == "" || normTarget == "" {
		return false
	}
	if normWS != "" && guardPathWithin(normTarget, normWS) {
		return false
	}
	return guardPathEqual(normTarget, normData+"/.application-key")
}

func isBotoraCriticalStatePath(normTarget, normData, normWS string) bool {
	if normData == "" || normTarget == "" {
		return false
	}
	if normWS != "" && guardPathWithin(normTarget, normWS) {
		return false
	}
	if !guardPathWithin(normTarget, normData) {
		return false
	}
	base := path.Base(normTarget)
	if runtime.GOOS == "windows" {
		base = strings.ToLower(base)
	}
	// Only guard critical files directly inside dataDir root.
	relDir := path.Dir(normTarget)
	if !guardPathEqual(relDir, normData) {
		return false
	}
	_, critical := botoraCriticalFiles[base]
	return critical
}
