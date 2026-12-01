# Botora 电脑接管验收

2026-11-30，使用 Windows 实体机、同一台电脑上的 Ubuntu 24.04.5 LTS 和 Intel macOS 15 VMware 来宾。

| 环境 | 已验证 | 仍待验证或达标 |
| --- | --- | --- |
| Windows 实体机 | DXGI Desktop Duplication、SendInput、NVENC、Intel QSV 和软件 H.264。Chromium 接管、视频重连、移动视口和交还后恢复任务均通过。人为丢弃最后一次 WebRTC 指针移动时，控制 WebSocket 将最终坐标补送到桌面。 | 独立设备间的局域网反馈延迟、AMD AMF 及 100 MB 内存目标。 |
| Ubuntu GNOME Wayland 来宾 | 通过 GNOME 门户授权已有的 VMware 显示器及键鼠，使用 PipeWire、GStreamer 和 libx264 采集 1080p。门户确认指针移动和 Shift 键事件。停止后 D-Bus 共享连接关闭。 | 浏览器端到端和 Linux 硬编码。GNOME 门户的「Virtual Monitor」使此来宾的 GNOME Shell 退出，普通显示器经重启恢复。 |
| Linux X11 虚拟桌面 | 在 Xvfb 验证 XShm 采集、H.264 编码及 XTEST 输入。 | 物理 Linux GPU 和独立设备间的浏览器反馈延迟。 |
| Intel macOS 15 来宾 | 同一来宾对照复现 NV12 启动失败，BGRA 可以取得首帧。修复后的 Botora 自动以 BGRA 重试，两档均输出 VideoToolbox 软件 H.264，码率调整和关键帧请求通过。JPEG 回退、CoreGraphics 移动、点击及中英文输入均通过。 | 实体 Intel 和 Apple Silicon 的硬编码、浏览器端到端延迟、1080p 资源占用和长时间采集待测。 |

## 性能测量

| 测量项目 | 结果 |
| --- | --- |
| Windows 1080p30 编码，180 秒 | NVENC 输出 5,399 帧，29.99 FPS，H.264 负载 1.58 Mb/s。FFmpeg 峰值工作集 317.2 MiB、私有提交 427.5 MiB。GPU 峰值独立显存 111.6 MiB、共享 GPU 内存 205.2 MiB。FFmpeg 平均占整机 CPU 3.67%。 |
| Windows 1080p60 编码，15 秒 | NVENC 输出 640 帧，实际 42.65 FPS。 |
| Windows 同机 Chromium，1080p | 两次播放均约 29 FPS，入站媒体 1.63–1.74 Mb/s。每次 24 个普通指针样本的 P50 为 144.5 和 152.0 ms，P95 为 188.6 和 200.3 ms。注入一次丢包后的最终坐标反馈为 193.1 和 186.2 ms。 |
| Ubuntu Wayland 1080p30 编码，180 秒 | libx264 输出 5,404 帧，30.02 FPS，H.264 负载 2.31 Mb/s。测试中有一段全屏动态测试图。GNU time 记录整条命令的最大进程 RSS 99.2 MiB，以及含约 66 秒授权等待在内的 50% 单核 CPU 占用。 |
| Intel macOS 15 来宾 1024×768，仅采集动态 Cocoa 窗口 | 按 60 FPS 采集和取消采集限流均得到约 30 FPS。另一轮对照中，严格按 `1/30` 秒限流时得到 23.3–24.2 FPS，改用 `1/60` 秒后得到 29.5 FPS。 |
| 同一来宾的软件编码探针 | `MaxFrameDelayCount` 设置为 0 或 1 均返回 `-12900`。在同轮 60 FPS 档对照中，从提交给 VideoToolbox 到编码回调的均值由约 558 ms 降到 26 ms。30 FPS 档逐帧完成编码时约 31 ms。每组测量约 3 秒。 |
| 同一来宾的最终 Botora 原生链路，动态 Cocoa 测试窗口 | 两轮复测每档约 8 秒。30 FPS 档输出 27.3–28.2 FPS，60 FPS 档输出 30.2–30.3 FPS。关键帧请求后约 13–31 ms 读到 IDR。H.264 负载约 0.30–0.39 Mb/s。两档均使用 BGRA 和 VideoToolbox 软件编码。 |

Windows 同机反馈从浏览器指针事件计到浏览器看到测试窗口变色。macOS 数值只覆盖采集、编码或读取 IDR 对应的阶段。Linux 和 macOS 流量来自编码负载，Windows 浏览器流量来自 WebRTC 媒体统计。Linux 的最大进程 RSS 与 Windows 的 FFmpeg 工作集使用不同口径。虚拟 GPU 未提供可比的显存或硬编数据。连续采集验证最长 180 秒。

