package agent

import (
	"strings"
	"testing"
)

func TestConversationIncludesWorkspaceEventWithoutInventingPage(t *testing.T) {
	c := Conversation{Turns: []ChatTurn{{Prompt: "打开知乎", Reply: "已打开", WorkspaceOpened: true}}}
	messages := c.messages("之前做了什么")
	var found bool
	for _, msg := range messages {
		if strings.Contains(msg.Content, "系统事件记录：已打开 Bot 的持久浏览器页面") {
			found = true
			if !strings.Contains(msg.Content, "不证明具体网址") || !strings.Contains(msg.Content, "当前仍打开") {
				t.Fatalf("workspace record lacks limits: %s", msg.Content)
			}
		}
	}
	if !found {
		t.Fatal("workspace event missing from model history")
	}
}
