package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(sk-[a-zA-Z0-9_-]{16,})\b`),
	regexp.MustCompile(`(?i)\b(ghp_[a-zA-Z0-9]{20,}|github_pat_[a-zA-Z0-9_]{20,})\b`),
	regexp.MustCompile(`(?i)\b(AKIA[0-9A-Z]{16})\b`),
	regexp.MustCompile(`(?i)\b(AIza[0-9A-Za-z_-]{25,})\b`),
	regexp.MustCompile(`(?i)\b(xox[baprs]-[0-9A-Za-z-]{16,})\b`),
	regexp.MustCompile(`(?i)(bearer\s+)[a-zA-Z0-9._-]{20,}`),
	regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
}

// ScrubSensitiveText redacts API keys, tokens, and private keys before storing or sending to memory models.
func ScrubSensitiveText(text string) (string, bool) {
	cleaned := text
	changed := false
	for _, re := range secretPatterns {
		if re.MatchString(cleaned) {
			changed = true
			if strings.Contains(re.String(), "bearer") {
				cleaned = re.ReplaceAllString(cleaned, "${1}[REDACTED]")
			} else {
				cleaned = re.ReplaceAllString(cleaned, "[REDACTED_SECRET]")
			}
		}
	}
	return strings.TrimSpace(cleaned), changed
}

// IsTrivialTurn avoids wasting LLM extraction tokens on pure acknowledgments, counting/test pings, or tiny greetings.
func IsTrivialTurn(prompt, reply string) bool {
	p := normalizeShort(prompt)
	r := normalizeShort(reply)
	if len([]rune(p)) == 0 && len([]rune(r)) == 0 {
		return true
	}
	trivialPhrases := map[string]bool{
		"你好": true, "您好": true, "在吗": true, "好的": true, "收到": true,
		"谢谢": true, "ok": true, "yes": true, "no": true, "hi": true, "hello": true,
		"thanks": true, "thank you": true, "继续": true, "明白了": true,
		"报数": true, "测试": true, "test": true, "ping": true,
	}
	if trivialPhrases[p] && len([]rune(r)) < 80 {
		return true
	}
	if isDigitsOrSymbolsOnly(p) && len([]rune(r)) < 80 {
		return true
	}
	if len([]rune(p)) <= 4 && len([]rune(r)) < 80 {
		return true
	}
	return len([]rune(p))+len([]rune(r)) < 24
}

func isDigitsOrSymbolsOnly(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func normalizeShort(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	return strings.Trim(s, "。.!！?？,，~ ")
}

func ContentHash(text string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	sum := sha256.Sum256([]byte(strings.Join(fields, " ")))
	return hex.EncodeToString(sum[:])
}

var (
	backtickEntityRe = regexp.MustCompile("`([^`\\n]{2,48})`")
	asciiIdentRe     = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9_./:-]{2,40}\b`)
)

// ExtractEntities extracts deterministic domain entities (paths, identifiers, URLs, backticks, CJK terms)
// at zero LLM cost for graph association linking.
func ExtractEntities(text string) []string {
	seen := make(map[string]bool)
	var entities []string
	add := func(raw string) {
		val := strings.TrimSpace(raw)
		if val == "" || len(val) < 2 || len(val) > 64 {
			return
		}
		key := strings.ToLower(val)
		if seen[key] {
			return
		}
		seen[key] = true
		entities = append(entities, val)
	}
	for _, m := range backtickEntityRe.FindAllStringSubmatch(text, 8) {
		add(m[1])
	}
	for _, m := range asciiIdentRe.FindAllString(text, 12) {
		lower := strings.ToLower(m)
		if isCommonStopWord(lower) {
			continue
		}
		// Prefer technical/proper tokens containing punctuation or uppercase.
		if strings.ContainsAny(m, "._/-:") || unicode.IsUpper(rune(m[0])) {
			add(m)
		}
	}
	if len(entities) > 12 {
		entities = entities[:12]
	}
	return entities
}

func isCommonStopWord(w string) bool {
	switch w {
	case "the", "and", "for", "with", "that", "this", "from", "have", "will", "not", "are", "you":
		return true
	}
	return false
}
