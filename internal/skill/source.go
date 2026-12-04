package skill

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"botora/internal/limits"
	"botora/internal/sites"
)

// MarkdownURL converts a GitHub file link to its raw URL and validates the source.
func MarkdownURL(address string) (string, error) {
	site, ok := sites.PublicWeb(strings.TrimSpace(address))
	if !ok {
		return "", errors.New("请提供公开的 HTTPS SKILL.md 链接，或把文件上传到 Bot 工作区")
	}
	if site.Name != "github.com" {
		return site.URL, nil
	}
	u, _ := url.Parse(site.URL)
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) < 5 || parts[2] != "blob" {
		return "", errors.New("请提供 GitHub 上具体的 SKILL.md 文件链接")
	}
	source := url.URL{Scheme: "https", Host: "raw.githubusercontent.com", Path: "/" + parts[0] + "/" + parts[1] + "/" + strings.Join(parts[3:], "/")}
	return source.String(), nil
}

func DownloadMarkdown(ctx context.Context, address string) (string, error) {
	return DownloadMarkdownWithLimit(ctx, address, limits.Default().SkillMaxBytes)
}

func DownloadMarkdownWithLimit(ctx context.Context, address string, maxBytes int64) (string, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().SkillMaxBytes
	}
	source, err := MarkdownURL(address)
	if err != nil {
		return "", err
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
				host, _, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				return sites.DialPublicHTTPS(ctx, host)
			},
			MaxResponseHeaderBytes: 32 << 10,
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("无法下载 SKILL.md，请检查链接是否可公开访问，或上传文件")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 SKILL.md 返回 HTTP %d，请使用直接返回文件内容的链接", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return "", fmt.Errorf("无法读完 SKILL.md，文件须不超过 %s", limits.FormatBytes(maxBytes))
	}
	return string(data), nil
}
