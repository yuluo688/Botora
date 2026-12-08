<p>
  <a href="#english">English</a> ·
  <a href="#简体中文">简体中文</a>
</p>

## English

# Botora Website & Documentation

This directory contains the standalone VitePress website and user documentation site for **Botora**. It does not participate in the main Go binary build (`internal/httpapi/ui/dist`). The site build renders `content/` and copies the repository's Linux installer and uninstaller to `/Botora/install.sh` and `/Botora/uninstall.sh` for GitHub Pages. Developer architecture guides live in [`docs/`](../docs/).

## Local Development

Run from the repository root (Node.js `24.15.0`+ recommended):

```sh
npm --prefix website ci
npm --prefix website run dev
```

Open `http://localhost:5174/Botora/`.

Build and preview production output (`website/.vitepress/dist/`):

```sh
npm --prefix website run build
npm --prefix website run preview
```

The interactive workspace preview on the homepage reuses the real Vue components and CSS tokens from `web/src/` via a mock in-memory transport (`.vitepress/theme/previewApi.ts`).

English is the default site language (`content/`), and Simplified Chinese lives under `content/zh-CN/`. When adding pages, keep relative paths identical in both languages and update `.vitepress/config.mts`.

## GitHub Pages

1. Ensure GitHub Pages is available for the repository.
2. In **Settings → Pages → Build and deployment → Source**, choose **GitHub Actions**.
3. In **Settings → Secrets and variables → Actions → Variables**, set `BOTORA_DOCS_PUBLISH` to `true`.
4. Run the **Botora documentation** workflow on `master` manually for the initial deployment (`https://yuluo688.github.io/Botora/`).

If binding a custom domain, update `base` in `.vitepress/config.mts` to `'/'`.

---

## 简体中文

# Botora 官网与文档站维护

本目录为独立的 VitePress 官网与用户文档站点，不参与 Botora 主程序构建。站点构建会渲染 `content/`，并将仓库中的 Linux 安装与卸载脚本分别复制到官网的 `/Botora/install.sh` 和 `/Botora/uninstall.sh`，供 GitHub Pages 发布。面向开发者的源码文档存放在 [`docs/`](../docs/)。

## 本地开发

在仓库根目录执行（推荐 Node.js `24.15.0`+）：

```sh
npm --prefix website ci
npm --prefix website run dev
```

浏览器访问 `http://localhost:5174/Botora/`。

构建与本地预览产物（输出至 `website/.vitepress/dist/`）：

```sh
npm --prefix website run build
npm --prefix website run preview
```

官网首页的交互式工作台预览直接复用 `web/src/` 组件与主题变量，并通过浏览器内存模拟接口（`.vitepress/theme/previewApi.ts`）运行。

站点默认语言为英文（`content/`），简体中文位于 `content/zh-CN/`。新增页面时请在两种语言目录保持一致路径，并同步更新 `.vitepress/config.mts` 导航与侧边栏。
