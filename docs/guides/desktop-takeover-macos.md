# macOS 电脑接管验收

在 Intel 与 Apple Silicon 的本地图形登录会话中各跑一遍。macOS 12.3 及以上可通过 ScreenCaptureKit 采集主屏幕，VideoToolbox 优先选择硬件 H.264 编码，再尝试软件编码。原生输入使用 CoreGraphics。缺少原生视频能力时，浏览器可以进入 JPEG 兼容模式。

ScreenCaptureKit 优先使用 NV12。部分虚拟显卡会在 NV12 启动实时采集时返回图形错误，Botora 会关闭这次采集并以 BGRA 重试，继续使用 VideoToolbox 编码。

从源码运行时需要 Xcode Command Line Tools。执行 `make build` 生成启用原生桌面功能的二进制，然后按仓库的 source-dev 配置启动。到「系统设置 → 隐私与安全性」为实际运行 Botora 的应用或终端启用「屏幕和系统音频录制」及「辅助功能」。较早的 macOS 将录制权限显示为「屏幕录制」。更改权限后重新启动 Botora。

## 原生采集与编码

在登录会话的终端运行以下命令。在 Mac 主屏幕上持续播放高帧率动画，让捕获画面持续变化。静态屏幕会按需重复少量帧，空闲时的输出帧率会降低。

```bash
CGO_ENABLED=1 BOTORA_MACOS_DESKTOP_E2E=1 \
  go test ./internal/host -run '^TestDarwinInteractiveDesktopVideo$' -count=1 -v
```

记录两档的首帧时间、实际编码帧率、H.264 负载速率、编码器类型和屏幕逻辑坐标。测试也校验首帧携带参数集和 IDR、码率变更和关键帧请求。设 `BOTORA_MACOS_DESKTOP_MEASURE_DURATION=30m` 与 `-timeout=75m` 可把每档延长至 30 分钟。如果系统无法给临时测试进程授权，可用 `go test -c` 将测试二进制放在固定路径，再在已授权的终端中运行。

## 浏览器体验与资源

- 在同一局域网的另一设备打开 Botora，接管并测试移动、拖拽、滚轮、按键组合和中文输入。覆盖 Safari 及 Chromium 浏览器，并在移动端测试点击、拖拽和软键盘。
- 用 WebRTC 诊断记录解码分辨率、帧率、丢包和实际入站流量。测操作反馈延迟时，用高帧率相机同时拍摄触发输入和查看端画面变化，统计中位数与第 95 百分位。WebRTC 往返时间可另行记录。
- 用「活动监视器」或 `top -l 10 -s 1 -pid <Botora PID>` 采样 Botora 的 CPU 和内存。Intel Mac 记录可读取的 GPU 显存指标。Apple Silicon 使用统一内存，应记录进程内存和可读取的 GPU 或媒体引擎指标。用 `nettop -P -L 31 -p <Botora PID>` 记录服务进程的流量，对照浏览器的媒体统计。
- 分别记录接管前、接管中和交还后的指标。持续接管期间切换网络条件，检查画质变化、断线恢复和原任务继续执行。交还后确认采集与编码资源释放，并确认新一轮接管仍可获取首帧。
- 用 `CGO_ENABLED=0` 构建兼容版本测试 JPEG 路径，再在权限未授权、注销或缺少图形会话的场景确认 Botora 能提示失败并结束采集。