## 回归检查

- `go test ./...`、`go vet ./...` 和 Linux amd64 交叉构建通过。Ubuntu 来宾执行了 Wayland 会话关闭回归用例。
- Vue 类型检查、72 项 Vitest 和 Vite 正式构建通过。Chromium 验证了桌面视口与移动视口。
- Windows 使用按 H.264 包分块的 FFmpeg 输出，读取当前帧时无需等下一帧。Wayland 门户终止共享后，Botora 结束当前会话并提示重新接管。
- macOS 软件编码逐帧完成，编码忙碌时只保留最新待编码画面。30 FPS 档给 ScreenCaptureKit 留出采集余量，再按目标帧率调度编码。调整采集间隔前，同一来宾两轮实测为 23.0 和 24.5 FPS。Intel 来宾原生回归和 Apple Silicon 的 cgo 测试程序交叉链接通过。

## Windows 和 Linux 的 1080p60 复测

2026-12-01。Windows 和 Linux 的 WebRTC 接管优先以 1080p60 启动，采集启动失败时尝试 1080p30，网络拥塞时按现有策略降档。Windows 在 1080p60 档使用原生 DXGI 采集时钟。FFmpeg 的 D3D11 采集路径可将画面留在同一块 Intel GPU 上完成缩放、颜色转换和 QSV 编码。Linux 直接读取按包封装的 H.264，减少一帧等待。Wayland 60 FPS 档按实际新画面节奏发送，静止时保活。

| 环境和时长 | 帧率和帧间隔 | 资源及反馈 |
| --- | --- | --- |
| Windows 实体机，原生 DXGI + NVENC，1080p60，90 秒单独测量 | 输出 5,378 帧，59.75 FPS。逐秒窗口最小 42 帧，中位数 60 帧。输出间隔 P95 27.6 ms，最长 52.0 ms。 | H.264 负载 1.39 Mb/s，Go 测试进程的堆峰值 10.5 MiB。 |
| Windows 实体机，原生 DXGI + NVENC，1080p60，180 秒并行负载 | 输出 10,682 帧，59.34 FPS。逐秒窗口最小 31 帧，中位数 60 帧。输出间隔 P95 27.0 ms，最长 90.2 ms。 | H.264 负载 1.38 Mb/s。FFmpeg 整机 CPU 均值 7.69%，工作集峰值 206.1 MiB，私有提交峰值 313.7 MiB。独立显存峰值 111.6 MiB，共享 GPU 内存峰值 117.2 MiB。 |
| Windows 同机 Chromium，1080p，两轮各 15 秒 | 每轮解码 900 帧。实际呈现 58.97–59.08 FPS，呈现间隔 P95 21.1–21.3 ms。 | 入站视频约 1.43–1.46 Mb/s。同机鼠标反馈 P50 73–77 ms、P95 95–98 ms。人为丢弃一次移动后，最终坐标反馈为 125 ms 和 146 ms。 |
| Ubuntu X11，Xvfb 1080p 动态画面，60 秒 | XShm + libx264 输出 3,600 帧，60.00 FPS。逐秒 59–61 帧，输出间隔 P95 18.6 ms，最长 25.6 ms。解码去重后仍有 3,600 帧。 | H.264 负载 5.97 Mb/s。GNU time 记录的进程最大 RSS 102.0 MiB，含测试预热的 CPU 为 103% 单核。 |
| Ubuntu GNOME Wayland，1080p 动态画面，60 秒 | PipeWire + libx264 输出 2,669 帧，44.47 FPS。解码去重后有 2,564 帧，约 42.7 FPS。输出间隔 P95 32.3 ms，最长 40.7 ms。 | H.264 负载 2.73 Mb/s。GNU time 记录的进程最大 RSS 94.3 MiB，含授权和测试预热的 CPU 为 103% 单核。 |

Wayland 来宾的显示模式标称 60 Hz。屏幕采集对照在跳过编码时读到约 41 FPS 的变化画面。定帧版本曾每秒输出约 60 个编码包，其中仅约 37 帧有可见变化。最终版提高了新画面交付率，这台来宾仍未达到 60 FPS。Linux 浏览器播放、物理 GPU 硬编码和独立设备间的反馈仍待测。

`go test ./...`、`go vet ./...` 和 Linux amd64 构建通过。Windows Chromium 复测了视频重连、移动视口、交还与任务恢复。Ubuntu 来宾的新版服务已通过启动检查。
