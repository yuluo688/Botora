package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"botora/internal/agent"
	"botora/internal/i18n"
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
	loc   i18n.Locale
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
	return beginTaskWait(ctx, i18n.Tr(i18n.FromContext(ctx), label))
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
	return i18n.Localize(w.loc, fmt.Sprintf("%s（本步骤已耗时 %d 秒）…", step.label, int(elapsed/time.Second)))
}

func (a *assistantRun) startWaitHeartbeat(ctx context.Context) (context.Context, func()) {
	wait := &taskWait{loc: i18n.FromContext(ctx)}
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

func toolWaitMiddlewareFn() agent.ToolMiddleware {
	return func(ctx context.Context, name, arguments string, next agent.ToolEndpoint) (string, error) {
		loc := i18n.FromContext(ctx)
		label := taskToolLabel(name, arguments)
		defer beginTaskWait(ctx, i18n.Localize(loc, "正在"+label))()
		switch name {
		case "host_screen", "see_browser_workspace":
			ctx = context.WithValue(ctx, modelWaitLabelKey{}, "正在等待视觉模型分析截图")
		case "ask_other_bot":
			ctx = context.WithValue(ctx, modelWaitLabelKey{}, "正在等待协作 Bot 的模型回复")
		}
		return next(ctx, arguments)
	}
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
	"attach_text_file":               "生成回复文本附件",
	"read_older_conversation":        "读取更早的对话记录",
	"search_conversation":            "搜索历史对话记录",
	"report_task_progress":           "发送任务进度提示",
	"request_user_input":             "发送用户输入卡片",
	"report_blocked":                 "记录任务受阻原因",
	"search_public_web":              "等待公开网页搜索结果",
	"open_public_page":               "打开公开网页",
	"open_browser_workspace":         "等待浏览器打开页面",
	"inspect_browser_workspace":      "读取当前浏览器页面",
	"list_browser_tabs":              "查看浏览器标签页",
	"select_browser_tab":             "切换浏览器标签页",
	"close_browser_tab":              "关闭浏览器标签页",
	"click_browser_workspace":        "点击浏览器页面控件",
	"pointer_browser_workspace":      "操作浏览器鼠标",
	"evaluate_browser_workspace":     "在浏览器页面执行脚本",
	"type_browser_workspace":         "向浏览器输入文本",
	"key_browser_workspace":          "发送浏览器按键",
	"scroll_browser_workspace":       "滚动浏览器页面",
	"navigate_browser_history":       "操作浏览器页面历史",
	"handle_browser_dialog":          "处理浏览器对话框",
	"try_browser_verification":       "自动核对网页验证",
	"list_browser_downloads":         "查看浏览器下载列表",
	"attach_browser_download":        "附带浏览器下载文件",
	"capture_browser_workspace":      "截取浏览器画面",
	"capture_full_browser_workspace": "截取整个网页",
	"start_browser_recording":        "开始录制浏览器画面",
	"stop_browser_recording":         "结束并保存浏览器录屏",
	"see_browser_workspace":          "准备浏览器截图供视觉模型分析",
	"request_browser_takeover":       "准备浏览器接管",
	"request_browser_login":          "准备浏览器登录协助",
	"list_collaborator_bots":         "查看协作 Bot 列表",
	"ask_other_bot":                  "等待协作 Bot 回复",
	"delegate_to_bot":                "委派任务给其他 Bot",
	"get_delegated_task":             "等待委派任务返回结果",
	"end_group_discussion":           "结束群聊讨论",
	createBotToolName:                "创建新 Bot",
	updateBotToolName:                "更新 Bot 配置",
	deleteBotToolName:                "删除 Bot",
	createGroupToolName:              "创建协作群聊",
	deleteGroupToolName:              "删除协作群聊",
	installMCPTool:                   "安装 MCP 服务",
	installSkillTool:                 "安装 Skill 技能",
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
