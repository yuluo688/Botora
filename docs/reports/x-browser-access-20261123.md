# X 无法打开的诊断与修复 · 2026-11-23

Bot `b1` 的“打开 x”任务在访问 X 和 twitter.com 时失败。原来的导航函数将 Chromium 返回的具体错误全部改成“网页无法打开”，导致 Bot 无法判断实际原因。

## 复现证据

使用运行实例相同的 Chrome 157.0.8103.80、工作区浏览器实现和独立临时资料目录测试，不使用用户账号或模型接口。

| 请求方式 | X / twitter.com 结果 |
| --- | --- |
| 原工作区浏览器，沿用系统代理 | HTTP 403，`net::ERR_HTTP_RESPONSE_CODE_FAILURE` |
| 原浏览器，关闭 QUIC | 同样 HTTP 403 |
| 原浏览器，显式使用本机 127.0.0.1:7890 代理 | 同样 HTTP 403 |
| 只将实际 UA 中的 `HeadlessChrome/157.0.0.0` 换成 `Chrome/157.0.0.0` | HTTP 200，加载 X 首页 |

原浏览器访问 GitHub 返回 HTTP 200；系统 curl 通过 TUN 和本机 HTTP 代理访问 X 也都返回 HTTP 200。这次故障定位到 X 对无头浏览器产品标识的拒绝。

## 修改

- `internal/browser/workspace.go`：工作区页面配置读取当前 Chromium 自报的 UA，只使用标准 Chrome 产品标识，保留实际版本、系统和其余内容。新开页面和恢复的工作区页面在导航前配置；发现的弹出标签也配置后供后续操作使用。
- 浏览器仍保留 `navigator.webdriver`，未改验证流程、代理、证书检查或沙箱。
- 导航失败返回 `WorkspaceNavigationError`，保存 Chromium 网络错误码和主文档 HTTP 状态。网络错误码只接受限定格式，不包含请求 URL、查询参数或响应头。
- `internal/tasks/assistant.go`：工具结果包含 `error`、`code` 和 `http_status`，由 Bot 阅读事实后自行编写说明。程序不为该错误发布预设对白，也不因此自动转入人工接管。

## 验证

`go test ./...`、`go vet ./...` 通过。

六项本机真实 Chromium 回归通过：直接访问、上传和下载；UA 兼容与 HTTP 403/重定向拒绝/连接拒绝/取消后恢复；工作区恢复；弹出标签；导航错误通过真实工具封装传给 Bot 且释放浏览器名额；人工接管与交还。

错误测试额外确认：不泄露 URL 查询信息，不发布程序提示，不因 HTTP 403 自动暂停任务。

修复后通过 `Profiles.OpenWorkspace` 直接打开 `https://x.com/`，并访问 `https://twitter.com/`，都实际渲染了标题“X。尽是新鲜事 / X”与首页登录控件。截图：`bin/x-browser-fix/x-homepage.jpg`。只验证公共首页，没有登录账号。临时外网诊断测试已移除，常规回归使用本机合成网页。

## 开发实例

构建：`bin/x-browser-fix/bothub.exe`。

SHA-256：`b20c8d09a2149f5e4b6306ec054c5a1c20a5d6c36d123497bc8f532f57e243ca`。

当前无活动任务时正常停止旧实例，完整备份到 `bin/x-browser-fix-backup-20261123/runtime-data-before-start/`，并保存旧程序 `bothub.previous.exe`。更新原安装目录的 `bothub.next.exe` 后，沿用原 `v1-dev.json` 和数据重启，服务地址仍为 `http://127.0.0.1:8792/`。实际监听进程 PID 为 28788，程序路径与构建 SHA-256 已核对。

重启后 HTTP 200，现有界面 bundle 保留。SQLite `quick_check` 为 `ok`，schema 18；5 个 Bot、40 项任务、70 条消息保留，消息、模型设置、配置和本地密钥摘要前后一致。校验报告与日志在 `bin/x-browser-fix/`。
