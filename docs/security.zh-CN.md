<p>
  <a href="security.md">English</a> ·
  <strong>简体中文</strong>
</p>

# 安全架构与配置

Botora 面向单管理员自托管场景设计，坚持本地数据主权与明确的最小权限边界。

## 认证、会话与 Web 安全加固

- **服务账户的权限**决定宿主机操作的权限范围。Botora 支持以 `root`（`euid == 0`）启动。
- **管理员密码策略**：使用 Bcrypt（cost `12`）哈希存储。密码要求至少 8 个字符、不超过 72 字节，且必须包含大写字母、小写字母、数字和符号；修改密码会立即吊销所有活跃接管租约。
- **会话 Cookie**：签发 `HttpOnly`、`SameSite=Strict` 同源 Cookie，在 HTTPS（或来自回环反代的 `X-Forwarded-Proto: https`）下自动附加 `Secure` 属性。
- **Origin 与 CSRF 防护**：所有变更型接口及 WebSocket 控制通道均严格比对请求 `Origin` 与允许列表，已登录变更请求同时以恒定时间比对 `X-CSRF-Token` 请求头。
- **HTTP 安全响应头与严格 CSP**：全站响应统一附带：
  - `X-Content-Type-Options: nosniff`
  - `Referrer-Policy: no-referrer`
  - `X-Frame-Options: DENY`
  - `Content-Security-Policy: default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; connect-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'`
  - `/` 与 `/api/` 接口附加 `Cache-Control: no-store`。

---

## 本地加密保险库与凭据隔离

敏感凭据在持久化与接口响应阶段严格隔离：

- **应用密钥**：在 `<data_dir>/.application-key` 生成 256 位随机密钥（`0600` 权限），使用 **AES-GCM** 加密存储配置与凭据。
- **受保护资产**：模型 API Key、MCP 环境变量与请求头、Tailscale Auth Key、ChatGPT OAuth 令牌、网站登录密码库以及个人资料库。
- **只读脱敏**：`GET /api/settings` 仅返回状态标记（`has_key`、`has_env`、`has_headers`、`has_auth_key`），绝不回显明文密钥。
- **网站密码库安全代填**：保存的网站凭据仅在匹配协议、域名、端口与路径的登录页面上直接注入浏览器表单，绝不将密码明文暴露给 AI 模型上下文。
- **子进程环境净化**：启动 Chromium 或宿主机子进程前，自动剔除 `RAINCPA_API_KEY`、`BOTORA_MODEL_API_KEY` 与 `BOTORA_UPDATE_GITHUB_TOKEN`。

---

## 工具隔离、污点追踪与宿主机权限

### 三级宿主机权限（`host_control`）

在每个 Bot 的「**工作区 → 管理**」中独立配置：

| 模式 | 权限范围 |
| --- | --- |
| **`standard`**（默认） | 允许常规安全读取；涉及敏感写入、命令执行或桌面输入时强制弹出人工确认卡片审批 |
| **`full`** | 允许操作 Botora `data_dir` 之外的宿主机资源；严禁由对话内工具将 `standard`/`off` 直接提升为 `full` |
| **`off`** | 彻底禁用该 Bot 的全部宿主机与桌面控制工具 |

### 提示词注入污点追踪

凡从外部或不可信渠道进入任务上下文的数据——包括网页内容、搜索结果、文件读取、剪贴板、MCP 工具返回以及跨 Bot 协同消息——均会触发污点标记（`taintedUntrusted` / `taintedExternal`）。随后执行定时任务创建、Bot 管理或高危宿主机动作时，系统强制要求人工通过确认卡片批准。

### 并发控制与租约围栏

每次受控工具调用都会在 `r.gate.Lock()` → `s.mu.Lock()` 锁序下校验执行代次 `r.gen`。用户点击「接管」或发送插话时，代次立即递增，所有在途旧工具调用将被安全拦截；关键副作用动作通过 `assistant_checkpoints` 持久化幂等凭证。

---

## 浏览器、工作区与更新安全

- **Chromium 沙箱。** Bot 通过 `open_browser_workspace` 或 `search_public_web` 选择 `no_sandbox`。`true` 关闭 Chromium 的操作系统沙箱，`false` 启用沙箱。省略时沿用现有浏览器的模式，新启动时 Linux root 默认关闭沙箱，其他环境默认开启。切换模式会使用同一份 Bot 浏览器资料（`<data_dir>/bots/<bot_id>/browser-workspace`）重启 Chromium，并关闭当前标签页。
- **Chromium 网络**在无头模式下禁用非代理 WebRTC UDP。配置为公开网页访问的浏览器通过受控 CONNECT 出口代理联网。
- **工作区防逃逸**：基于 Go 标准库 `os.Root`（`internal/workspace`）限制路径访问，防止符号链接或目录穿越。
- **无 WASI 沙盒检查**：`botora workspace-check` 使用 `tetratelabs/wazero` 在无 WASI 权限环境下运行工作区 WebAssembly 检查模块。
- **安装校验与 Ed25519 签名自更新**：`botora-install-linux.sh` 通过 HTTPS 核对 `SHA256SUMS` 归档摘要。发行包默认来自 GitHub。请只配置你信任的镜像来提供归档和校验文件。`botora update` 在替换二进制前校验 `manifest.json.sig` 的 Ed25519 签名及归档 SHA-256 摘要，并拒绝非 HTTPS 下载重定向。

---

## 生产环境加固清单

1. 配合 Caddy / Nginx 反代时将 `listen` 保持为 `127.0.0.1:8787`，或使用 Tailscale 私网；不要将明文 HTTP `:8787` 直接暴露在公网。
2. 验证 HTTPS 访问正常后，在「**应用设置 → 远程访问**」开启「**远程强制 HTTPS**」。
3. 除非确需无人值守的宿主机自动化，否则将 Bot 的 `host_control` 保持在 `standard` 或 `off`。
4. 妥善保管 `botora backup` 备份文件（内含 `.application-key` 与浏览器登录态），仅保存在受限访问的存储介质中。

如需私下报告安全漏洞，请参阅 [SECURITY.md](../SECURITY.md)。
