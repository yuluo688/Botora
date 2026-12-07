# 浏览器与宿主机控制

Botora 将自动化的浏览器及宿主机操作与实时人工接管相结合，既保持任务连贯性，又避免把账号密码交给模型或盲目放权执行高危操作。

## 持久浏览器工作区与实时接管

- **隔离的持久化资料**：每个 Bot 使用 `<data_dir>/bots/<bot_id>/browser-workspace` 与 `browser-downloads`，默认 `1440 × 810` 视口，完整保留登录态与 Cookie，并经受控公开网页 CONNECT 出口代理访问外部网络。
- **Chromium 沙箱。** Bot 打开网页或搜索时可以传递 `no_sandbox`，`true` 关闭沙箱，`false` 启用沙箱。省略时沿用现有浏览器的模式，新启动时 Linux root 默认关闭沙箱，其他环境默认开启。切换模式会使用同一份浏览器资料重启 Chromium，并关闭当前标签页。
- **人工接管与交还**：
  1. 在对话顶部打开「**工作区 → 画面**」，查看运行中或保留的浏览器标签页。
  2. 点击「**接管**」锁定会话；Bot 立即暂停并拦截在途的过期工具调用。
  3. 在画面中直接完成登录、二次验证或确认步骤；「**应用设置 → 保管库**」中的同源网站凭据可安全自动填充登录表单，绝不泄露明文给模型。
  4. 完成后点击「**交还 Bot**」，Bot 重新观察页面并从幂等检查点（`assistant_checkpoints`）恢复执行。

> **提示：** 请只在受信任页面输入敏感账号与验证码。

## 三级宿主机权限（`host_control`）

在 Bot 的「**工作区 → 管理**」独立设置：

| 权限级别 | 能力范围 |
| --- | --- |
| **`standard`**（默认） | 允许常规安全读取；高危文件写入、命令执行或桌面键鼠输入前弹出人工确认卡片审批 |
| **`full`** | 放行 Botora `data_dir` 之外的宿主机操作；严禁由对话工具将权限直接提升至 `full` |
| **`off`** | 禁用该 Bot 的全部宿主机与桌面控制工具 |

宿主机工具涵盖系统资源监控、宿主机文件检索与读写编辑、有限超时命令执行（Windows PowerShell / Unix `sh`，默认 `30s` / 最长 `300s`）、后台进程管理（`host_background`）及窗口/剪贴板/桌面输入控制。

## 桌面接管与视频推流要求 {#desktop-streaming}

桌面接管默认通过 **WebRTC H.264** 与 DataChannel 传输画面及光标位置；当采集或编码条件不满足时，自动降级为 **JPEG 差量帧流**。

| 平台 | 桌面视频与控制依赖 |
| --- | --- |
| **Windows** | 运行于已登录交互式桌面会话（非 Session 0）；`PATH` 中需提供支持 `ddagrab` 与 `libx264` 的 `ffmpeg`（存在 `h264_nvenc`、`h264_qsv`、`h264_amf` 时自动优先） |
| **macOS 12+** | 使用 `CGO_ENABLED=1` 编译（ScreenCaptureKit + VideoToolbox + CoreGraphics）；在「系统设置 → 隐私与安全性」授予「屏幕录制」与「辅助功能」权限 |
| **Linux X11** | 处于活跃 X11 会话（或已授权 Xvfb），保留 `DISPLAY` 与 X 授权；需带 `x11grab` 与 `libx264` 的 `ffmpeg` 及 XTEST（JPEG 降级依赖 `ffmpeg`、`scrot`、`import` 或 `gnome-screenshot`） |
| **Linux Wayland** | 需支持 `ScreenCast` / `RemoteDesktop` 的桌面门户（Portal）、PipeWire、GStreamer（含 `pipewiresrc` 插件的 `gst-launch-1.0`）以及 `ffmpeg` |

经 Cloudflare Tunnel 或复杂 NAT 进行桌面推流，参阅[远程访问 → 穿透与 TURN 配置](./remote-access#turn)。
