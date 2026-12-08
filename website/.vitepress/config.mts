import { copyFile } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitepress'

const base = '/Botora/'
const localeStorageKey = 'botora.website.locale'
const autoLocaleScript = `(() => {
  try {
    const base = ${JSON.stringify(base)}
    const path = location.pathname
    if (path !== base && path !== base.slice(0, -1) && path !== base + 'index.html') return
    const saved = localStorage.getItem(${JSON.stringify(localeStorageKey)})
    if (saved === 'en') return
    const langs = Array.isArray(navigator.languages) ? navigator.languages : []
    const raw = langs.find((item) => typeof item === 'string' && item.trim()) || navigator.language || ''
    const primary = raw.trim().toLowerCase().replace(/_/g, '-')
    if (saved === 'zh-CN' || primary === 'zh' || primary.startsWith('zh-')) {
      location.replace(base + 'zh-CN/' + location.search + location.hash)
    }
  } catch {}
})()`
const repository = 'https://github.com/yuluo688/Botora'
const license = repository + '/blob/master/LICENSE'
const productApi = fileURLToPath(new URL('../../web/src/api/', import.meta.url)).replaceAll('\\', '/')
const previewApi = fileURLToPath(new URL('./theme/previewApi.ts', import.meta.url)).replaceAll('\\', '/')

