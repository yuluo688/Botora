<p>
  <a href="#english">English</a> ·
  <a href="#简体中文">简体中文</a>
</p>

## English

Thank you for contributing to **Botora**.

### Development Setup

Start from the source-dev guide in [README.md](README.md#option-1-run-from-source-dev-mode) or the [Installation Guide](docs/installation.md#build-from-source). Use `deploy/botora.source-dev.example.json` for the Go backend and access the Vite development server at `http://localhost:5173`.

- **Architecture & Package Map**: [docs/CODE_GUIDE.md](docs/CODE_GUIDE.md)
- **Engineering Rules & Contracts**: [AGENTS.md](AGENTS.md)

### Before Submitting a Pull Request

1. Keep changes focused on the task. Avoid unrelated refactors or edits to `deploy/*.example*` templates unless required.
2. Ensure backend and frontend contracts remain aligned (e.g., `BotAppearance` validation in `internal/store/bot_ui.go` and `web/src/constants/appearance.ts`, SQLite schema `v2`, and TypeScript types in `web/src/types/`).
3. Run the relevant checks locally before opening a PR:
   - **Frontend (`web/`)**: `npm --prefix web ci` and `npm --prefix web run check` (`vue-tsc --noEmit`, `vitest run`, `vite build` updating `internal/httpapi/ui/dist`)
   - **Go backend**: `go test ./...` and `go vet ./...`
   - **Browser E2E** (when touching browser/UI flows, requires Chromium): `make test-e2e`
   - **Website (`website/`)** (when touching `website/` or `web/src/`): `npm --prefix website run build`
4. Inspect `git diff` to confirm no local data (`data/`), binaries (`bin/`), `.env`, `.application-key`, screenshots, or credentials are staged.
5. In your PR description, clearly state the problem solved, affected platforms (`Windows` / `macOS` / `Linux`), and the exact checks you ran.

### Licensing & Security

- All code contributions are licensed under the [MIT License](LICENSE). When introducing third-party assets or libraries, document their source and compatible license.
- Please report security issues privately according to [SECURITY.md](SECURITY.md) rather than opening a public issue.
- Participation is governed by our [Code of Conduct](CODE_OF_CONDUCT.md).

---

## 简体中文

感谢参与 **Botora** 开源项目贡献！

### 开发环境准备

请参考 [中文 README](README.zh-CN.md#方式一从源码运行开发环境) 或[安装指南](docs/installation.zh-CN.md#从源码构建)启动本地源码环境：使用 `deploy/botora.source-dev.example.json` 启动 Go 后端，并通过 `http://localhost:5173` 访问 Vite 开发面板。

- **源码架构与模块索引**：[docs/CODE_GUIDE.zh-CN.md](docs/CODE_GUIDE.zh-CN.md)
- **工程约定与前后端契约**：[AGENTS.md](AGENTS.md)

### 提交 Pull Request 前检查

1. 保持改动聚焦，避免顺带修改无关模块或无故改动 `deploy/*.example*` 模板。
2. 确保前后端契约一致（如 `internal/store/bot_ui.go` 与 `web/src/constants/appearance.ts` 中的外观校验白名单、SQLite `v2` 基线及 `web/src/types/` 类型定义）。
3. 提交前在本地执行与改动范围对应的验证：
   - **前端（`web/`）**：`npm --prefix web ci` 与 `npm --prefix web run check`（包含 `vue-tsc`、`vitest` 与更新 `internal/httpapi/ui/dist` 的 `vite build`）
   - **Go 后端**：`go test ./...` 与 `go vet ./...`
   - **浏览器 E2E**（涉及浏览器与界面回归，需 Chromium）：`make test-e2e`
   - **官网文档站（`website/`）**（修改 `website/` 或 `web/src/` 时）：`npm --prefix website run build`
4. 提交前检查 `git diff`，确认未包含 `data/`、`bin/`、`.env`、`.application-key`、临时截图或真实凭据。
5. 在 PR 描述中清楚说明解决的问题、受影响平台（`Windows` / `macOS` / `Linux`）及实际运行过的验证命令。

### 许可证与安全

- 本项目采用 [MIT 许可证](LICENSE)。引入第三方组件或素材时请注明来源及兼容许可。
- 安全漏洞请通过 [SECURITY.md](SECURITY.md) 私下报告，切勿公开提交 Issue。
- 社区交流与协作请遵守[行为准则](CODE_OF_CONDUCT.md)。
