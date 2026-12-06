# 核心功能

## 多 Bot 协作

为不同任务创建独立的 Bot。每个 Bot 具有独立的对话历史、工作区和任务队列，并支持群聊、跨 Bot 咨询与任务委派。

## 模型配置

支持 OpenAI Responses、OpenAI Chat Completions、Anthropic Messages 和 Google Gemini 协议。可以为不同 Bot 选择模型，并查看 Token 用量。

## 浏览器与电脑接管

Bot 可操作持久化 Chromium 浏览器，用户可接管当前页面。宿主机操作支持独立权限配置，标准控制模式提供人工确认。桌面接管需要对应操作系统的图形会话与权限。

## 定时任务与扩展

支持一次性、固定间隔、每日和每周任务。通过 MCP 和 Skill 扩展 Bot 的工具与工作流程。

## 本地工作区与数据

Botora 在自托管设备运行，使用本地 SQLite 存储。每个 Bot 维护独立工作区。请定期备份数据，并使用 HTTPS 反向代理配置远程访问，不要直接暴露未受保护的服务。

查看[工作台使用](./workbench)中的操作步骤，或阅读[部署与维护](./deployment)了解远程访问和备份。
