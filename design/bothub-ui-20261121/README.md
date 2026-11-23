# BotHub 工作区重设计

2026-11-22：这套设计已落实到实际 Vue / Go 源码，详见 [软件实现记录](../../docs/ui-redesign-20261122.md)。本目录以下内容记录设计预览本身，使用示例数据。

新建 Bot 现可选择 10 种颜色、6 种形状、平面 / 立体效果和 16 种眼神。参考 OpenBot 头像编辑器重做了眼形、眼睑、瞳孔与视线，支持随机眼神、随状态切换及六种状态预览；[打开外观与表情预览](http://127.0.0.1:8317/interaction.html?scene=17-flat-eyes&v=10)，[表情总览](http://127.0.0.1:8317/interaction.html?scene=18-eye-system&v=10)。当前 Figma 共 25 个画板，交互功能仍使用预览示例数据，生产代码未变更。

当前版本为 **v2 精致紧凑版**：已按「太大个了，精致一点」收紧布局和控件。工作区已移除任务页签与独立任务历史，仅展示画面、文件、管理；聊天执行进度保留。[查看当前 Figma 工作台](https://www.figma.com/design/LNQ9ZyZkvm5XhXeoayZ5O3/Bothub?node-id=8-1961)，尺寸与交付记录见 [compact/README.md](compact/README.md)。`index.html` 已切换为紧凑版。

当前文案已删除口号和重复说明，登录与新建 Bot 表单同步简化。[查看当前预览](http://127.0.0.1:8317/index.html?v=6&screen=01-conversation)。

现已补齐 Bot 与消息右键菜单、手机长按及删除确认。可在[交互预览](http://127.0.0.1:8317/interaction.html?scene=01-conversation)操作示例。产品代码与运行数据未变更。

浏览器接管现已更新为[全窗口布局](https://www.figma.com/design/LNQ9ZyZkvm5XhXeoayZ5O3/Bothub?node-id=8-2219)，桌面和手机均收起固定侧栏。[直接查看全屏浏览器预览](http://127.0.0.1:8317/index.html?v=6&screen=02-takeover)。

以下章节保留初版的设计与导出记录；初版 Figma 页面和图片仍可用于对照。

2026-11-21。参考 Grokbot 与 OpenBot，为当前 BotHub 的中文、自托管、单管理员工作区制作的设计稿。产品源码与运行数据未变更。

## 查看

- [Figma 主工作台](https://www.figma.com/design/LNQ9ZyZkvm5XhXeoayZ5O3/Untitled?node-id=4-3)
- Figma 页面：`BotHub · 工作区重设计`，页面 ID `3:2`。
- 本地：打开 `index.html`，可查看整套画板、放大，并用左右方向键切换。
- `previews/final/` 是通过 Figma MCP Bridge 导出的最终 PNG；`previews/` 中另有桌面与手机拼图。

## 设计方向

以对话交办为中心，工作区随任务展开。深石墨灰背景、低对比容器层级和浅绿色主要操作，琥珀色用于人工接管。颜色同时配合文字、图标，不单独承担状态含义。参考的是工作组织方式和交互结构，BotHub 保留自己的名称、头像与视觉语言。

- 左侧：Bot 列表、搜索、新建与明确的活动状态。
- 中间：持续对话、可核对的执行过程、文件交付与补充要求。
- 右侧：同一 Bot 的浏览器、文件、任务与管理。
- 接管：明确区分返回对话、继续人工控制和交还 Bot；保持与当前实现相符。
- 手机：Bot、对话、工作区三处切换，接管时保留明确的交还入口。

## 画板与现有功能

| 画板 | 对应能力 |
| --- | --- |
| 01 对话工作台 | Bot 列表、持久对话、任务过程、交付文件、画面预览 |
| 02 人工接管浏览器 | 标签页、地址栏、远端文字输入、账号输入入口、截图、返回对话与交还 |
| 03 文件工作区 | 目录、上传、文件列表、文本预览、编辑副本、下载 |
| 04 任务历史与过程 | 历史列表、运行状态、执行时间线、交付引用与返回原对话 |
| 05 定时例程 | 每日时间、时区、目标、启停、下次运行和错过不补跑 |
| 06 Bot 资料与长期偏好 | 名称、分工、长期偏好、示教与例程入口 |
| 07 应用与模型设置 | 共用模型、Responses 协议、地址、模型、思考程度、密钥、管理员密码入口 |
| 08 新建 Bot 与空对话 | 新建表单、角色说明与空对话引导 |
| 09 登录与首次使用 | 登录布局、管理员密码入口与首次启动说明 |
| M01–M04 | 手机 Bot 列表、任务对话、文件工作区、人工接管 |
| 10 视觉规范与组件 | 色板、字体、状态、图标、头像、按钮与消息输入 |
| 00 设计总览 | 方向、范围与画板目录 |

桌面画板为 1440 × 960，手机画板为 390 × 844。总览及视觉规范使用各自的展示尺寸。

## 原生图层与组件

通过现有 Figma MCP Bridge 的 `import_html_layers`、文字和可见性工具创建。文字、容器、图标均为可编辑 Figma 图层。视觉规范包含 10 个原生 Component：3 个按钮、6 个状态和 1 个消息输入框。屏幕中的同类元素采用同一视觉参数；尚未转换成这些组件的实例，也未连接 Figma Prototype 跳转。

`figma-nodes.json` 保存画板 ID，`native-components.json` 保存原生组件 ID；会话 fallback fileKey 仅供当前连接使用，重开插件后应重新 `list_files`。

## 检查记录

- 15 次导入的实际图层数量均与预期相符。
- 15 个最终画板均通过插件成功导出。
- 对全部画板检查容器中的文字、矩形和框架边界，未发现超出父容器的内容。
- 已查看桌面与手机拼图、主工作台和视觉规范的真实 Figma 导出，检查中文、层级、排版和操作入口。
- 普通输入框移除了下拉箭头；搜索提示使用 Windows 的 Ctrl K。

静态画板使用示例 Bot、任务、文件与网页。浏览器区域中的 FIELDNOTES / example.com 为自绘示意页面。设计不代表正在发生真实任务，也不增加多人、频道、自动发布或新的连接器。视觉方案未改动现有 Vue 页面；本地预览提供画板浏览，不模拟后端行为。

## 后续落地对应

| 界面区域 | 当前源码 |
| --- | --- |
| 全局框架、Bot 导航与接管 | `web/src/App.vue` |
| 对话、文件交付 | `web/src/ChatPanel.vue` |
| 画面预览 | `web/src/ScreenPreview.vue` |
| 文件列表与文本副本 | `web/src/WorkspaceFiles.vue` |
| 任务历史 | `web/src/TaskHistory.vue` |
| 每日例程 | `web/src/BotRoutines.vue` |
| 长期偏好 | `web/src/BotPreferences.vue` |
| 全局模型与密码设置 | `web/src/ApplicationSettings.vue` |
| 通用样式 | `web/src/style.css` |

设计颜色与尺寸见 `tokens.json`。`generate.mjs` 生成可再次导入的图层 JSON、SVG 备用预览、manifest 与本地画廊；`qa-preview.py` 从最终 Figma PNG 生成拼图。重新生成源文件不会更新 Figma 现有节点；修改后需针对原节点更新并再次导出。

## 参考

- https://x.ai/bot
- https://x.ai/news/grok-bot-1-0
- https://openbot.run/app-preview （已查看公开交互预览）
- https://openbot.run/guides/ai-workspace-vs-chat
- 当前 BotHub README、产品方案及 Vue 源码
