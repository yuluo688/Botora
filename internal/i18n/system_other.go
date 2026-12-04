//go:build !windows

package i18n

import "os"

// SystemLocale detects the OS locale from environment variables and maps it to a supported Locale.
func SystemLocale() Locale {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		if val := os.Getenv(key); val != "" {
			if loc, ok := ParseLocale(val); ok {
				return loc
			}
			return En
		}
	}
	return ZhCN
}
