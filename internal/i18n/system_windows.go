//go:build windows

package i18n

import (
	"os"

	"golang.org/x/sys/windows"
)

var procGetUserDefaultUILanguage = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage")

// SystemLocale detects the current Windows UI language and maps it to a supported Locale.
func SystemLocale() Locale {
	if langID, _, _ := procGetUserDefaultUILanguage.Call(); langID != 0 {
		switch uint16(langID) {
		case 0x0404, 0x0C04, 0x1404: // zh-TW, zh-HK, zh-MO
			return ZhTW
		case 0x0804, 0x1004, 0x0004: // zh-CN, zh-SG, zh-Hans
			return ZhCN
		case 0x0411: // ja-JP
			return Ja
		}
		primary := uint16(langID) & 0x03FF
		switch primary {
		case 0x04: // LANG_CHINESE
			sub := uint16(langID) >> 10
			if sub == 0x01 || sub == 0x03 || sub == 0x05 {
				return ZhTW
			}
			return ZhCN
		case 0x11: // LANG_JAPANESE
			return Ja
		case 0x09: // LANG_ENGLISH
			return En
		default:
			return En
		}
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if loc, ok := ParseLocale(os.Getenv(key)); ok {
			return loc
		}
	}
	return ZhCN
}
