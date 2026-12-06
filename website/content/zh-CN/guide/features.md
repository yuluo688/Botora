# 核心功能

Botora 将多智能体协作、独立持久浏览器工作区、可控宿主机执行与跨设备远程访问整合到单个自托管可执行文件中。

## 多 Bot 协作与动态形象

- **按 Bot 严格隔离**：每个 Bot 拥有独立对话历史、任务队列、`os.Root` 沙箱 `workspace/` 目录及 `browser-workspace/` Chromium 资料目录。
- **自适应并行调度**：调度器严格保证单 Bot 串行、跨 Bot 并行，并根据主机 CPU 与可用内存自适应调节并发度。
- **忙时队列与立即插话**：Bot 运行期间发送消息默认进入排队队列（支持取消或调整顺序），也可用 `Ctrl+Enter`（macOS 为 `Command+Enter`）直接插话。
- **V2 动态头像与自定义图片**：内置 **18 种配色 × 12 种造型 × 2 种材质 × 9 种眼神** 的 SVG 形象，同时支持上传自定义头像、置顶与归档/恢复。

## 群聊协作与跨 Bot 协同

- **群聊（2–64 名成员）**：支持「自由讨论（`discuss`）」与「仅 `@` 触发（`mention`）」模式，可设轮次上限并随时暂停、继续或结束。
- **单聊跨 Bot 咨询与委派**：Bot 可在单聊中调用只读咨询（`ask_other_bot`）或任务委派（`delegate_to_bot`）。

## 持久浏览器与实时人工接管

- **持久会话与受控代理**：各 Bot 在 `<data_dir>/bots/<bot_id>/browser-workspace` 持久化保留 Cookie 与登录态，默认 `1440 × 810` 视口并经由内置公开网页 CONNECT 出口代理联网。
- **人机协同接管**：在「**工作区 → 画面**」一键接管当前标签页，处理登录、二次验证或表单确认（支持同源密码库自动填充，明文凭据绝不暴露给模型），交还后 Bot 重新观察画面继续执行。
- **幂等检查点**：高影响工具调用会落盘 `assistant_checkpoints`，审批恢复或重启后不重复产生副作用。

## 可控宿主机与桌面串流

- **三级 `host_control` 权限**：每个 Bot 独立配置为 `standard`（敏感操作弹确认卡片审批）、`full`（允许访问数据目录外宿主机资源，禁止由聊天工具直接提权）或 `off`。
- **宿主机工具与桌面接管**：提供资源监控、宿主机文件读写搜索、有限超时命令执行（默认 `30s` / 最长 `300s`）、后台进程（`host_background`）与 WebRTC H.264 低延迟桌面接管（不可用时自动降级 JPEG 差量帧）。详见[浏览器与宿主机控制](./host-control)。

## 多协议模型路由与 ChatGPT OAuth

- **四大原生协议**：OpenAI Responses（默认）、OpenAI Chat Completions、Anthropic Messages 与 Google Gemini。
- **ChatGPT OAuth（Plus / Pro）**：支持官方 PKCE 回调授权、令牌保活、多账号管理与 CLI 迁移导出/导入。
- **推理调节、备用降级与用量统计**：支持按 Bot 绑定模型、推理深度（`none` / `minimal` / `low` / `medium` / `high` / `xhigh` / `max`）、上下文窗口设置、备用模型容错以及全局/分任务 Token 用量统计。详见[模型与提供商](./models)。

## 长期记忆、定时任务、文件与扩展

- **长期记忆与自动摘要**：超预算自动压缩上下文并保留历史检索，支持按作用域管理 `fact`、`preference`、`episodic`、`procedural`、`lesson` 记忆。
- **定时任务（Routines）**：支持 `once`、`interval`、`daily`、`weekly` 四种周期（含 IANA 时区）及 `bot` 任务 / `reminder` 提醒。
- **扩展生态**：支持 `Stdio`、`SSE`、`Streamable HTTP` MCP 服务；支持 `SKILL.md` 创建、对话起草、沙盒试运行与安全扫描；内置事件规则引擎与 Hook。
- **工作区与附件限制**：默认支持单轮上传最多 **20 个文件**（单个 ≤ 128 MiB）与 **10 张图片**（单张 ≤ 16 MiB，总计 ≤ 512 MiB），工作区单文件上传/下载 **2 GiB**，在线文本编辑 **4 MiB**，Bot 回复最多附带 **10 个文件**（单个 ≤ 256 MiB），均可在 [`limits`](./configuration#limits) 自定义。
- **多语言界面**：支持简体中文、繁體中文、English 与 日本語。
