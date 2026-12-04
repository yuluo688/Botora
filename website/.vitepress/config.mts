import { defineConfig } from 'vitepress'

export default defineConfig({
  title: 'Botora',
  description: '自托管的多 Bot AI 协作与自动化工作台',
  base: '/Botora/',
  srcDir: 'content',
  themeConfig: {
    logo: '/botora-logo.png',
    socialLinks: [
      { icon: 'github', link: 'https://github.com/yuluo688/Botora' }
    ],
    search: { provider: 'local' }
  },
  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN',
      themeConfig: {
        nav: [
          { text: '首页', link: '/' },
          { text: '快速开始', link: '/guide/getting-started' }
        ],
        sidebar: [
          {
            text: '使用指南',
            items: [
              { text: '快速开始', link: '/guide/getting-started' },
              { text: '核心功能', link: '/guide/features' }
            ]
          }
        ],
        outline: { label: '本页目录' },
        docFooter: { prev: '上一篇', next: '下一篇' },
        returnToTopLabel: '返回顶部',
        sidebarMenuLabel: '菜单',
        darkModeSwitchLabel: '外观',
        langMenuLabel: '语言',
        footer: { message: 'Botora · 自托管 AI 工作台' }
      }
    },
    en: {
      label: 'English',
      lang: 'en-US',
      description: 'A self-hosted multi-agent AI automation workspace',
      themeConfig: {
        nav: [
          { text: 'Home', link: '/en/' },
          { text: 'Get started', link: '/en/guide/getting-started' }
        ],
        sidebar: [
          {
            text: 'Guide',
            items: [
              { text: 'Getting started', link: '/en/guide/getting-started' },
              { text: 'Features', link: '/en/guide/features' }
            ]
          }
        ],
        footer: { message: 'Botora · Self-hosted AI workspace' }
      }
    }
  }
})
