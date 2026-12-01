package httpapi

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

const desktopTURNLifetime = 4 * time.Hour

type cloudflareTURN struct {
	endpoint string
	token    string
	client   *http.Client
}

// EnableDesktopTURN configures the credential issuer before the server starts.
func (s *ApplicationSettings) EnableDesktopTURN(keyID, token string) error {
	if keyID == "" && token == "" {
		return nil
	}
	_, keyErr := hex.DecodeString(keyID)
	if len(keyID) != 32 || keyErr != nil || token == "" || strings.ContainsFunc(token, unicode.IsSpace) {
		return errors.New("请同时配置有效的 BOTORA_CLOUDFLARE_TURN_KEY_ID 和 BOTORA_CLOUDFLARE_TURN_API_TOKEN")
	}
	s.desktopTURN = &cloudflareTURN{
		endpoint: "https://rtc.live.cloudflare.com/v1/turn/keys/" + keyID + "/credentials/generate-ice-servers",
		token:    token,
		client: &http.Client{
			Timeout: 4 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	return nil
}

func (t *cloudflareTURN) iceServers(ctx context.Context) ([]webrtc.ICEServer, error) {
	body := fmt.Sprintf(`{"ttl":%d}`, int(desktopTURNLifetime.Seconds()))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, strings.NewReader(body))
	if err != nil {
		return nil, errors.New("无法创建 TURN 凭据请求")
	}
	req.Header.Set("Authorization", "Bearer "+t.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接 TURN 凭据服务")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("TURN 凭据服务返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		ICEServers []struct {
			URLs       []string `json:"urls"`
			Username   string   `json:"username"`
			Credential string   `json:"credential"`
		} `json:"iceServers"`
	}
	const maxResponse = 32 << 10
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(payload) > maxResponse || json.Unmarshal(payload, &result) != nil {
		return nil, errors.New("TURN 凭据响应格式无效")
	}
	var stunURLs, turnURLs []string
	var username, credential string
	for _, server := range result.ICEServers {
		for _, address := range server.URLs {
			uri, err := stun.ParseURI(address)
			if err != nil || uri.Port == 53 {
				continue
			}
			if uri.Scheme == stun.SchemeTypeSTUN && len(stunURLs) == 0 {
				stunURLs = append(stunURLs, address)
			}
			// Keep UDP for real-time media and TLS on port 443 for restricted networks.
			supported := uri.Scheme == stun.SchemeTypeTURN && uri.Proto == stun.ProtoTypeUDP ||
				uri.Scheme == stun.SchemeTypeTURNS && uri.Proto == stun.ProtoTypeTCP && uri.Port == 443
			if supported && server.Username != "" && server.Credential != "" {
				if len(turnURLs) == 0 {
					username, credential = server.Username, server.Credential
				}
				if username == server.Username && credential == server.Credential {
					turnURLs = append(turnURLs, address)
				}
			}
		}
	}
	if len(turnURLs) == 0 {
		return nil, errors.New("TURN 凭据服务未返回可用的中继地址")
	}
	servers := []webrtc.ICEServer{{URLs: turnURLs, Username: username, Credential: credential}}
	if len(stunURLs) != 0 {
		servers = append(servers, webrtc.ICEServer{URLs: stunURLs})
	}
	return servers, nil
}
