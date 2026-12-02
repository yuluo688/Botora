package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

const waitNoticeInterval = 15 * time.Second

type taskWaitKey struct{}
type modelWaitLabelKey struct{}

type taskWaitStep struct {
	label   string
	started time.Time
}

type taskWait struct {
	mu    sync.Mutex
	steps []*taskWaitStep
}

func beginTaskWait(ctx context.Context, label string) func() {
	wait, _ := ctx.Value(taskWaitKey{}).(*taskWait)
	if wait == nil {
		return func() {}
	}
	step := &taskWaitStep{label, time.Now()}
	wait.mu.Lock()
	wait.steps = append(wait.steps, step)
	wait.mu.Unlock()
	return func() {
		wait.mu.Lock()
		if i := slices.Index(wait.steps, step); i >= 0 {
			wait.steps = slices.Delete(wait.steps, i, i+1)
		}
		wait.mu.Unlock()
	}
}

func beginModelWait(ctx context.Context) func() {
	label, _ := ctx.Value(modelWaitLabelKey{}).(string)
	if label == "" {
		label = "正在等待模型接口返回"
	}
	return beginTaskWait(ctx, label)
}

func (w *taskWait) message(now, lastProgress time.Time) string {
	if len(w.steps) == 0 || now.Sub(lastProgress) < waitNoticeInterval {
		return ""
	}
	step := w.steps[len(w.steps)-1]
	elapsed := now.Sub(step.started)
	if elapsed < waitNoticeInterval {
		return ""
	}
	return fmt.Sprintf("%s（本步骤已耗时 %d 秒）…", step.label, int(elapsed/time.Second))
}

func (a *assistantRun) startWaitHeartbeat(ctx context.Context) (context.Context, func()) {
	wait := &taskWait{}
	a.s.mu.Lock()
	gen := a.r.gen
	a.s.mu.Unlock()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				a.s.mu.Lock()
				if ctx.Err() == nil && a.r.gen == gen && a.r.t.State == "running" {
					wait.mu.Lock()
					if message := wait.message(now, time.Unix(0, a.lastProgressUnixNano.Load())); message != "" {
						if a.s.record(a.r, "thinking", message) == nil {
							a.lastProgressUnixNano.Store(now.UnixNano())
						}
					}
					wait.mu.Unlock()
				}
				a.s.mu.Unlock()
			}
		}
	}()
	return context.WithValue(ctx, taskWaitKey{}, wait), sync.OnceFunc(func() {
		close(stop)
		<-done
	})
}

type toolWaitMiddleware struct {
	adk.BaseChatModelAgentMiddleware
}

func (*toolWaitMiddleware) WrapInvokableToolCall(_ context.Context, next adk.InvokableToolCallEndpoint, meta *adk.ToolContext) (adk.InvokableToolCallEndpoint, error) {
	return func(ctx context.Context, arguments string, opts ...tool.Option) (string, error) {
		label := taskToolLabel(meta.Name, arguments)
		defer beginTaskWait(ctx, "正在"+label)()
		switch meta.Name {
		case "host_screen", "see_browser_workspace":
			ctx = context.WithValue(ctx, modelWaitLabelKey{}, "正在等待视觉模型分析截图")
		case "ask_other_bot":
			ctx = context.WithValue(ctx, modelWaitLabelKey{}, "正在等待协作 Bot 的模型回复")
		}
		return next(ctx, arguments, opts...)
	}, nil
}

var taskToolLabels = map[string]string{
	"get_host_status":                "读取宿主机状态",
	"host_list":                      "列出宿主机目录",
	"host_glob":                      "按名称查找宿主机文件",
	"host_grep":                      "搜索宿主机文件内容",
	"host_read":                      "读取宿主机文件",
	"host_write":                     "写入宿主机文件",
	"host_edit":                      "编辑宿主机文件",
	"host_exec":                      "执行宿主机命令",
	"host_mouse":                     "操作宿主机鼠标",
	"host_keyboard":                  "发送宿主机键盘输入",
	"host_windows":                   "处理宿主机窗口",
	"host_launch":                    "启动宿主机应用或打开目标",
	"host_clipboard":                 "操作宿主机剪贴板",
	"host_file_manage":               "管理宿主机文件",
	"host_attach_file":               "准备宿主机文件附件",
	"host_process":                   "处理宿主机进程",
	"host_background":                "处理后台命令",
	"request_host_takeover":          "准备宿主机桌面接管",
	"list_workspace_files":           "列出工作区文件",
	"read_workspace_text":            "读取工作区文本",
	"attach_workspace_file":          "准备工作区文件附件",
	"search_public_web":              "等待公开网页搜索结果",
	"open_public_page":               "打开公开网页",
	"open_browser_workspace":         "等待浏览器打开页面",
	"inspect_browser_workspace":      "读取当前浏览器页面",
	"capture_browser_workspace":      "截取浏览器画面",
	"capture_full_browser_workspace": "截取整个网页",
	"see_browser_workspace":          "准备浏览器截图供视觉模型分析",
	"request_browser_takeover":       "准备浏览器接管",
	"ask_other_bot":                  "等待协作 Bot 回复",
	"get_delegated_task":             "等待委派任务返回结果",
	scheduleToolName:                 "创建 Botora 定时任务",
	listScheduleToolName:             "查询当前 Bot 定时任务列表",
	"list_vault_entries":             "查看保管库目录",
	"read_vault_entry":               "读取保管库条目",
	"write_vault_entry":              "写入保管库资料",
	"save_vault_login":               "保存保管库登录凭据",
	savedLoginTool:                   "使用保管库登录",
}

func taskToolLabel(name, arguments string) string {
	if name == "host_screen" {
		var selector struct{ Action string }
		_ = json.Unmarshal([]byte(arguments), &selector)
		switch strings.ToLower(strings.TrimSpace(selector.Action)) {
		case "see":
			return "截取桌面画面供视觉模型分析"
		case "capture":
			return "截取宿主机桌面画面"
		default:
			return "读取宿主机显示器信息"
		}
	}
	if label := taskToolLabels[name]; label != "" {
		return label
	}
	if strings.HasPrefix(name, "mcp__") {
		return "调用 MCP 工具「" + name + "」"
	}
	return "调用工具「" + name + "」"
}
