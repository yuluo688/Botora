# Browser & Host Control

Botora pairs autonomous browser and host execution with live human takeover so you never have to hand over raw account logins to an AI or run unattended blind.

## Persistent Browser Workspace & Live Takeover

- **Isolated Persistent Profiles**: Each Bot uses `<data_dir>/bots/<bot_id>/browser-workspace` and `browser-downloads`, keeping cookies and site sessions across tasks (`1440 × 810` default viewport) behind Botora's controlled public-web CONNECT egress proxy.
- **Chromium sandboxing.** Bots can select `no_sandbox` when opening or searching the web. `true` disables the sandbox and `false` enables it. Omitting it keeps the live browser's mode. New launches default to disabling the sandbox under Linux root and enabling it elsewhere. A mode change restarts Chromium with the same profile and closes live tabs.
- **Live Human Takeover**:
  1. Open **Workspace → Screen** in the conversation header to view active or retained browser tabs.
  2. Click **Take Over** to lock the session for human control. The Bot pauses and fences any in-flight tool steps.
  3. Complete sign-ins, 2FA, CAPTCHAs, or approvals directly. Saved entries in **Application Settings → Vault** can autofill matching-origin login forms without exposing plaintext passwords to the AI model.
  4. Click **Return to Bot** when done—the Bot re-observes the updated screen and continues from an idempotent checkpoint (`assistant_checkpoints`).

> **Note:** Always complete sensitive logins or confirmations on pages you trust.

## Three-Tier Host Permissions (`host_control`)

Configure `host_control` per Bot under **Workspace → Manage**:

| Level | Scope |
| --- | --- |
| **`standard`** (default) | Allows safe read operations and pops interactive human approval cards before risky host writes, shell execution, or desktop input |
| **`full`** | Permits host operations outside Botora's `data_dir`; cannot be escalated from `standard` or `off` via chat tools |
| **`off`** | Disables all host and desktop control tools for that Bot |

Available host capabilities include system resource metrics, file search/read/edit, bounded shell commands (PowerShell on Windows / `sh` on Unix, `30s` default / `300s` max timeout), background process management (`host_background`), and desktop window/clipboard/input tools.

## Desktop Takeover & Streaming Requirements {#desktop-streaming}

Botora streams live desktop takeover over **WebRTC H.264** with DataChannel pointer updates, and automatically falls back to **JPEG delta frames** if H.264 capture or encoding is unavailable.

| Platform | Desktop Video & Input Requirements |
| --- | --- |
| **Windows** | Interactive logged-in desktop session (not non-interactive Session 0); `ffmpeg` in `PATH` with `ddagrab` and `libx264` (automatically prefers `h264_nvenc`, `h264_qsv`, or `h264_amf` when available) |
| **macOS 12+** | Built with `CGO_ENABLED=1` (ScreenCaptureKit + VideoToolbox + CoreGraphics); grant **Screen Recording** and **Accessibility** permissions under **System Settings → Privacy & Security** |
| **Linux X11** | Graphical X11 session (or authorized Xvfb) preserving `DISPLAY` and X authority; `ffmpeg` with `x11grab` and `libx264` (optional `h264_vaapi` / `h264_nvenc`) + XTEST (`scrot`, `import`, or `gnome-screenshot` for JPEG fallback) |
| **Linux Wayland** | Desktop portal supporting `ScreenCast` / `RemoteDesktop`, PipeWire, GStreamer (`gst-launch-1.0` with `pipewiresrc`), and `ffmpeg` |

For WebRTC over Cloudflare Tunnel or symmetric NAT, see [Remote Access → Desktop Streaming over Tunnels](./remote-access#turn).
