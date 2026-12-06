# 安全配置

Botora 面向单管理员自托管环境设计，落实最小权限运行、本地密钥加密与提示词注入隔离。

## 认证、会话与 Web 加固

- **非特权运行**：Botora 拒绝以 `root`（`euid == 0`）运行，确保 Chromium 始终保持完整沙箱隔离。
- **管理员密码**：采用 Bcrypt（cost `12`）存储，要求不少于 8 个字符、不超过 72 字节，且必须包含大写字母、小写字母、数字和符号；修改密码会立即吊销当前接管控制租约。
- **会话 Cookie**：使用 `HttpOnly` 与 `SameSite=Strict`，HTTPS 请求下自动附加 `Secure`。
- **Origin 与 CSRF 校验**：变更请求与 WebSocket 控制连接强制校验请求 `Origin`，已登录变更请求同时以恒定时间校验 `X-CSRF-Token`。
- **严格响应头与 CSP**：
  - `X-Content-Type-Options: nosniff`
  - `Referrer-Policy: no-referrer`
  - `X-Frame-Options: DENY`
  - `Content-Security-Policy: default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; connect-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'`
  - `/` 与 `/api/` 返回 `Cache-Control: no-store`。

## 本地加密保险库

- 系统在 `<data_dir>/.application-key` 生成 256 位随机密钥（`0600` 权限），使用 **AES-GCM** 加密存储配置与凭据。
- **受保护数据**：模型 API Key、MCP 环境变量与请求头、Tailscale Auth Key、ChatGPT OAuth 令牌、网站登录密码库与个人资料库。
- **只读脱敏**：设置读取接口仅返回是否存在标记（`has_key`、`has_env`、`has_headers`、`has_auth_key`），不返回密钥明文。
- **网站登录自动填充**：仅向协议、主机、端口和路径完全匹配的登录表单注入凭据，绝不将明文密码送入模型上下文。
- **子进程环境净化**：派生 Chromium 或宿主机子进程前自动剥离 `RAINCPA_API_KEY`、`BOTORA_MODEL_API_KEY` 与 `BOTORA_UPDATE_GITHUB_TOKEN`。

## 污点追踪、围栏控制与沙箱隔离

- **提示词注入污点追踪**：网页、搜索、文件、剪贴板、MCP 工具与跨 Bot 消息的返回结果会自动标记污点（`taintedUntrusted` / `taintedExternal`），后续触发高危或管理类操作前强制要求人工确认卡片批准。
- **双锁与代次围栏**：工具调用在 `r.gate.Lock()` → `s.mu.Lock()` 下核对执行代次 `r.gen`。点击「接管」或发送插话后代次立即递增，拦截所有过期在途调用。
- **宿主机权限分级（`host_control`）**：除非确需无人值守操作，否则保持为 `standard`（高危动作需人工审批）或 `off`。
- **工作区与更新校验**：工作区文件访问由 `os.Root` 约束防逃逸，`botora workspace-check` 基于 `wazero` 运行无 WASI 检查，更新包均须通过 Ed25519 签名与 SHA-256 校验。

## 生产加固建议

1. 配合 Caddy / Nginx 反代时将监听保持在 `127.0.0.1:8787`，或使用 Tailscale 私网，不要将明文 HTTP `:8787` 直接暴露至公网。
2. 在「**应用设置 → 远程访问**」启用「**远程强制 HTTPS**」。
3. `botora backup` 备份包含 `.application-key` 与浏览器登录状态，请妥善存放于权限受限的目录或加密介质。

安全漏洞请按照 [SECURITY.md](https://github.com/yuluo688/Botora/blob/master/SECURITY.md) 私下报告。
