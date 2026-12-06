# 参与 Botora 开发

从 [中文 README 的源码开发说明](README.zh-CN.md#方式一从源码运行开发环境) 或 [English README](README.md#option-1-run-from-source-dev-mode) 开始。使用 `deploy/botora.source-dev.example.json` 启动后端，并从 `http://localhost:5173` 访问 Vite 开发面板。仓库结构、数据库基线和平台构建约定见 [AGENTS.md](AGENTS.md)。

- 提交 PR 时说明要解决的问题、受影响平台和实际运行过的验证。
- 前端变更可在 `web/` 运行 `npm ci` 与 `npm run check`。后端变更运行 `go test ./...` 和 `go vet ./...`。在仓库根目录运行 `make test-e2e` 可以执行需要 Chromium 的回归用例。
- 使用测试夹具复现问题，提交前检查差异中是否包含本地数据目录、截图、凭据或生成产物。

项目源码采用 [MIT 许可证](LICENSE)。引入外部材料时请注明来源及适用许可。安全问题请按 [安全报告说明](SECURITY.md) 私下报告。