export default defineConfig({
  title: 'Botora',
  description: 'Self-hosted multi-Bot AI workspace with persistent browser sessions and live human takeover.',
  base,
  srcDir: 'content',
  async buildEnd({ outDir }) {
    await Promise.all([
      copyFile(new URL('../../install.sh', import.meta.url), join(outDir, 'install.sh')),
      copyFile(new URL('../../uninstall.sh', import.meta.url), join(outDir, 'uninstall.sh'))
    ])
  },
  vite: {
    plugins: [{
      name: 'botora-website-preview-api',
      enforce: 'pre',
      transform(code, id) {
        if (id.startsWith(productApi) && code.includes('fetch(')) {
          return 'import { fetchPreview as fetch } from ' + JSON.stringify(previewApi) + '\n' + code
        }
      }
    }],
    resolve: {
      alias: { '@': fileURLToPath(new URL('../../web/src', import.meta.url)) },
      dedupe: ['vue']
    },
    server: { fs: { allow: [fileURLToPath(new URL('../../', import.meta.url))] } }
  },
  head: [
    ['link', { rel: 'icon', type: 'image/png', href: base + 'botora-logo.png' }],
    ['script', {}, autoLocaleScript]
  ],
  themeConfig: {
    logo: '/botora-logo.png',
    socialLinks: [
      { icon: 'github', link: repository }
    ],
    search: {
      provider: 'local',
      options: {
        locales: {
          'zh-CN': {
            translations: {
              button: { buttonText: '搜索文档', buttonAriaLabel: '搜索文档' },
              modal: {
                displayDetails: '显示详细结果',
                resetButtonTitle: '清除搜索',
                backButtonTitle: '关闭搜索',
                noResultsText: '未找到结果',
                footer: {
                  selectText: '选择',
                  selectKeyAriaLabel: '回车键',
                  navigateText: '切换',
                  navigateUpKeyAriaLabel: '向上箭头键',
                  navigateDownKeyAriaLabel: '向下箭头键',
                  closeText: '关闭',
                  closeKeyAriaLabel: 'Esc 键'
                }
              }
            }
          }
        }
      }
    }
  },
  locales: {
    root: {
      label: 'English',
      lang: 'en-US',
      themeConfig: {
        nav: [
          { text: 'Quick Start', link: '/guide/getting-started' },
          {
            text: 'User Guide',
            items: [
              { text: 'Core Features', link: '/guide/features' },
              { text: 'Workspace Guide', link: '/guide/workbench' },
              { text: 'Models & Providers', link: '/guide/models' },
              { text: 'Browser & Host Control', link: '/guide/host-control' }
            ]
          },
          {
            text: 'Deployment',
            items: [
              { text: 'Installation Guide', link: '/guide/installation' },
              { text: 'Configuration & CLI', link: '/guide/configuration' },
              { text: 'Remote Access', link: '/guide/remote-access' },
              { text: 'Security', link: '/guide/security' },
              { text: 'Backup & Maintenance', link: '/guide/deployment' }
            ]
          },
          { text: 'FAQ', link: '/guide/faq' }
        ],
        sidebar: [
          {
            text: 'Introduction',
            items: [
              { text: 'Getting Started', link: '/guide/getting-started' },
              { text: 'Core Features', link: '/guide/features' }
            ]
          },
          {
            text: 'Installation & Models',
            items: [
              { text: 'Installation Guide', link: '/guide/installation' },
              { text: 'Models & Providers', link: '/guide/models' }
            ]
          },
          {
            text: 'Using Botora',
            items: [
              { text: 'Workspace Guide', link: '/guide/workbench' },
              { text: 'Browser & Host Control', link: '/guide/host-control' }
            ]
          },
          {
            text: 'Operations & Security',
            items: [
              { text: 'Configuration & CLI', link: '/guide/configuration' },
              { text: 'Remote Access', link: '/guide/remote-access' },
              { text: 'Security Configuration', link: '/guide/security' },
              { text: 'Backup & Maintenance', link: '/guide/deployment' }
            ]
          },
          {
            text: 'Help',
            items: [
              { text: 'FAQ & Troubleshooting', link: '/guide/faq' }
            ]
          }
        ],
        footer: { message: 'Released under the <a href="' + license + '">MIT License</a>' }
      }
    },
    'zh-CN': {
      label: '简体中文',
      lang: 'zh-CN',
      description: '自托管的多 Bot AI 工作台：支持多智能体协作、持久浏览器工作区与实时人工接管。',
      themeConfig: {
        nav: [
          { text: '快速开始', link: '/zh-CN/guide/getting-started' },
          {
            text: '使用指南',
            items: [
              { text: '核心功能', link: '/zh-CN/guide/features' },
              { text: '工作台使用', link: '/zh-CN/guide/workbench' },
              { text: '模型配置', link: '/zh-CN/guide/models' },
              { text: '浏览器与宿主机控制', link: '/zh-CN/guide/host-control' }
            ]
          },
          {
            text: '部署运维',
            items: [
              { text: '安装指南', link: '/zh-CN/guide/installation' },
              { text: '配置与 CLI', link: '/zh-CN/guide/configuration' },
              { text: '远程访问', link: '/zh-CN/guide/remote-access' },
              { text: '安全配置', link: '/zh-CN/guide/security' },
              { text: '备份与维护', link: '/zh-CN/guide/deployment' }
            ]
          },
          { text: '常见问题', link: '/zh-CN/guide/faq' }
        ],
        sidebar: [
          {
            text: '入门介绍',
            items: [
              { text: '快速开始', link: '/zh-CN/guide/getting-started' },
              { text: '核心功能', link: '/zh-CN/guide/features' }
            ]
          },
          {
            text: '安装与模型',
            items: [
              { text: '安装指南', link: '/zh-CN/guide/installation' },
              { text: '模型与提供商', link: '/zh-CN/guide/models' }
            ]
          },
          {
            text: '工作台使用',
            items: [
              { text: '工作台指南', link: '/zh-CN/guide/workbench' },
              { text: '浏览器与宿主机控制', link: '/zh-CN/guide/host-control' }
            ]
          },
          {
            text: '配置、安全与运维',
            items: [
              { text: '配置与 CLI 参考', link: '/zh-CN/guide/configuration' },
              { text: '远程访问指南', link: '/zh-CN/guide/remote-access' },
              { text: '安全配置', link: '/zh-CN/guide/security' },
              { text: '备份与维护', link: '/zh-CN/guide/deployment' }
            ]
          },
          {
            text: '帮助与排查',
            items: [
              { text: '常见问题与排查', link: '/zh-CN/guide/faq' }
            ]
          }
        ],
        outline: { label: '本页目录' },
        docFooter: { prev: '上一篇', next: '下一篇' },
        returnToTopLabel: '返回顶部',
        sidebarMenuLabel: '菜单',
        darkModeSwitchLabel: '外观',
        langMenuLabel: '语言',
        skipToContentLabel: '跳到正文',
        footer: { message: '项目采用 <a href="' + license + '">MIT 许可证</a>' }
      }
    }
  }
})
