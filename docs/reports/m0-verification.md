# M0 验收记录

测试日期：2026-11-19。Windows x64 开发机（build `26300.9974`），Go `1.25.5`、Node.js `24.6.0`。目标是同源合成测试页，网络为本机回环。浏览器是本机真实进程，但操作客户端是 Go 测试，不是真机手机。

本文记录 M0 内置场景的早期本机验收。后来增加的预设网站预览见 [Windows 多标签试跑](site-preview-benchmark.md)；真实 RainCPA 和 Debian VPS 的独立验证见 [VPS 实测](vps-benchmark.md)，不等同于手机验收或 Ubuntu 首发矩阵。

| 项目 | 状态 | 可复查依据 |
| --- | --- | --- |
| Windows x64 + Chrome `157.0.8103.80` | M0 本地运行通过 | `TestThreeBotsTakeover`：一个浏览器内三个隔离上下文，分别核对同源 Cookie 和 localStorage；Bot 2 接管期间，两路继续进展；中文输入、断线暂停、重连、交还后仍仅确认一次 |
| Windows x64 + Edge `143.0.3650.139` | M0 本地运行通过 | 同一 E2E 使用 `BOTHUB_BROWSER_EXECUTABLE` 指定 Edge |
| Linux x64 | 交叉构建通过；Debian 12 Headless Shell 运行通过 | Windows 交叉编译后，Debian VPS 上以普通用户实际运行 `TestThreeBotsTakeover`；Ubuntu 24.04 和完整 Chromium 的 Linux 验收待测 |
| SQLite 与工作区 | 本地测试通过 | 同 Bot 队列顺序、幂等派单、旧版本冲突、活动任务标为中断、保留待排队任务、重启后按 Bot 保留含中文/空格的工作区 |
| RainCPA Responses | 模拟验证和单模型真实验证通过 | `TestProbeStatelessHistoryThroughEino` 验证两轮工具往返、原始输出回传及 `call_id` 匹配；另测 429、超时、取消和非法参数。真实 `gpt-5.6-luna` 结果见 VPS 实测 |
| 真模型驱动三 Bot 与接管 | Debian VPS 内置场景通过 | `TestThreeBotsLiveModelTakeover` 使用同一真实模型、三个独立浏览器会话；接管其中一路时另两路点击继续，交还后全部完成。见 [VPS 联合测试](vps-benchmark.md#真实模型--eino--三-bot-浏览器联合测试) |
| 真模型驱动三 Bot 浏览真实站点 | 三路知乎通过；知乎 / X / GitHub 混合未通过 | `TestThreeBotsLivePublicBrowsing` 记录到三个独立的知乎会话均发生滚动，模型峰值同时在途 3。GitHub 曾完成一次站内导航，不稳定；X 无法从测试 VPS 连接。见 [真实网站记录](vps-benchmark.md#三-bot-自动浏览真实网站) |
| Windows 10 build 19045 / Windows 11 首发矩阵 | 待验 | 本地开发机结果不能证明最低系统版本兼容，也不代表 CI 已在 GitHub 执行 |
| 手机与 2 GB Ubuntu VPS、真实账户与站点 | 待验 | 未测端到端延迟、显示帧率、最长卡顿、进程树内存峰值、真实站点登录或 S0–S5 |

Chrome、Edge 本地回归均在控制 WebSocket 始终连接、客户端持续消费画面的采样窗口内，观察到 Bot 1 和 Bot 3 各从第 2 步推进到第 4 步。Windows CLI `doctor` 也实际启动了 Chrome 并从 CDP 读到版本。独立的本地测试可按 [README](../../README.md#自动化验收) 重现；步骤数会随机器负载和采样时机变化。E2E 对每个 Bot 要求完成 45 步，和 UI 默认的 24 步不同，以留出接管验证时间。

## 真机测试补录要求

按规格第 8–9 节分别记录完整 Chromium 和 Headless Shell 的系统、浏览器、站点类型、设备及网络。同一视口与质量下做三轮，记录每轮 S0–S3 进程树峰值、接管期间两个后台任务各自完成的操作数、手机端实际显示帧率、帧间隔 p95 及最长卡顿。用带可见输入编号的测试页从手机同一时钟采样，保留至少 100 个可匹配样本并单列丢失样本；当前实现没有手机侧自动测量工具，不将服务端发帧或 Go 测试接收统计当作手机端显示结果。未获得真实环境之前不填写估算值。
