# AGENTS.md

## root 运行与 Chromium 沙箱

本节适用于整个仓库。只有用户明确授权变更对应策略时，才可修改或删除本节，或通过代码、工具参数、配置、启动脚本改变下列行为。修复、重构和依赖升级都须遵守这些约定。

### root 运行

- `botora serve` 和 `botora workspace-check` 必须允许 root（`euid == 0`）按正常流程执行。Linux 标准 systemd 安装使用独立的 `botora` 服务账户。

### Chromium 沙箱

- Bot 可根据任务和本机启动条件，在 `open_browser_workspace` 或 `search_public_web` 的单次调用中传入可选布尔参数 `no_sandbox`。`true` 关闭 Chromium 沙箱，`false` 请求启用沙箱。显式值优先于平台默认值。
- 省略 `no_sandbox` 时，有可复用的 Bot 浏览器会话就保留其沙箱模式，否则按平台默认值启动 Chromium。仅 Linux root（`euid == 0`）默认关闭沙箱，其他环境默认开启。
- 显式选择与现有会话不同的模式时，关闭旧浏览器及其标签页，用同一份 Bot 持久浏览器资料重启 Chromium。所选模式启动失败时，直接返回错误。
- 原生窗口和无头模式都须在其他 chromedp 启动选项之后显式设置 `no-sandbox`，确保 `false` 能覆盖 chromedp 的 root 默认行为。
