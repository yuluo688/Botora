export const homeCopy = {
  en: {
    eyebrow: 'Open source · Self-hosted · Go + SQLite + Vue 3',
    title: ['An AI workspace', 'you can take over'],
    intro: 'Run multiple isolated Bots with persistent Chromium profiles, delegate tasks across agents, and step into any live browser tab or host desktop whenever human judgment is needed.',
    start: 'Get started',
    seeWorkspace: 'Try live preview',
    preview: 'Botora workspace preview',
    previewCaption: 'Interactive preview · Sample data in browser',
    openPreview: 'Open separately',
    featuresTitle: 'Core capabilities',
    featuresLink: 'All features',
    features: [
      {
        title: 'Multi-Bot collaboration',
        detail: 'Separate histories, queues, files, and browser sessions per Bot—plus 2–64 Bot group chats and peer delegation.'
      },
      {
        title: 'Persistent browser takeover',
        detail: 'Keep cookies and logins across runs. Step into any active tab for 2FA or approvals, then hand control back to resume.'
      },
      {
        title: 'Controllable host & desktop',
        detail: 'Three-tier host_control permissions with human approval cards and WebRTC H.264 desktop streaming (JPEG fallback).'
      },
      {
        title: 'Multi-protocol models & OAuth',
        detail: 'OpenAI Responses & Chat Completions, Anthropic Messages, Google Gemini, and ChatGPT Plus/Pro OAuth with fallback models.'
      },
      {
        title: 'Single binary & remote access',
        detail: 'Pure-Go SQLite WAL with embedded Vue UI. Connect safely from mobile or desktop via Tailscale or an HTTPS reverse proxy.'
      },
      {
        title: 'Memory, routines & extensions',
        detail: 'Scoped long-term memory, automatic compaction, recurring schedules, MCP servers, event rules, and sandboxed Skills.'
      }
    ],
    installTitle: 'Deploy on your own machine',
    installNote: 'Build directly from source today on all platforms; release installers and packages appear on GitHub Releases when tags are published.',
    buildFromSource: 'Build from source',
    models: 'Supported model protocols & auth',
    modelItems: [
      'OpenAI Responses',
      'OpenAI Chat Completions',
      'Anthropic Messages',
      'Google Gemini',
      'ChatGPT OAuth (Plus / Pro)'
    ],
    platforms: {
      windows: 'Installer & portable ZIP (amd64 / arm64)',
      macos: 'Universal DMG · macOS 12+ (arm64 / amd64)',
      linux: 'systemd installer script via GitHub or jsDelivr (amd64 / arm64)'
    },
    docsTitle: 'Documentation',
    docsLinks: [
      { title: 'Installation Guide', detail: 'Windows, macOS, Linux systemd, and source builds', slug: 'installation.html' },
      { title: 'Models & Providers', detail: 'Protocols, ChatGPT OAuth, reasoning effort, and rainprobe', slug: 'models.html' },
      { title: 'Remote Access', detail: 'Tailscale client/tsnet, Caddy HTTPS, and TURN relay', slug: 'remote-access.html' },
      { title: 'Security & FAQ', detail: 'Auth, AES-GCM vault, taint tracking, and troubleshooting', slug: 'security.html' }
    ]
  },
  zh: {
    eyebrow: '开源 · 自托管 · Go + SQLite + Vue 3',
    title: ['可实时接管的', '多 Bot AI 工作台'],
    intro: '让多个拥有独立持久浏览器工作区的 Bot 分工协作，需要登录、二次验证或人工判断时随时接管浏览器标签页或宿主机桌面，完成后无缝交还继续执行。',
    start: '快速开始',
    seeWorkspace: '体验交互预览',
    preview: 'Botora 工作台预览',
    previewCaption: '交互演示 · 浏览器内示例数据',
    openPreview: '单独打开',
    featuresTitle: '核心能力',
    featuresLink: '全部功能',
    features: [
      {
        title: '多 Bot 协作与委派',
        detail: '每个 Bot 拥有独立对话、任务队列、文件目录与浏览器资料，支持 2–64 人群聊与跨 Bot 任务委派。'
      },
      {
        title: '持久浏览器实时接管',
        detail: '持久保留 Cookie 与登录态。需要时一键接管当前标签页处理验证或表单，完成后交还 Bot 继续。'
      },
      {
        title: '可控宿主机与桌面接管',
        detail: '三级 host_control 权限配人工确认卡片，支持 WebRTC H.264 低延迟桌面推流（自动降级 JPEG）。'
      },
      {
        title: '多协议模型与 ChatGPT OAuth',
        detail: '原生支持 OpenAI Responses / Chat Completions、Anthropic、Gemini 与 ChatGPT Plus/Pro OAuth 及备用模型。'
      },
      {
        title: '单文件部署与跨设备访问',
        detail: '纯 Go SQLite WAL 内嵌前端单文件运行，原生支持 Tailscale 与 HTTPS 反向代理，适配桌面与手机端。'
      },
      {
        title: '长期记忆、定时任务与扩展',
        detail: '分作用域长期记忆与自动摘要、多种定时周期、MCP 服务、事件规则引擎与沙盒校验 Skill。'
      }
    ],
    installTitle: '部署到你自己的设备',
    installNote: 'Windows、macOS 与 Linux 均可直接从源码构建运行；发布版本标签后安装包将同步上传至 GitHub Releases。',
    buildFromSource: '从源码构建',
    models: '支持的模型协议与认证方式',
    modelItems: [
      'OpenAI Responses',
      'OpenAI Chat Completions',
      'Anthropic Messages',
      'Google Gemini',
      'ChatGPT OAuth (Plus / Pro)'
    ],
    platforms: {
      windows: '安装程序与便携 ZIP（amd64 / arm64）',
      macos: '通用 DMG · macOS 12+（arm64 / amd64）',
      linux: 'systemd 安装脚本可从 GitHub 或 jsDelivr 下载（amd64 / arm64）'
    },
    docsTitle: '文档索引',
    docsLinks: [
      { title: '安装指南', detail: 'Windows、macOS、Linux systemd 与源码构建', slug: 'installation.html' },
      { title: '模型与提供商', detail: '四大协议、ChatGPT OAuth、推理深度与探针', slug: 'models.html' },
      { title: '远程访问', detail: 'Tailscale client/tsnet、Caddy HTTPS 与 TURN 中继', slug: 'remote-access.html' },
      { title: '安全配置与排查', detail: '认证隔离、AES-GCM 保险库、污点追踪与 FAQ', slug: 'security.html' }
    ]
  }
}
