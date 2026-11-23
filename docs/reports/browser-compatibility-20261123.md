# Bot 浏览器兼容性检查 · 2026-11-23

接续 X 的 HTTP 403 修复，检查 Bot 工作区的浏览器标识、客户端提示、语言、时区、屏幕、弹出标签、跨站 iframe、Worker 和资料持久化。

## 发现与修改

1. 原页面级 UA 覆盖没有传入客户端提示元数据。实际请求缺少 `Sec-CH-UA` 与平台，`navigator.userAgentData` 的品牌列表也变空。现在从相同浏览器可执行文件启动一次独立临时探针，只读取本机版本页的原生平台、品牌、完整版本、架构等信息。只规范 `HeadlessChrome/` 产品标识，保留真实 Chrome/Edge 版本与其余原生内容。缓存随浏览器文件变化失效。
2. 弹出标签在被任务发现之前已经发出首个请求，仍可能使用旧标识。现在工作区进程使用统一启动 UA，并通过独立本机 CDP 会话，在新页面、iframe 和 Worker 的原生启动暂停期间应用完整元数据后立即继续。包括 Dedicated Worker、Shared Worker 与 Service Worker。设置失败或目标消失时仍释放暂停；需要时分离自己的会话，避免悬置登录弹窗。
3. 原默认虚拟屏幕为 800×600，工作区视口为 1440×810。现在统一原生窗口和虚拟屏幕尺寸，并对受控页面明确设置匹配的屏幕与视口，避免布局测量互相矛盾。
4. 页面有正文的 403/429 响应不一定触发 Chromium 导航错误。现在 `WorkspaceView.http_status` 记录已观察到的主文档状态，随正常页面观察传给 Bot；子框架的状态不会覆盖主文档，未知状态保持缺省。既有导航错误码及状态继续作为结构化工具事实返回，不添加程序编写的 Bot 对白。

语言、语言列表、时区保持当前系统/资料的原生值。保留 `navigator.webdriver`、浏览器安全检查、原代理与每个 Bot 独立的资料目录。没有修改站点验证脚本、令牌或网络响应，也没有注入改写 navigator/Canvas/WebGL 的页面脚本。

客户端提示仍遵循 Chromium 原生的 `Accept-CH` 与权限策略。原生 Chrome 的 Worker fetch 不发送部分提示头，第三方 iframe 的高熵提示也需要站点委派；没有强行补写这些请求头。

## 验证

`go test ./...` 与 `go vet ./...` 通过。

当前 Windows 的 Chrome 157.0.8103.80 与 Edge 143.0.3650.139 均通过真实浏览器检查：主页面与弹窗首个请求的 UA/客户端提示一致；跨站 iframe 和三类 Worker 的可用元数据与主页面一致；语言、窗口与屏幕匹配；Cookie、localStorage 与 IndexedDB 在浏览器关闭重开后保留，并与另一 Bot 隔离。

Chrome 另通过导航错误、正文式 HTTP 429、子框架 HTTP 403 不污染主文档状态、直接访问/上传/下载、标签恢复、弹出标签发现、错误通过工具封装传给 Bot，以及人工接管与交还回归。

旧的持久化测试一直在静态的登录前父标签等待“已登录”。用修改前源码的 Go overlay 也复现同样失败，随后修正测试，让它实际跟随登录弹窗，再验证 Cookie 与存储持久化。

独立临时资料的公开网站抽查结果：

| 地址 | 实际结果 |
| --- | --- |
| `https://x.com/` | HTTP 200，显示 X 首页及登录控件 |
| `https://github.com/` | HTTP 200，显示 GitHub 首页 |
| `https://www.wikipedia.org/` | HTTP 200，显示 Wikipedia 搜索页 |
| `https://www.zhihu.com/signin` | HTTP 200，显示知乎扫码、验证码与密码登录控件 |

日志及截图在 `bin/browser-compat/`。抽查未登录真实账号、调用模型或提交外部表单，不代表真实账号的登录和后续验证已经通过。临时外网测试从源码测试目录移除，副本保存为 `bin/browser-compat/public_smoke_test.go.bak`；常规测试使用本机合成页面。

## 开发实例

新构建为 `bin/browser-compat/bothub.exe`，SHA-256：`ad77732f4daf6ddefa9d11a5a25e168669e2bb1d72f91fa329ab4dd0d53f6635`。

旧实例在无活动任务时正常退出，完整数据备份到 `bin/browser-compat-backup-20261123/runtime-data-before-start/`，旧程序与本次修改前的浏览器源码也保存在同一备份目录。更新原安装目录的 `bothub.next.exe` 后，沿用原配置及数据，服务仍为 `http://127.0.0.1:8792/`，实际监听 PID 为 7328。

重启后 HTTP 200、预期界面 bundle 正常，运行文件 SHA-256 一致。SQLite `quick_check` 为 `ok`、schema 18；5 个 Bot、40 项任务、70 条消息保留，消息、模型设置、配置与本地密钥摘要前后一致。启动及校验报告在 `bin/browser-compat/`。

这些修改处理已复现的客户端兼容问题。站点仍可依据出口 IP、账号状态、访问频率或自身规则触发验证；既有“AI 先尝试、根据实际结果自行提示”的流程保留。
