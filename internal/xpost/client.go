// Package xpost sends only explicitly approved text to the official X API.
package xpost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var digits = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func ValidID(id string) bool { return digits.MatchString(id) }

type Client struct {
	http                 *http.Client
	base, account, token string
}

type Result struct {
	State, Message, ID string
	RetryAt            int64
}

func New(account, token string) (*Client, error) {
	if !ValidID(account) || strings.TrimSpace(token) == "" || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("X 需要有效的账号 ID 和 OAuth 用户访问令牌")
	}
	return &Client{base: "https://api.x.com", account: account, token: token, http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) Account() string {
	if c == nil {
		return ""
	}
	return c.account
}

type envelope struct {
	Data struct {
		ID      string    `json:"id"`
		Author  string    `json:"author_id"`
		Text    string    `json:"text"`
		Created time.Time `json:"created_at"`
	} `json:"data"`
}

func (c *Client) request(ctx context.Context, method, path string, payload []byte) (envelope, int, int64, error) {
	var out envelope
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(payload))
	if err != nil {
		return out, 0, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if len(payload) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return out, 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		now := time.Now()
		retry := now.Add(time.Minute).Unix()
		if reset, e := strconv.ParseInt(resp.Header.Get("x-rate-limit-reset"), 10, 64); e == nil && reset > retry {
			retry = reset
		}
		if seconds, e := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 32); e == nil && now.Unix()+seconds > retry {
			retry = now.Unix() + seconds
		}
		if date, e := http.ParseTime(resp.Header.Get("Retry-After")); e == nil && date.Unix() > retry {
			retry = date.Unix()
		}
		return out, 429, retry, nil
	}
	if resp.StatusCode == 200 || resp.StatusCode == 201 {
		err = json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&out)
	}
	return out, resp.StatusCode, 0, err
}

func (c *Client) Publish(ctx context.Context, text string) Result {
	me, status, retry, err := c.request(ctx, http.MethodGet, "/2/users/me", nil)
	if status == 429 {
		return Result{State: "rejected", Message: "X 账号接口限流，冷却后可重新审核", RetryAt: retry}
	}
	if err != nil || status != 200 || me.Data.ID != c.account {
		return Result{State: "rejected", Message: "未发帖：无法确认 X 令牌属于目标账号，请检查授权"}
	}
	if ctx.Err() != nil {
		return Result{State: "rejected", Message: "服务已停止，未发起 X 提交"}
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	res, status, retry, err := c.request(ctx, http.MethodPost, "/2/tweets", body)
	switch {
	case err == nil && status == 201 && ValidID(res.Data.ID):
		return Result{State: "published", Message: "X 已返回帖子 ID", ID: res.Data.ID}
	case status == 400 || status == 401 || status == 403 || status == 429:
		return Result{State: "rejected", Message: "X 拒绝此次提交（HTTP " + strconv.Itoa(status) + "）；需要重新审核", RetryAt: retry}
	default:
		return Result{State: "unknown", Message: "提交结果不明；请核对 X 帖子 ID，不会自动重发"}
	}
}

func (c *Client) Verify(ctx context.Context, id, text string, started int64) bool {
	if !ValidID(id) || started <= 0 {
		return false
	}
	res, status, _, err := c.request(ctx, http.MethodGet, "/2/tweets/"+id+"?tweet.fields=author_id,created_at", nil)
	return err == nil && status == 200 && res.Data.ID == id && res.Data.Author == c.account && res.Data.Text == text &&
		res.Data.Created.Unix() >= started-5 && res.Data.Created.Unix() <= time.Now().Add(5*time.Second).Unix()
}
