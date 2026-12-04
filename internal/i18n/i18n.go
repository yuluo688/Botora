// Package i18n provides lightweight multi-language localization for Botora.
package i18n

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
)

// Locale identifies a supported UI and backend message language.
type Locale string

const (
	ZhCN Locale = "zh-CN"
	ZhTW Locale = "zh-TW"
	En   Locale = "en"
	Ja   Locale = "ja"

	PreferenceSystem = "system"
	CookieName       = "botora_locale"
	HeaderName       = "X-Botora-Locale"
)

var defaultLocaleValue atomic.Value

func init() {
	defaultLocaleValue.Store(ZhCN)
}

type ctxKey struct{}

// SupportedLocales returns all built-in locales in display order.
func SupportedLocales() []Locale {
	return []Locale{ZhCN, ZhTW, En, Ja}
}

// ParseLocale normalizes a BCP-47 or OS locale tag into a supported Locale.
func ParseLocale(raw string) (Locale, bool) {
	norm := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "_", "-")))
	if norm == "" {
		return "", false
	}
	if idx := strings.IndexByte(norm, '.'); idx >= 0 {
		norm = norm[:idx]
	}
	if idx := strings.IndexByte(norm, '@'); idx >= 0 {
		norm = norm[:idx]
	}
	switch {
	case norm == "zh-tw" || norm == "zh-hk" || norm == "zh-mo" || norm == "zh-hant" || strings.HasPrefix(norm, "zh-hant-"):
		return ZhTW, true
	case norm == "zh" || norm == "zh-cn" || norm == "zh-sg" || norm == "zh-hans" || strings.HasPrefix(norm, "zh-hans-") || strings.HasPrefix(norm, "zh-"):
		return ZhCN, true
	case norm == "ja" || strings.HasPrefix(norm, "ja-"):
		return Ja, true
	case norm == "en" || strings.HasPrefix(norm, "en-"):
		return En, true
	default:
		return "", false
	}
}

// NormalizePreference validates a persisted locale preference ("system" or a supported locale).
func NormalizePreference(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, PreferenceSystem) {
		return PreferenceSystem, true
	}
	loc, ok := ParseLocale(trimmed)
	if !ok {
		return "", false
	}
	return string(loc), true
}

// DefaultLocale returns the process-wide fallback locale used when no request or context specifies one.
func DefaultLocale() Locale {
	if v, ok := defaultLocaleValue.Load().(Locale); ok && v != "" {
		return v
	}
	return ZhCN
}

// SetDefaultLocale updates the process-wide fallback locale.
func SetDefaultLocale(loc Locale) {
	if parsed, ok := ParseLocale(string(loc)); ok {
		defaultLocaleValue.Store(parsed)
		return
	}
	defaultLocaleValue.Store(ZhCN)
}

// ConfigurePreference resolves a saved preference ("system" or explicit locale) and applies it as default.
func ConfigurePreference(pref string) Locale {
	trimmed := strings.TrimSpace(pref)
	if trimmed == "" || strings.EqualFold(trimmed, PreferenceSystem) {
		loc := SystemLocale()
		SetDefaultLocale(loc)
		return loc
	}
	if loc, ok := ParseLocale(trimmed); ok {
		SetDefaultLocale(loc)
		return loc
	}
	SetDefaultLocale(ZhCN)
	return ZhCN
}

// WithLocale attaches a Locale to ctx.
func WithLocale(ctx context.Context, loc Locale) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if parsed, ok := ParseLocale(string(loc)); ok {
		return context.WithValue(ctx, ctxKey{}, parsed)
	}
	return ctx
}

// FromContext returns the Locale attached to ctx or DefaultLocale() when unset.
func FromContext(ctx context.Context) Locale {
	if ctx != nil {
		if loc, ok := ctx.Value(ctxKey{}).(Locale); ok && loc != "" {
			return loc
		}
	}
	return DefaultLocale()
}

// ParseAcceptLanguage parses an HTTP Accept-Language header into the highest-priority supported Locale.
func ParseAcceptLanguage(header string) (Locale, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", false
	}
	type candidate struct {
		loc Locale
		q   float64
		idx int
	}
	var list []candidate
	for idx, item := range strings.Split(header, ",") {
		parts := strings.Split(strings.TrimSpace(item), ";")
		tag := strings.TrimSpace(parts[0])
		if tag == "" || tag == "*" {
			continue
		}
		q := 1.0
		for _, param := range parts[1:] {
			kv := strings.SplitN(strings.TrimSpace(param), "=", 2)
			if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64); err == nil {
					q = parsed
				}
			}
		}
		if q <= 0 {
			continue
		}
		if loc, ok := ParseLocale(tag); ok {
			list = append(list, candidate{loc: loc, q: q, idx: idx})
		}
	}
	if len(list) == 0 {
		return "", false
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].q != list[j].q {
			return list[i].q > list[j].q
		}
		return list[i].idx < list[j].idx
	})
	return list[0].loc, true
}

