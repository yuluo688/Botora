# Botora 官网维护

本目录是独立的 VitePress 站点，不参与 Botora 主程序的构建。仅 `content/` 会发布至官网，[docs/](../docs/) 目录存放面向开发者的源码架构文档。

## 本地开发

在仓库根目录执行（Node.js 24.15.0+）：

```sh
npm --prefix website ci
npm --prefix website run dev
```

访问 http://localhost:5174/Botora/ 。

```sh
npm --prefix website run build
npm --prefix website run preview
```

站点构建产物：`website/.vitepress/dist/`。

首页工作台预览复用 `web/src/` 的前端组件和主题变量，通过独立的示例接口在浏览器内运行，支持切换 Bot、试发消息和查看示例文件。

中英文 Markdown 位于 `content/` 和 `content/en/`；新增页面时在 `.vitepress/config.mts` 更新导航与侧边栏。Logo 位于 `content/public/`。网站内容应按公开资料标准审核，不得加入内部报告、凭据或未获授权公开的信息。

## GitHub Pages

1. 确认仓库可使用 Pages（私有仓库需要支持该功能的 GitHub 套餐），并确认准备公开网站内容。
2. 在 Settings → Pages → Build and deployment → Source 选择 GitHub Actions。
3. 在 Settings → Secrets and variables → Actions → Variables 创建仓库变量 `BOTORA_DOCS_PUBLISH`，值为 `true`。
4. 在 Actions 页面选择 Botora documentation，使用 master 分支手动运行首次部署。

之后 master 分支下官网、`web/src/` 或文档工作流的变更会自动触发构建和部署。默认网址为 https://yuluo688.github.io/Botora/ 。关闭发布时将变量设为 `false`；若需撤下已发布网站，请在 Pages 设置中取消发布。

如绑定自定义域名，请同步将 VitePress 的 `base` 调整为 `/`。
