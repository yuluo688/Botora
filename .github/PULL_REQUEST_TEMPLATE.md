## Description / 变更说明

<!-- Briefly describe the problem solved or capability added. / 简述本次 PR 解决的问题或新增的能力 -->

## Scope & Platforms / 受影响的范围与平台

- [ ] Go backend / Go 后端 (`cmd/` / `internal/`)
- [ ] Web frontend / Web 前端 (`web/`)
- [ ] Docs & website / 官网与文档 (`website/` / `docs/` / `README*`)
- [ ] Packaging & deploy scripts / 部署与打包脚本 (`deploy/`)
- Affected platforms / 适用平台: `Windows` / `macOS` / `Linux`

## Verification / 验证情况

Run the applicable checks locally and mark what actually passed / 请在本地执行对应检查并勾选实际通过的验证：

- [ ] `go test ./...`
- [ ] `go vet ./...`
- [ ] `npm --prefix web run check` (`vue-tsc` + `vitest` + `vite build`)
- [ ] `npm --prefix website run build` (when modifying `website/` or `web/src/`)
- [ ] Confirmed no `data/`, `bin/`, `.env`, `.application-key`, or credentials are included in the diff