// FromRequest resolves the target Locale for an HTTP request.
func FromRequest(r *http.Request) Locale {
	if r == nil {
		return DefaultLocale()
	}
	if raw := strings.TrimSpace(r.Header.Get(HeaderName)); raw != "" {
		if strings.EqualFold(raw, PreferenceSystem) {
			if loc, ok := ParseAcceptLanguage(r.Header.Get("Accept-Language")); ok {
				return loc
			}
			return DefaultLocale()
		}
		if loc, ok := ParseLocale(raw); ok {
			return loc
		}
	}
	if q := strings.TrimSpace(r.URL.Query().Get("locale")); q != "" {
		if loc, ok := ParseLocale(q); ok {
			return loc
		}
	}
	if c, err := r.Cookie(CookieName); err == nil {
		if loc, ok := ParseLocale(c.Value); ok {
			return loc
		}
	}
	if loc, ok := ParseAcceptLanguage(r.Header.Get("Accept-Language")); ok {
		return loc
	}
	return DefaultLocale()
}

// Tr translates a Simplified Chinese catalog string into loc.
func Tr(loc Locale, zh string) string {
	if zh == "" || loc == "" || loc == ZhCN {
		return zh
	}
	cat := catalogFor(loc)
	if cat == nil {
		return zh
	}
	if translated, ok := cat[zh]; ok && translated != "" {
		return translated
	}
	return zh
}

// Tf formats a Simplified Chinese catalog format string in loc.
func Tf(loc Locale, zhFmt string, args ...any) string {
	return fmt.Sprintf(Tr(loc, zhFmt), args...)
}

// Localize translates exact catalog strings, dynamic formatted patterns, and wrapped error chains into loc.
func Localize(loc Locale, msg string) string {
	if msg == "" || loc == "" || loc == ZhCN {
		return msg
	}
	if translated := lookupExact(loc, msg); translated != "" {
		return translated
	}
	if matched, ok := matchPattern(loc, msg); ok {
		return matched
	}
	if split, ok := localizeCompound(loc, msg); ok {
		return split
	}
	return msg
}

func lookupExact(loc Locale, msg string) string {
	cat := catalogFor(loc)
	if cat == nil {
		return ""
	}
	return cat[msg]
}

func catalogFor(loc Locale) map[string]string {
	switch loc {
	case ZhTW:
		return catalogZhTW
	case En:
		return catalogEn
	case Ja:
		return catalogJa
	default:
		return nil
	}
}

func localizeCompound(loc Locale, msg string) (string, bool) {
	// Handle wrapped errors formatted as "prefix: detail" or "prefix：detail".
	for _, sep := range []string{"：", ": "} {
		if idx := strings.Index(msg, sep); idx > 0 {
			prefix := msg[:idx]
			rest := msg[idx+len(sep):]
			if translatedPrefix := lookupExact(loc, prefix); translatedPrefix != "" {
				return joinColon(loc, translatedPrefix, Localize(loc, rest)), true
			}
			if matchedPrefix, ok := matchPattern(loc, prefix); ok {
				return joinColon(loc, matchedPrefix, Localize(loc, rest)), true
			}
		}
	}
	// Handle compound sentences joined by Chinese period "。" or newline.
	if strings.Contains(msg, "。") {
		parts := strings.Split(msg, "。")
		changed := false
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			if part == "" {
				continue
			}
			locPart := Localize(loc, part)
			if locPart != part {
				changed = true
			}
			out = append(out, locPart)
		}
		if changed && len(out) > 0 {
			return joinSentences(loc, out), true
		}
	}
	return "", false
}

func joinColon(loc Locale, prefix, rest string) string {
	switch loc {
	case ZhTW:
		return prefix + "：" + rest
	case Ja:
		return prefix + "：" + rest
	case En:
		return prefix + ": " + rest
	default:
		return prefix + "：" + rest
	}
}

func joinSentences(loc Locale, parts []string) string {
	switch loc {
	case En:
		joined := make([]string, len(parts))
		for i, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" && !strings.HasSuffix(p, ".") && !strings.HasSuffix(p, "!") && !strings.HasSuffix(p, "?") {
				p += "."
			}
			joined[i] = p
		}
		return strings.Join(joined, " ")
	case ZhTW, Ja:
		joined := make([]string, len(parts))
		for i, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" && !strings.HasSuffix(p, "。") && !strings.HasSuffix(p, "！") && !strings.HasSuffix(p, "？") {
				p += "。"
			}
			joined[i] = p
		}
		return strings.Join(joined, "")
	default:
		return strings.Join(parts, "。")
	}
}
