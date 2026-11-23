//go:build windows

package provider

import (
	"net/http"
	"net/url"

	"golang.org/x/sys/windows/registry"
)

func systemProxyForRequest(req *http.Request) (*url.URL, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil, nil
	}
	defer k.Close()

	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled != 1 {
		return nil, nil
	}
	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil || server == "" {
		return nil, nil
	}
	override, _, _ := k.GetStringValue("ProxyOverride")
	return selectWindowsProxyURL(req, server, override)
}
