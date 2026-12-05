package i18n

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCatalogKeyParity(t *testing.T) {
	catalogs := map[Locale]map[string]string{
		ZhTW: catalogZhTW,
		En:   catalogEn,
		Ja:   catalogJa,
	}
	for loc, cat := range catalogs {
		for k, v := range cat {
			if k == "" || v == "" {
				t.Fatalf("empty key or translation in %s: %q -> %q", loc, k, v)
			}
		}
	}
	for k := range catalogEn {
		if _, ok := catalogZhTW[k]; !ok {
			t.Errorf("catalogZhTW missing key %q", k)
		}
		if _, ok := catalogJa[k]; !ok {
			t.Errorf("catalogJa missing key %q", k)
		}
	}
	for k := range catalogZhTW {
		if _, ok := catalogEn[k]; !ok {
			t.Errorf("catalogEn missing key %q", k)
		}
	}
	for k := range catalogJa {
		if _, ok := catalogEn[k]; !ok {
			t.Errorf("catalogEn missing key %q", k)
		}
	}
}

func TestParseLocaleAndAcceptLanguage(t *testing.T) {
	cases := []struct {
		raw  string
		want Locale
		ok   bool
	}{
		{"zh-CN", ZhCN, true},
		{"zh_Hans_CN", ZhCN, true},
		{"zh-TW", ZhTW, true},
		{"zh-HK", ZhTW, true},
		{"zh_Hant", ZhTW, true},
		{"en", En, true},
		{"en-US", En, true},
		{"ja", Ja, true},
		{"ja_JP.UTF-8", Ja, true},
		{"fr-FR", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseLocale(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ParseLocale(%q) = (%q, %t), want (%q, %t)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}

	if got, ok := ParseAcceptLanguage("fr-FR;q=0.9, ja-JP;q=0.8, en;q=0.7"); !ok || got != Ja {
		t.Fatalf("ParseAcceptLanguage = (%q, %t), want (%q, true)", got, ok, Ja)
	}
	if got, ok := ParseAcceptLanguage("zh-Hant-TW,en;q=0.8"); !ok || got != ZhTW {
		t.Fatalf("ParseAcceptLanguage = (%q, %t), want (%q, true)", got, ok, ZhTW)
	}
}

func TestFromRequestPriority(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/bots?locale=zh-TW", nil)
	req.Header.Set("Accept-Language", "en-US")
	req.AddCookie(&http.Cookie{Name: CookieName, Value: "ja"})
	req.Header.Set(HeaderName, "en")
	if got := FromRequest(req); got != En {
		t.Fatalf("expected header override En, got %q", got)
	}

	req.Header.Del(HeaderName)
	if got := FromRequest(req); got != ZhTW {
		t.Fatalf("expected query locale ZhTW, got %q", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: "ja"})
	req.Header.Set("Accept-Language", "en-US")
	if got := FromRequest(req); got != Ja {
		t.Fatalf("expected cookie Ja, got %q", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	req.Header.Set("Accept-Language", "en-GB,zh-CN;q=0.5")
	if got := FromRequest(req); got != En {
		t.Fatalf("expected Accept-Language En, got %q", got)
	}

	ctx := WithLocale(context.Background(), Ja)
	if got := FromContext(ctx); got != Ja {
		t.Fatalf("expected context locale Ja, got %q", got)
	}
}

func TestLocalizePatternsAndCompound(t *testing.T) {
	cases := []struct {
		loc  Locale
		in   string
		want string
	}{
		{En, "密码错误", "Incorrect password"},
		{ZhTW, "密码错误", "密碼錯誤"},
		{Ja, "密码错误", "パスワードが正しくありません"},
		{En, "密码至少需要 8 位", "Password must be at least 8 characters"},
		{Ja, "消息体不能超过 4.0 MiB", "メッセージ本文は 4.0 MiB を超えられません"},
		{En, "正在等待模型接口返回（本步骤已耗时 15 秒）…", "Waiting for model response (15 s elapsed)…"},
		{En, "读取宿主机文件失败。找不到目标文件或目录", "Reading host file failed: Target file or directory not found"},
		{En, "模型接口拒绝访问（HTTP 403）。请检查 API Key 的访问权限和所选模型。", "Model API access denied (HTTP 403). Check API key permissions and the selected model."},
		{Ja, "提供商 OpenAI：缺少模型 ID 或 API Key", "プロバイダー OpenAI：モデル ID または API キーが不足しています"},
		{En, "无法监听 127.0.0.1:8796：没有操作权限", "Cannot listen on 127.0.0.1:8796: Permission denied"},
		{En, "Bot 排序列表无效", "Bot sort order is invalid"},
		{En, "已删除群聊「研发组」(g1)", `Deleted group "研发组" (g1)`},
		{Ja, "删除协作群聊", "グループチャットを削除中"},
		{ZhTW, "用户已取消此次操作", "使用者已取消此次操作"},
	}
	for _, tc := range cases {
		if got := Localize(tc.loc, tc.in); got != tc.want {
			t.Errorf("Localize(%q, %q) = %q, want %q", tc.loc, tc.in, got, tc.want)
		}
	}
}
