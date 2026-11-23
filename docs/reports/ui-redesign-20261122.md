# Figma 界面落地 · 2026-11-22

实现参考 `design/bothub-ui-20261121/compact` 与 Figma 页面「BotHub · 精致紧凑版」。此次修改的是实际 Vue / Go 软件，设计画廊仍独立保留。

## 界面与交互

- 深色紧凑工作台：48px 导航、216px Bot 侧栏、60px 顶栏、344px 工作区；保留对话草稿、SSE 同步、真实运行状态与交付。
- 工作区仅展示画面、文件、管理。文件与管理支持展开；独立任务历史入口移除，聊天仍可查看当前执行过程。
- 浏览器接管铺满窗口，桌面顶部控制区 100px。文字输入、账号输入与截图等低频操作按需展开。返回对话保留控制权，交还后原任务继续；手机接管时收起底部导航。
- 文件目录、文本预览、Markdown 预览、上传、新目录与另存副本使用原安全接口；不覆盖原文件。
- 新建和外观编辑共用 `AppearanceEditor.vue`：10 色、6 形状、2 种效果、16 种眼神、随状态开关、随机眼神与六种状态预览。桌面弹窗 448 × 576，手机 366 × 670。
- 头像跟随真实运行状态，工作轻摆和扫动视线，暂停停止；后台、屏幕外、减少动态效果会暂停动画，缩略图静止。
- Bot 菜单提供置顶、重命名、文件、设置、例程与删除。右键不切换 Bot。消息菜单提供复制、引用、编辑并重发、复制 Markdown、重新生成及删除。重新发送会创建一条新请求，保留原消息。
- 手机底部导航与操作面板；提供 500ms 长按逻辑及抬手 click 抑制、10px 滑动取消。键盘支持 Shift+F10、方向键、Home、End、Esc。

## 数据与接口

schema 18 新增 `bots.appearance / pinned / archived`、`bot_requests.appearance` 与 `chat_messages.deleted`。颜色、形状、效果、眼神均按白名单校验，外观参与创建幂等键的内容校验。

- `POST /api/bots`、`PATCH /api/bots/{bot}`：可附带 `appearance`。
- `PATCH /api/bots/{bot}/ui`：更新外观或置顶。
- `DELETE /api/bots/{bot}`：移入已删除列表，保留原文件和历史，同时暂停例程；拒绝活动任务与浏览器控制租约。
- `GET /api/bots/removed`、`POST /api/bots/{bot}/restore`：查看与恢复。
- `DELETE /api/bots/{bot}/messages/{task}/{role}`：删除单侧消息；检查 Bot 归属和活动任务，清除旧摘要，从之后的模型上下文中排除对应轮次。执行记录本身保留。

以上接口沿用登录、Origin 与 CSRF 检查。Bot 删除与 worker 领取、人工控制租约通过 Service 锁和数据库事务协调。恢复不自动启用已暂停的例程。现有 32 个 Bot ID 的总容量规则未调整。

## 验证

- `npm.cmd --prefix web run build`：通过，界面已嵌入 Go 产物。
- `go test ./...`：通过；要求 `BOTHUB_E2E=1` 的历史 Chromium 自动化测试未在本轮启用，不能作为已执行记录。
- 新增存储测试覆盖外观持久化、幂等、置顶、移除／恢复、文件保留、忙碌保护、消息归属与模型上下文排除。
- 新增 HTTP 测试覆盖登录、CSRF、非法外观、创建、置顶、移除、对话不可见及恢复。
- 实际浏览器验收 17 项通过，零脚本错误。使用真正的产品前端、API、SQLite、SSE 和浏览器控制通道；模型与目标网页为本机合成服务，不使用用户模型或聊天数据。
- 实测完成：创建、重启保留外观、置顶刷新保留、引用、删除消息刷新保留、文件预览与保存副本、Bot 删除与恢复、桌面／手机布局、动效、减少动态效果。
- 接管实测：网页按钮响应点击，返回聊天仍保留控制，交还后合成任务继续；手机接管区域占满 390 × 844。触屏长按尚未用真实触屏设备验证；手机操作面板通过右键入口验证。
- 测试使用的视口与媒体覆盖均已恢复。

证据见 [browser-audit.json](../verification/ui-redesign-20261122/browser-audit.json)，截图保存在同目录。

## 构建与备份

最新可执行文件：`bin/ui-redesign/bothub.exe`。源码备份、旧二进制、旧配置和升级前完整数据保存在 `bin/ui-redesign-backup-20261122/`。

原启动入口为根目录 `start-v1-dev.cmd`，使用安装目录 `bin/v1-dev-workspace-continuity-20261120/bothub-v1-dev-windows-amd64/` 的二进制与 `v1-dev.json`。现有实例的只读检查结果为 schema 12、5 个 Bot、31 项已结束的任务、0 个启用的例程。已在替换前完整备份；没有使用原实例进行消息、模型或网页测试。

用户确认后，最新版已更新到原安装目录并在 http://127.0.0.1:8792 启动（PID 11232）。已通过浏览器确认登录页正常，仍使用原管理员密码。schema 已从 12 迁移到 18；原有 5 个 Bot、31 项任务、54 条消息的原字段逐表校验一致，配置和应用密钥未改动，SQLite quick_check 通过。部署前后记录见 deployment-before.json、deployment-after.json 与 build-audit.json，页面截图为 installed-ready.jpg。

