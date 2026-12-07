# Eino Anthropic adapter

This directory contains the production sources and Apache 2.0 license of `github.com/cloudwego/eino-ext/components/model/claude` v0.1.26. The marked patch in `claude.go` keeps the stream goroutine from writing to the error result of the enclosing `Stream` method. Remove the local module replacement once an upstream release includes the fix and `TestSDKProvidersStreamRealDeltas` passes with the race detector. [Upstream source](https://github.com/cloudwego/eino-ext/tree/components/model/claude/v0.1.26/components/model/claude)

## 简体中文

此目录保留 Eino Anthropic 适配器 v0.1.26 的运行时源码及 Apache 2.0 许可证。`claude.go` 中标注的补丁使流式协程使用独立的错误变量。上游发布修复后，用 Race Detector 通过 `TestSDKProvidersStreamRealDeltas`，即可移除本地模块替换。
