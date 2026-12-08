<p>
  <a href="models.md">English</a> ·
  <strong>简体中文</strong>
</p>

# 模型配置指南

Botora 原生适配四大模型接口协议，并支持通过 ChatGPT Plus / Pro OAuth 授权登录。所有服务商 API Key 与 OAuth 令牌均使用本地 `<data_dir>/.application-key` 通过 AES-GCM 加密保存。

## 支持的模型协议

在 Web 端「**应用设置 → 模型配置 → 添加提供商**」中管理服务商与模型：

| 协议 | `protocol` 字段值 | 接口地址要求 |
| --- | --- | --- |
| **OpenAI Responses**（默认） | `responses` | 以 `/v1` 结尾的基础地址，或完整 `/responses` 地址 |
| **OpenAI Chat Completions** | `chat_completions` | 以 `/v1` 结尾的基础地址，或完整 `/chat/completions` 地址 |
| **Anthropic Messages** | `anthropic` | 基础地址或 `/v1/messages` 接口地址 |
| **Google Gemini** | `gemini` | Gemini API 基础地址（如 `.../v1beta`） |

> **严格的协议语义：** Botora 按所选协议发送原生请求，**不会**猜测厂商私有扩展参数，也不会在失败时私自切换为其他协议重试。请确保所选协议与上游服务商接口一致。

### 模型探测、上下文窗口与推理深度

- **测试并拉取模型**：添加或编辑服务商时，点击「**测试并拉取模型**」可检查网络与鉴权连通性、测量延迟并导入模型列表，也可手动补充模型 ID。
- **上下文长度（`context_tokens`）**：留空使用模型默认窗口，或按实际模型上限显式设置，以便系统在超预算前准确触发自动上下文压缩。
- **推理深度（`reasoning_effort`）**：可按模型设置默认值，也可在单聊顶部实时切换：
  `none`、`minimal`、`low`、`medium`、`high`、`xhigh`、`max`（或保持模型默认）。
- **加密推理状态（`include_encrypted_reasoning`）**：仅支持 `responses` 协议。
- **独立绑定与备用模型**：
  - 每个 Bot 可选择跟随「**全局默认模型**」，或独立绑定任意已配置的服务商与模型。
  - 可在模型配置中指定**备用模型（`backup_model`）**，在上游瞬时故障或冷却时提供弹性降级重试。
- **Token 用量统计**：在「**应用设置 → 系统管理**」开启或关闭用量统计后，可在左侧栏「**Token 用量**」按今日、近 7 天、近 30 天、全部及按模型/任务查看明细。

---

## ChatGPT OAuth

Botora 内置官方 PKCE 回调授权流程，支持 ChatGPT Plus / Pro 订阅账号直接同步可用模型（过滤自 `GET /v1/models` 列表），并提供令牌自动保活、JWKS 校验与多账号管理。

### 网页端授权（本机或远程浏览器）

1. 在本机（`http://127.0.0.1:8787` 或 `http://localhost:5173`）或远程浏览器打开面板。
2. 进入「**应用设置 → 模型配置 → 添加提供商**」。
3. 选择 **ChatGPT 登录** 并点击登录：
   - **本机访问**：浏览器会自动回调 `http://127.0.0.1:<port>/auth/callback` 完成授权。
   - **远程访问**：在当前浏览器打开授权页完成登录后，将地址栏跳转的 `http://127.0.0.1:.../auth/callback?...` 回调链接粘贴回面板即可（若配置了 SSH `1455` 端口转发也可自动完成）。
4. 同步可用模型并保存配置。

### 无头服务器通过 CLI 与 SSH 转发授权

在没有桌面浏览器的服务器上，可使用 `botora chatgpt-oauth` 完成登录与迁移：

```bash
botora chatgpt-oauth <host-id|accounts|login|logout|export|import> [选项]
```

通过 SSH 本地端口转发（回调端口 `1455`）完成无头授权：

1. 在本地工作站执行端口转发并保持会话开启：

   ```bash
   ssh -N -L 1455:127.0.0.1:1455 deploy@server.example.com
   ```

2. 在服务器终端运行登录命令（如使用自定义配置文件请传入 `-config`）：

   ```bash
   botora chatgpt-oauth login -config /path/to/config.json -label "工作账号"
   ```

3. 在本地浏览器打开终端输出的官方授权链接完成登录，回调请求会经由 SSH 隧道转发至服务器上的 `127.0.0.1:1455` 并完成令牌保存。

#### 其余 `chatgpt-oauth` 子命令

| 子命令 | 用途 |
| --- | --- |
| `host-id` | 查看或初始化本机 `ext_agent_host_id` |
| `accounts` | 以 JSON 格式列出已关联的 ChatGPT OAuth 账号 |
| `login [-account <id> -reauth] [-label <name>]` | 发起新账号登录或对已有账号重新授权 |
| `logout -account <id>` | 尝试远端撤销令牌并清除本地凭据 |
| `export -account <id> -out <file>` | 导出加密凭据包（`0600` 权限）用于跨机迁移 |
| `import -in <file> [-adopt-host-id]` | 在目标实例导入凭据包 |

> **安全提示：** 导出的凭据包包含敏感授权信息，请使用加密通道（如 `scp`）传输，并在目标服务器完成导入后立即删除临时导出文件。

---

## 模型接口探针：rainprobe

仓库内置 `rainprobe`（`cmd/rainprobe`），可对 OpenAI Responses 兼容接口执行两轮合成工具调用探测，校验工具调用链路是否正常。

1. 参考 [`deploy/rainprobe.example.json`](../deploy/rainprobe.example.json) 编写探针配置文件。
2. 通过环境变量 `RAINCPA_API_KEY` 或 `-key-file <路径>` 传入 API Key：

```bash
RAINCPA_API_KEY=sk-... ./bin/rainprobe -config deploy/rainprobe.example.json -timeout 90s
```

或读取受限权限密钥文件：

```bash
./bin/rainprobe -config deploy/rainprobe.example.json -key-file /path/to/key.txt -timeout 90s
```
