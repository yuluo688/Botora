import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitepress'

const base = '/Botora/'
const repository = 'https://github.com/yuluo688/Botora'
const license = repository + '/blob/master/LICENSE'
const productApi = fileURLToPath(new URL('../../web/src/api/', import.meta.url)).replaceAll('\\', '/')
const previewApi = fileURLToPath(new URL('./theme/previewApi.ts', import.meta.url)).replaceAll('\\', '/')

export default defineConfig({
  title: 'Botora',
  description: '自托管的多 Bot AI 协作与自动化工作台',
  base,
  srcDir: 'content',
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
    ['link', { rel: 'icon', type: 'image/png', href: base + 'botora-logo.png' }]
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
          root: {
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
      label: '简体中文',
      lang: 'zh-CN',
      themeConfig: {
        nav: [
          { text: '功能', link: '/guide/features' },
          { text: '使用指南', link: '/guide/workbench' },
          { text: '快速开始', link: '/guide/getting-started' }
        ],
        sidebar: [
          {
            text: '使用指南',
            items: [
              { text: '快速开始', link: '/guide/getting-started' },
              { text: '核心功能', link: '/guide/features' },
              { text: '工作台使用', link: '/guide/workbench' },
              { text: '部署与维护', link: '/guide/deployment' }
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
    },
    en: {
      label: 'English',
      lang: 'en-US',
      description: 'A self-hosted multi-agent AI automation workspace',
      themeConfig: {
        nav: [
          { text: 'Features', link: '/en/guide/features' },
          { text: 'Guide', link: '/en/guide/workbench' },
          { text: 'Get started', link: '/en/guide/getting-started' }
        ],
        sidebar: [
          {
            text: 'Guide',
            items: [
              { text: 'Getting started', link: '/en/guide/getting-started' },
              { text: 'Features', link: '/en/guide/features' },
              { text: 'Using the workspace', link: '/en/guide/workbench' },
              { text: 'Deployment and maintenance', link: '/en/guide/deployment' }
            ]
          }
        ],
        footer: { message: 'Released under the <a href="' + license + '">MIT License</a>' }
      }
    }
  }
})
