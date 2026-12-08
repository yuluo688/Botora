# 模型与提供商

Botora 原生支持四大模型接口协议与 ChatGPT Plus / Pro OAuth 授权。所有 API 密钥与 OAuth 令牌均经 `<data_dir>/.application-key` 以 AES-GCM 加密保存。

## 支持的模型协议

在「**应用设置 → 模型配置 → 添加提供商**」中配置服务商：

| 协议 | `protocol` 值 | 接口地址格式 |
| --- | --- | --- |
| **OpenAI Responses**（默认） | `responses` | 以 `/v1` 结尾的基础地址或完整 `/responses` 地址 |
| **OpenAI Chat Completions** | `chat_completions` | 以 `/v1` 结尾的基础地址或完整 `/chat/completions` 地址 |
| **Anthropic Messages** | `anthropic` | 基础地址或 `/v1/messages` 接口地址 |
| **Google Gemini** | `gemini` | Gemini API 基础地址（如 `.../v1beta`） |

> **严格协议匹配：** Botora 严格按所选协议构造原生请求，不猜测私有参数，也不会跨协议静默重试。

### 模型探测、上下文、推理深度与备用模型

- **测试并拉取模型**：检测上游连通性与延迟，导入可用模型列表，并支持手动添加自定义模型 ID。
- **上下文长度（`context_tokens`）**：留空采用模型默认窗口，或按模型实际上限填写以准确触发上下文压缩。
- **推理深度（`reasoning_effort`）**：支持 `none`、`minimal`、`low`、`medium`、`high`、`xhigh` 与 `max`（可在模型中预设，也可在对话顶部随时覆盖）。
- **加密推理（`include_encrypted_reasoning`）**：仅支持 `responses` 协议。
- **独立绑定与备用模型**：每个 Bot 可跟随全局默认或指定专属模型，并可设置全局**备用模型**实现故障降级重试。
- **Token 用量**：在「**应用设置 → 系统管理**」控制开关后，可在侧栏「**Token 用量**」按模型、任务或时间范围查看统计。

---

## ChatGPT OAuth（Plus / Pro）{#chatgpt-oauth}

Botora 实现官方 PKCE 回调授权流程，支持令牌自动保活、JWKS 校验、多账号切换以及 `GET /v1/models` 模型同步。

### 网页端授权（本机或远程）

1. 在本机（`http://127.0.0.1:8787` 或 `http://localhost:5173`）或远程浏览器打开面板。
2. 进入「**应用设置 → 模型配置 → 添加提供商**」。
3. 选择 **ChatGPT 登录** 发起授权；远程访问时将浏览器跳转后的 `http://127.0.0.1:.../auth/callback?...` 回调链接粘贴回面板（或配合 SSH 转发 `1455` 端口自动完成），然后勾选可用模型。

### 无头服务器通过 CLI 与 SSH 隧道授权

在无桌面浏览器的服务器上使用 `botora chatgpt-oauth`：

1. 在本地电脑转发 `1455` 回调端口：

   ```bash
   ssh -N -L 1455:127.0.0.1:1455 deploy@server.example.com
   ```

2. 在服务器执行登录（使用自定义配置时加 `-config`）：

   ```bash
   botora chatgpt-oauth login -config /path/to/config.json -label "工作账号"
   ```

3. 在本地浏览器打开终端输出的授权 URL 完成登录，回调将经 SSH 隧道送达服务器。

常用 `botora chatgpt-oauth` 子命令：

- `host-id`：输出或初始化本机 `ext_agent_host_id`。
- `accounts`：以 JSON 列出已关联账号。
- `login [-account <id> -reauth] [-label <name>]`：登录新账号或重新授权。
- `logout -account <id>`：远端撤销并清除本地凭据。
- `export -account <id> -out <file>`：导出加密凭据包（`0600`）用于跨机迁移。
- `import -in <file> [-adopt-host-id]`：在另一台实例导入凭据包。

---

## 模型探针工具（`rainprobe`）{#rainprobe}

使用 `rainprobe`（`cmd/rainprobe`）针对 OpenAI Responses 兼容接口执行两轮合成工具调用测试：

```bash
RAINCPA_API_KEY=sk-... ./bin/rainprobe -config deploy/rainprobe.example.json -timeout 90s
```

或通过受限权限密钥文件传入 Key：

```bash
./bin/rainprobe -config deploy/rainprobe.example.json -key-file /path/to/key.txt -timeout 90s
```
