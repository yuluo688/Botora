<p>
  <a href="#english">English</a> ·
  <a href="#简体中文">简体中文</a>
</p>

## English

### Reporting a Vulnerability

Please report security vulnerabilities privately via [GitHub Private Vulnerability Reporting](https://github.com/yuluo688/Botora/security/advisories/new).

Include as much of the following information as possible to help us reproduce and assess the issue:

- Affected version or commit (`botora version` or Git SHA)
- Operating system and deployment mode (installer, systemd service, standalone binary, reverse proxy / Tailscale)
- Clear reproduction steps or sanitized proof of concept
- Potential security impact

> **Important:** Before sending logs, screenshots, or configs, redact all passwords, session cookies, API keys, setup tokens, `.application-key` files, and private conversation content.

If private vulnerability reporting is unavailable, contact the maintainer privately through the contact information listed on the [maintainer's GitHub profile](https://github.com/yuluo688). Please reserve public GitHub Issues for non-security bugs and feature requests.

For an overview of Botora's security architecture, authentication controls, local encryption, and taint tracking, see [docs/security.md](docs/security.md).

---

## 简体中文

### 报告安全漏洞

请通过 [GitHub 私密漏洞报告](https://github.com/yuluo688/Botora/security/advisories/new) 提交安全问题。

在报告中请尽可能提供以下信息，以便快速定位与评估：

- 受影响的版本号或 Commit（可运行 `botora version` 获取）
- 操作系统与部署方式（安装包、systemd 服务、独立二进制、反向代理 / Tailscale）
- 清晰的复现步骤或脱敏验证信息
- 潜在安全影响范围

> **注意：** 发送日志、截图或配置文件前，请务必删除密码、会话 Cookie、API Key、初始化码、`.application-key` 文件及真实对话内容。

如果仓库的私密漏洞报告入口暂不可用，请通过[维护者的 GitHub 主页](https://github.com/yuluo688)所列联系方式私下联系。常规功能问题和普通 Bug 请提交公开 Issue。

关于 Botora 的安全模型、鉴权机制、本地加密与污点追踪说明，请参阅 [docs/security.zh-CN.md](docs/security.zh-CN.md)。
