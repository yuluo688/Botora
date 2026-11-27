package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"botora/internal/botid"
)

type GitHubHook struct{ repo, bot, secret string }

var githubRepo = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9_.-]{1,100}$`)
var githubDelivery = regexp.MustCompile(`^[A-Za-z0-9-]{1,80}$`)
var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

func NewGitHubHook(repo, bot, secret, origin string) (*GitHubHook, error) {
	if !githubRepo.MatchString(repo) || !botid.Valid(bot) || len(secret) < 32 || !strings.HasPrefix(origin, "https://") {
		return nil, errors.New("GitHub 触发需要 HTTPS、有效的仓库和 Bot，以及至少 32 字节的独立签名密钥")
	}
	return &GitHubHook{repo: repo, bot: bot, secret: secret}, nil
}

func (a *API) github(hook *GitHubHook) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			a.problem(w, r, 400, "invalid_request", "无法读取 GitHub 事件", nil)
			return
		}
		sig := r.Header.Get("X-Hub-Signature-256")
		mac := hmac.New(sha256.New, []byte(hook.secret))
		_, _ = mac.Write(body)
		if !hmac.Equal([]byte(sig), []byte("sha256="+hex.EncodeToString(mac.Sum(nil)))) {
			a.problem(w, r, 403, "invalid_signature", "GitHub 事件签名无效", nil)
			return
		}
		// Headers are not included in GitHub's HMAC; derive the event identity
		// and verify the supported event shape using the signed body.
		delivery := r.Header.Get("X-GitHub-Delivery")
		if !githubDelivery.MatchString(delivery) {
			a.problem(w, r, 400, "invalid_delivery", "缺少有效的事件编号", nil)
			return
		}
		var push struct {
			Ref        string `json:"ref"`
			Before     string `json:"before"`
			After      string `json:"after"`
			Deleted    bool   `json:"deleted"`
			Repository struct {
				Full    string `json:"full_name"`
				Default string `json:"default_branch"`
			} `json:"repository"`
			Commits []json.RawMessage `json:"commits"`
		}
		if r.Header.Get("X-GitHub-Event") != "push" || json.Unmarshal(body, &push) != nil || !strings.EqualFold(push.Repository.Full, hook.repo) || push.Repository.Default == "" || push.Ref != "refs/heads/"+push.Repository.Default || push.Deleted || !commitID.MatchString(push.Before) || !commitID.MatchString(push.After) || push.After == strings.Repeat("0", 40) || push.Commits == nil {
			w.WriteHeader(204)
			return
		}
		if !a.tasks.ChatEnabled() {
			a.problem(w, r, 503, "chat_disabled", "正式模型未配置", nil)
			return
		}
		fingerprint := sha256.Sum256(body)
		goal := "GitHub 默认分支更新通知。请生成简短的中文跟进清单；没有取得代码时不要推断改动内容。仓库：" + hook.repo + "；新提交：" + push.After + "；事件列出的提交数：" + strconv.Itoa(len(push.Commits)) + "。"
		t, err := a.db.SubmitEvent(delivery, hex.EncodeToString(fingerprint[:]), hook.bot, goal)
		if err != nil {
			a.fail(w, r, err, "")
			return
		}
		jsonOut(w, 202, map[string]string{"task_id": t.ID})
	}
}
