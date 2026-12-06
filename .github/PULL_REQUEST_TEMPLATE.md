## 变更说明

<!-- 简述本次 PR 解决的问题或新增的能力 -->

## 受影响的范围与平台

- [ ] Go 后端 (`cmd/` / `internal/`)
- [ ] Web 前端 (`web/`)
- [ ] 官网与文档 (`website/` / `docs/` / `README*`)
- [ ] 部署与打包脚本 (`deploy/`)
- 适用平台：Windows / macOS / Linux（请填写实际涉及的平台）

## 验证情况

请在本地执行对应检查并勾选实际通过的验证：

- [ ] `go test ./...`
- [ ] `go vet ./...`
- [ ] `npm --prefix web run check`（`vue-tsc` + `vitest` + `vite build`）
- [ ] `npm --prefix website run build`（如修改了 `website/` 或 `web/src/`）
- [ ] 如涉及本地测试与截图，确认提交中未包含 `data/`、`bin/`、`.env`、`.application-key` 或凭据文件
