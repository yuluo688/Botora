package agent

import (
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestRuntimeFollowsOriginalGoal(t *testing.T) {
	messages := (Conversation{Runtime: "人工已交还，请先观察", RuntimeAfterGoal: true}).messages("请人工接管并继续")
	if len(messages) != 2 || messages[0].Role != schema.User || messages[0].Content != "请人工接管并继续" || messages[1].Role != schema.System || messages[1].Content != "人工已交还，请先观察" {
		t.Fatalf("unexpected resumed message ordering: %+v", messages)
	}
	initial := (Conversation{Runtime: "首次尝试"}).messages("原始任务")
	if len(initial) != 2 || initial[0].Role != schema.System || initial[1].Role != schema.User {
		t.Fatalf("initial message order changed: %+v", initial)
	}
}
