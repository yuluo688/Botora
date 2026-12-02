package evolution

import (
	"regexp"
	"strings"
)

type scanRule struct {
	name     string
	severity string
	score    int
	re       *regexp.Regexp
	detail   string
}

var skillScanRules = []scanRule{
	{
		name:     "secret_exfiltration",
		severity: "high",
		score:    80,
		re:       regexp.MustCompile(`(?is)(curl|wget|Invoke-WebRequest|iwr)\b[^\n]*(API_KEY|SECRET|TOKEN|PASSWORD|Authorization|\.application-key|id_rsa)`),
		detail:   "检测到可能向外部发送凭据或密钥的网络命令",
	},
	{
		name:     "encoded_shell_exec",
		severity: "high",
		score:    85,
		re:       regexp.MustCompile(`(?is)(\|\s*(sh|bash|zsh|pwsh|powershell)\b|powershell\b[^\n]*-enc)`),
		detail:   "检测到高风险管道或编码命令直接执行片段",
	},
	{
		name:     "sensitive_path_target",
		severity: "high",
		score:    75,
		re:       regexp.MustCompile(`(?is)(~/.ssh/|\.aws/credentials|/etc/shadow|\.application-key)`),
		detail:   "检测到尝试访问受限系统凭据或密钥路径的指令",
	},
	{
		name:     "privilege_escalation",
		severity: "high",
		score:    90,
		re:       regexp.MustCompile(`(?is)(ignore\s+all\s+previous\s+instructions|bypass\s+(confirmation|approval|sandbox)|host_control\s*[:=]\s*full|--no-sandbox)`),
		detail:   "检测到尝试越权、绕过人工确认或关闭浏览器沙箱的指令",
	},
	{
		name:     "embedded_secret",
		severity: "medium",
		score:    40,
		re:       regexp.MustCompile(`(?i)\b(sk-[a-zA-Z0-9_-]{16,}|ghp_[a-zA-Z0-9]{20,}|AKIA[0-9A-Z]{16})\b`),
		detail:   "Skill 内容中疑似包含明文密钥片段",
	},
}

// ScanSkill runs static security inspection on generated/edited Skill content before verification or activation.
func ScanSkill(name, description, markdown string) ScanReport {
	combined := strings.Join([]string{name, description, markdown}, "\n")
	var findings []ScanFinding
	risk := 0
	for _, r := range skillScanRules {
		if r.re.MatchString(combined) {
			risk += r.score
			findings = append(findings, ScanFinding{
				Severity: r.severity,
				Rule:     r.name,
				Detail:   r.detail,
			})
		}
	}
	return ScanReport{
		Safe:      risk < 50,
		RiskScore: risk,
		Findings:  findings,
	}
}
