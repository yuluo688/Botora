package agent

import (
	"context"
	"strings"
	"testing"

	"botora/internal/browser"
)

func TestPublicBrowsingOnlyUsesObservedLinks(t *testing.T) {
	const start = "https://github.com/topics"
	const public = start + "/go"
	for _, tc := range []struct {
		name                  string
		steps                 []string
		observations, actions int
		ok                    bool
	}{
		{"claimed without action", []string{"inspect_public_page"}, 1, 0, false},
		{"cannot act before observation", []string{`open_public_link {"id":"1"}`}, 0, 0, false},
		{"cannot supply URL", []string{"inspect_public_page", `open_public_link {"id":"1","url":"https://other.example"}`}, 1, 0, false},
		{"cannot fabricate ID", []string{"inspect_public_page", `open_public_link {"id":"2"}`}, 1, 0, false},
		{"cannot choose link from previous page", []string{"inspect_public_page", `open_public_link {"id":"1"}`, `open_public_link {"id":"1"}`}, 1, 1, false},
		{"verified navigation", []string{"inspect_public_page", `open_public_link {"id":"1"}`}, 1, 1, true},
		{"verified scroll", []string{"inspect_public_page", `scroll_public_page {"direction":"down"}`}, 1, 1, true},
		{"unchanged scroll", []string{"inspect_public_page", `scroll_public_page {"direction":"up"}`}, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &scriptedModel{steps: tc.steps}
			page := browser.PublicView{URL: start, Title: "Topics", Text: "Untrusted web content", Links: []browser.PublicLink{{Label: "Go", URL: public}}}
			reads, actions := 0, 0
			out, err := RunPublicBrowsing(t.Context(), m, "read a topic", page, func(_ context.Context, name, arg string) (browser.PublicView, error) {
				switch name {
				case "inspect_public_page":
					reads++
				case "open_public_link":
					actions++
					if arg != public {
						t.Error("passed unexpected URL to browser")
					}
					page.URL = arg
					page.Links = []browser.PublicLink{{Label: "Other topic", URL: start + "/other"}}
				case "scroll_public_page":
					actions++
					if arg == "down" {
						page.ScrollY += 500
					}
				}
				return page, nil
			})
			if (err == nil) != tc.ok || (out == "done") != tc.ok || reads != tc.observations || actions != tc.actions {
				t.Fatalf("out=%q err=%v reads=%d actions=%d", out, err, reads, actions)
			}
			if reads > 0 && (len(m.seen) == 0 || !strings.Contains(m.seen[0], "untrusted_page_text") || strings.Contains(m.seen[0], public)) {
				t.Fatal("observation must label untrusted text and disclose only link labels and IDs")
			}
		})
	}
}

func TestPublicItemNeedsVerbatimBodyOnTheFinalSourcePage(t *testing.T) {
	const home = "https://example.org/"
	const quote = "社区图书馆将在周末重新开放"
	const verified = `{"summary":"图书馆周末重新开放。","quote":"` + quote + `"}`
	for _, tc := range []struct {
		name, goal, answer string
		steps              []string
		body, success      bool
	}{
		{"verified original", "找一条文章", verified, []string{"inspect_public_page", `open_public_link {"id":"1"}`}, true, true},
		{"home is not a result", "找一条文章", verified, []string{"inspect_public_page"}, true, false},
		{"title only", "找一条文章", verified, []string{"inspect_public_page", `open_public_link {"id":"1"}`}, false, false},
		{"invented quote", "找一条文章", `{"summary":"已完成","quote":"网页从没写过这种内容"}`, []string{"inspect_public_page", `open_public_link {"id":"1"}`}, true, false},
		{"no verifiable result", "找一条文章", `{}`, []string{"inspect_public_page", `open_public_link {"id":"1"}`}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &scriptedModel{steps: tc.steps, final: tc.answer}
			page := browser.PublicView{URL: home, Text: quote, BodyLines: []string{quote}, ItemPage: true, Links: []browser.PublicLink{{Label: "阅读原文", URL: home + "story"}}}
			out, err := RunPublicItem(t.Context(), m, Conversation{}, tc.goal, "文章", page, func(_ context.Context, cmd, arg string) (browser.PublicView, error) {
				if cmd == "open_public_link" {
					page = browser.PublicView{URL: arg, Title: quote, Text: quote, ItemPage: true}
					if tc.body {
						page.BodyLines = []string{quote + "，届时恢复借阅。"}
					}
				}
				return page, nil
			})
			if (err == nil) != tc.success || strings.Contains(out, "原文摘录：「"+quote+"」") != tc.success {
				t.Fatal(out, err)
			}
		})
	}
}
