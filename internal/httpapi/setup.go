package httpapi

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"botora/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const (
	passwordMinimum  = 8
	passwordMaxBytes = 72 // bcrypt input limit
)

func validatePassword(password string) error {
	if utf8.RuneCountInString(password) < passwordMinimum {
		return fmt.Errorf("密码至少需要 %d 位", passwordMinimum)
	}
	if len(password) > passwordMaxBytes {
		return fmt.Errorf("密码不能超过 %d 字节", passwordMaxBytes)
	}
	var upper, lower, digit, symbol bool
	for _, ch := range password {
		switch {
		case unicode.IsUpper(ch):
			upper = true
		case unicode.IsLower(ch):
			lower = true
		case unicode.IsDigit(ch):
			digit = true
		case unicode.IsPunct(ch) || unicode.IsSymbol(ch):
			symbol = true
		}
	}
	if !upper || !lower || !digit || !symbol {
		return errors.New("密码必须包含大写字母、小写字母、数字和符号")
	}
	return nil
}

func HashPassword(password string) (string, error) {
	if err := validatePassword(password); err != nil {
		return "", err
	}
	b, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(b), err
}

func (a *API) setupStatus(w http.ResponseWriter, r *http.Request) {
	_, err := a.db.Password()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 500, "storage_error", "无法读取初始化状态", nil)
		return
	}
	jsonOut(w, 200, map[string]any{"required": errors.Is(err, sql.ErrNoRows), "password_minimum": passwordMinimum, "setup_link_required": strings.HasPrefix(a.origin, "https://")})
}

func (a *API) setup(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != a.origin {
		a.problem(w, r, 403, "forbidden", "请求来源无效", nil)
		return
	}
	var in struct {
		Password string `json:"password"`
		Confirm  string `json:"confirm_password"`
		Token    string `json:"setup_token"`
	}
	if decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "初始化格式无效", nil)
		return
	}
	if host, _, _ := net.SplitHostPort(r.RemoteAddr); strings.HasPrefix(a.origin, "http://") {
		if "http://"+r.Host != a.origin || !net.ParseIP(host).IsLoopback() {
			a.problem(w, r, 403, "forbidden", "请在运行 Botora 的电脑上打开本机地址", nil)
			return
		}
	} else if a.setupToken == "" || subtle.ConstantTimeCompare([]byte(a.setupToken), []byte(in.Token)) != 1 {
		a.problem(w, r, 403, "setup_link_required", "HTTPS 首次设置需要使用服务启动时生成的一次性网页链接", nil)
		return
	}
	if !a.passwordMu.TryLock() {
		a.problem(w, r, 429, "rate_limit", "另一个密码请求正在处理，请稍后重试", nil)
		return
	}
	defer a.passwordMu.Unlock()
	if _, err := a.db.Password(); err == nil {
		a.problem(w, r, 409, "already_initialized", "管理员密码已设置，请登录", nil)
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 500, "storage_error", "无法读取初始化状态", nil)
		return
	}
	hash, ok := a.passwordHash(w, r, in.Password, in.Confirm)
	if !ok {
		return
	}
	if err := a.db.InitPassword(hash); errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "already_initialized", "管理员密码已设置，请登录", nil)
		return
	} else if err != nil {
		a.problem(w, r, 500, "storage_error", "无法保存管理员密码", nil)
		return
	}
	a.issueSession(w, r, 201)
}

func (a *API) passwordHash(w http.ResponseWriter, r *http.Request, password, confirm string) (string, bool) {
	if password != confirm {
		a.problem(w, r, 400, "password_mismatch", "两次输入的密码不一致", nil)
		return "", false
	}
	hash, err := HashPassword(password)
	if err != nil {
		a.problem(w, r, 400, "invalid_password", err.Error(), nil)
	}
	return hash, err == nil
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request, info authInfo) {
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
		Confirm string `json:"confirm_password"`
	}
	if decode(w, r, &in) != nil || len(in.Current) == 0 || len(in.Current) > passwordMaxBytes {
		a.problem(w, r, 400, "invalid_request", "请输入当前密码和新密码", nil)
		return
	}
	if !a.passwordMu.TryLock() {
		a.problem(w, r, 429, "rate_limit", "另一个密码请求正在处理，请稍后重试", nil)
		return
	}
	defer a.passwordMu.Unlock()
	if now := time.Now(); now.Before(a.nextChange) {
		a.problem(w, r, 429, "rate_limit", "请稍后再尝试验证密码", nil)
		return
	} else {
		a.nextChange = now.Add(2 * time.Second)
	}
	if _, err := a.db.Session(info.owner); err != nil {
		a.problem(w, r, 401, "unauthorized", "请先登录", nil)
		return
	}
	hash, err := a.db.Password()
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Current)) != nil {
		a.problem(w, r, 403, "invalid_login", "当前密码错误", nil)
		return
	}
	nextHash, ok := a.passwordHash(w, r, in.New, in.Confirm)
	if !ok {
		return
	}
	if err := a.db.SetPassword(nextHash); err != nil {
		a.problem(w, r, 500, "storage_error", "无法保存管理员密码", nil)
		return
	}
	if a.tasks != nil {
		a.tasks.RevokeControl()
	}
	a.issueSession(w, r, 200)
}
