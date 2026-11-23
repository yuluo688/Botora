# GitHub 源码对照：OpenBot 工作区与会话连续性

主要参照是 [OpenBot 官方仓库 `nightly-labs/openbot`](https://github.com/nightly-labs/openbot/tree/336e80cff4ee8c140d7570e468fe0346e32be38a)，即 `openbot.run` 的桌面工作区。Grok Bot 继续作为接管与交还的产品参照。这里只借鉴设计，不移植 TypeScript 代码；所读版本的 [LICENSE](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/LICENSE) 是 PolyForm Noncommercial 1.0.0。

## OpenBot 怎么做，BotHub 借什么

| 用户体验 | OpenBot 源码 | BotHub 的做法与差距 |
| --- | --- | --- |
| 原来的 Bot，原来的对话；换模型也能接着问 | [`ThreadLifecycle`](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/backend/agent/thread-lifecycle.ts#L393-L438) 分开应用内的 `publicThreadId` 与服务商会话 ID；可恢复时续用会话，配置不兼容或会话确实丢失时才替换。[新会话挂接](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/backend/agent/thread-lifecycle.ts#L685-L705) 从同一线程生成交接资料。 | 保留 SQLite 作为对话主记录。现有 Responses 适配器是 `store:false` 的无状态请求，按历史重建输入即可，不引入云端会话依赖，也不换 Eino。重新带入核对结果不等于重放旧工具。 |
| 同一对话太长仍有旧资料可查 | [交接设计](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/docs/architecture/providers.md#L132-L148) 在替换会话时给近期原文、较早摘录和工作步骤各分配空间；明确说明摘录不是语义摘要，缺的原文可以在同一对话搜索或翻阅。 | 同样让近期原文、较早资料和任务回执各有位置。BotHub 的无状态模型接口超预算时由同一模型整理旧段，并把摘要另存 SQLite；短对话不多跑一次模型，原文一直可查。 |
| 聊天是交办入口，右栏是当前工作的地方 | [右栏设计](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/docs/architecture/side-panel.md#L1-L22) 把右栏作为对话旁的独立面板；[`startProviderThread`](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/backend/agent/thread-lifecycle.ts#L607-L625) 用 Agent 的工作区作为运行目录。 | 延续现有三栏和接管流程，不把工作区另做一个派单入口。轻量档当前保存的是受限的公开页面检查点，不是常驻桌面；重新打开时要重新核对。 |
| 文件回到原对话，而不是只说文件在哪 | [截图保存](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/backend/agent/browser-screenshot-file.ts#L11-L32) 把真实工具截图写入工作区；[附件交付](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/backend/agent/attachment-gateway.ts#L183-L244) 把文件和所属 Agent、对话、执行轮次关联后持久化。 | 模型选择截图工具，BotHub 将核对过的公开页 JPEG 按任务原子归档到原对话。轻量档不开放通用文件权限，也不导出登录或授权画面。 |
| 人只登录，交还后接着办原任务 | [Browser sessions、Tab lifetime、Secure browser authentication](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/docs/architecture/browser.md) 说明：人工和 Agent 可在同一浏览器资料分区，接管期间宿主阻止 Agent 触碰该标签，秘密走独立通道；[资料切换工具](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/backend/agent/browser-profile-tool.ts) 要求管理员审批，[资料表](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/backend/browser-profiles/browser-profile-store.ts) 用稳定 ID 和可改名标签管理命名资料。 | 借鉴「原任务暂停、人在网页登录、授权后继续」及动态页面就绪后再观察；不共享资料分区，不导入 OpenBot 的 Cookie 或 Vault，不复制指纹或验证码策略。交还销毁人工 Chromium，同一任务最多读取一个已选目标及配置的只读数据，再回原对话给摘录和原链接。 |

本机另用空白资料启动了 OpenBot 0.73.0，实测能选择简体中文，随后停在邮箱一次性验证码登录页；没有发送验证码，没有使用现有账号或对话。这张表里的工作区功能仍来自固定版本源码，不是两套产品用同一模型跑完同题后的排名。

### 这次验到哪一步

[工作区连续性回归](../../tests/e2e/workspace_continuity_e2e_test.go) 用隔离 HTTPS 页面、真实 Chromium、两个本地模拟 Responses 端点，经产品 API、队列及 Eino 运行。首轮保存原链接和摘录；在应用设置换模型端点后追问，再关停服务并重新打开 SQLite 后追问。确认对话 ID、原交付和已保存页面不变，后续请求收到原文与回执，不重放旧工具、不重新访问网页。它验证的是产品链路，**不是真模型或真实站点验收**。

安装支持沙箱的 Chromium 后，设置 `BOTHUB_E2E=1`，运行 `go test ./tests/e2e -run '^TestWorkspaceDeliveryContinuesAcrossModelSwitchAndRestart$' -v -count=1`。测试使用临时数据目录，不连接现用实例。

回归还在同一 Bot 中发送「把刚才那页截给我」，验证重新核对后的真实 JPEG 回到原对话并标明来源；未登录下载和跨 Bot 路径被拒绝，重启后仍得到同一份图片。在 390 px 的 Vue 界面打开附件；原网址随后返回跳转或访客验证时，不交付新图。另一个本机 HTTPS/WSS 回归验证接管前的未提交截图不能在交还后落盘。

另用独立 BotHub 实例操作实际页面：知乎发现页一次导航失败、后续成功打开并滚动；指定原问题返回 HTTP 403，没有正文或登录续跑回执。Bilibili 官网的搜索及打开、以及中国日报两页切换、接管、交还和重启恢复已用真网页检查，模型工具选择仍由模拟 Responses 驱动。打开网页和正文摘录在界面分别标示；模型回复本身不能确认一次网页操作成功。未替换运行中的 `8792`。

## 其他项目：仅用来补充上下文实现

| 项目 | 源码里的做法 | BotHub 借鉴什么 |
| --- | --- | --- |
| Open WebUI | [`load_messages_from_db`](https://github.com/open-webui/open-webui/blob/916c03829dac8d4707154c80f35c34ca2ae47bb0/backend/open_webui/utils/middleware.py#L1875-L1899) 按对话和当前消息重建历史；启用[上下文压缩](https://github.com/open-webui/open-webui/blob/6695423f2cc7aaba32786297c1f1daf0594eaa4b/backend/open_webui/utils/context_compaction.py#L64-L126) 后，未到阈值不压缩；超阈值时按边界保存摘要检查点，没有把原历史替换成摘要。 | 由服务端按对话加载历史，不靠前端附带旧消息，也不让模型先猜关键词才知道旧决定。 |
| OpenClaw | [执行循环](https://github.com/openclaw/openclaw/blob/main/docs/concepts/agent-loop.md#run-sequence) 按会话串行，一次执行仍有自己的 `runId`；[请求预算](https://github.com/openclaw/openclaw/blob/777fc99a8993b55fab66e3cb17faf4ef520cd40f/src/agents/sessions/compaction/request-budget.ts#L222-L252) 给系统指令、工具、当前输入和保留空间单独计量；[压缩设计](https://github.com/openclaw/openclaw/blob/adda3db1522cc2b7c1952c503c09b24c67f5edbe/docs/concepts/compaction.md) 保留原始历史、近期原话和工具调用/结果配对。 | 对话 ID 和任务 ID 各管一件事。固定字节数可以作为资源保护，但不能冒充当前模型的上下文窗口。压缩不能变成重做已执行的动作。 |
| Eino（BotHub 当前依赖 `v0.9.23`） | [`Runner.Run`](https://github.com/cloudwego/eino/blob/v0.9.23/adk/runner.go#L102-L126) 接收应用传入的消息；`Resume` 恢复一次中断执行。[摘要中间件](https://github.com/cloudwego/eino/blob/v0.9.23/adk/middlewares/summarization/summarization.go#L335-L357) 改的是这次模型调用的消息状态。默认 [`Finalize`](https://github.com/cloudwego/eino/blob/v0.9.23/adk/middlewares/summarization/finalizer_builder.go#L31-L51) 生成新的消息列表，并不是持久对话存储。 | 继续让 Eino 管模型和工具循环；SQLite 仍拥有对话与检查点。不能期待重用一个 Runner 就有跨任务记忆，也不应直接套默认摘要，让它替换本轮原话或近期答复。 |
| browser-use | [`run`](https://github.com/browser-use/browser-use/blob/6c6372576c6746cc5d54031184bc30497bf87abe/browser_use/agent/loop.py#L1276-L1336) 把 `message_history` 传给模型继续对话，本次步骤和超时单独计算，结果分开返回回答、状态与错误。 | 借鉴模型根据工具返回的观察继续问答、执行状态另记；不搬 Python 执行器，不照搬其浏览权限或把整段浏览记录保存为模型历史。 |

## BotHub 现状与缺口

- 2026-11-21 的优先级复核：同一对话与长上下文、共享浏览器接管、受限截图及下载附件已有实现；仍缺完整文件工作区、服务重启后的完整页面状态恢复，以及真实知乎登录后搜索与交付验收。上述差距不能仅靠模型回复判定解决。参考 OpenBot 将截图交付给用户的工作流，先补人工接管时直接下载当前画面：由用户点击并确认，不调用模型、不自动写入对话。仅保存已显示帧，不等同于整页截图或原对话附件。
- 文件交付补充：Bot 可将自己生成的 UTF-8 文本以 `.txt` 或 `.md` 附到本轮对话；沿用任务事务和鉴权下载，不提供任意服务器路径读取。内容上限 32 KiB；文件附件共用每轮 4 个、8 MiB 总上限，生成文本或浏览器下载只能先添加一个，后续可添加工作区文件。
- 工作区侧栏提供目录浏览、下载、单文件上传和单层新建目录；Bot 也可应请求将当前 Bot 工作区内的文件复制为本轮对话附件。均限制于所选 Bot 的既有 `workspace` 目录并拒绝路径越界及符号链接；上传和建目录不覆盖已有文件，上传要求文件系统支持同目录硬链接。这不是 OpenBot 完整文件管理器，不包含原地编辑、删除或自动附加文件。文件系统权限仍须阻止不可信用户创建硬链接或修改数据目录。参考 [OpenBot 工作区目录路由](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/src/main/team-api/route-workspace-directory.ts) 的 Agent 范围检查以及[侧栏设计](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/docs/architecture/side-panel.md)；该路由本身是目录列表，不是声称移植了它的新建目录实现。
- 参考 [OpenBot 文件预览面板](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/packages/ui/src/features/conversation/FilePreviewPanel.tsx) 的目录与文本查看体验，BotHub 额外提供受限文本编辑副本：保存前检查原文件版本，仅创建新文件，不覆盖原文件。它不是原地编辑或对外部进程的原子版本锁；删除功能仍缺失。
- 编辑草稿按 Bot 暂存在当前页面内存，切换 Bot 或面板时保留；主动关闭编辑或退出时对未保存内容确认，刷新和关闭页面依赖浏览器提供离开提示。草稿不持久化，意外关闭、会话失效或浏览器不显示提示时仍可能丢失；应及时另存副本。
- 文件预览的复制/下载操作参考上述 OpenBot 预览面板；BotHub 可将当前编辑文本下载为本机草稿，即使工作区保存因版本冲突失败。下载不写工作区、不会清除草稿；本地下载包含原文，需自行保护敏感信息。这是 BotHub 的补充交互，不代表 OpenBot 提供相同草稿编辑功能。
- 参考 [OpenBot 浏览器客户端的失败发送处理](https://github.com/nightly-labs/openbot/blob/336e80cff4ee8c140d7570e468fe0346e32be38a/docs/architecture/browser.md)（失败消息保留且不自动重发），BotHub 对未确认发送保留原消息和请求 ID，明确重试同一请求；在放弃确认前阻止发送新请求并警告可能重复执行。请求状态仅存在页面内存，刷新或会话失效后无法继续以原 ID 确认，应检查对话及任务记录。
- 持久浏览器交还后，在原任务后放置可信恢复提示，并要求先观察当前页面再重新请求接管；观察后仍可请求人工处理。隔离合成页面与已配置真实模型的有限验收覆盖一次人工点击后继续读取并交付截图，不保证其他模型或真实登录流程同样成功。
- 隔离试验曾在误报接管后增加由用户确认的“无需操作，重新检查”，不模拟网页点击、登录或验证；真实模型确实重新观察但仍再次请求接管，未交付截图。该试验未保留为产品功能，按钮保留且结果无标签的原始真实模型回归仍未通过。
- 另一个仅测试用的反事实对照，在模型收到合成页面最终标记后替换模型输入中的原始目标，再要求读取页面和截图；三次运行均成功截图交付，而未经替换的原始回归仍可复现第三次接管。该对照依赖测试已知标记，同时删除了多条原始要求（包括禁止自行点击），不能归因于某一句指令，也不能安全应用到真实任务；不作为产品修复。
- 进一步在同一合成场景分别只删去首次接管请求、条件性再次接管请求、禁止 Bot 自行点击这三条中的一条；每个单变量对照各运行一次，均仍第三次请求接管，没有截图。这些诊断仅在测试已知最终标记后修改模型输入，真实用户的要求不可这样删去；单次失败不能证明某句指令没有影响，也不能证明根因。
- 接管时通过真实界面发送的用户补充已确认与最终页面观察同时进入恢复后的模型输入，但模型仍第三次请求接管。测试专用对照保留全部原始输入，再将该补充复制为末尾独立用户消息，单次仍失败；不能宣称改变消息位置可以恢复任务。
- 对第三次接管的隔离真实界面试验中，用户不再点击网页，而是明确补充“这一步无需再点击”、要求核对结果，并保留登录或验证仍需人工接管的条件；交还后模型再次观察，但两次试验均第四次请求接管，没有截图。第二次确认该补充和页面观察同时进入模型输入。这不是可交付的恢复机制。
- 取消后重新提任务也不能视为同页面恢复：隔离真实模型第三次接管后，通过界面确认取消，任务如实记为取消；浏览器清理后没有驻留共享页面，使用相同 Bot 资料新开合成页面未保留此前仅存在 DOM 中的标记。该检查直接新开浏览器会话，并非新任务端到端验收；不能推断其他网站的服务端状态或登录资料一定丢失。
- `TestExperimentalStopRetainsFencedWorkspace` 仅在测试中原型化“停止旧任务并保留活页面”：模拟明确停止后撤销旧令牌和旧模型工具、阻止同 Bot 排队任务提前领取，再将同一页面移入空闲池；合成 DOM 和跨 Bot 可见性检查通过。测试还覆盖动作锁占用、关闭、租约占用、目标池已有页面、非当前运行、错误状态、重复转交和已关闭页面的拒绝分支；不代表生产并发路径已验证。`TestExperimentalFollowupHistoryCannotGuaranteeOriginalConstraints` 则证明新任务普通历史预算可能排除原始禁止点击要求；更早历史可查不等于自动继承或强制约束。现有跨 Bot 成功任务 handoff 只携带助手回复，不适合承载取消任务的完整原始要求。以上均不是现有产品功能，仍缺产品入口、可靠安全约束继承、真实生产并发和真实模型新任务验收。
- `TestExperimentalContinuationIncludesWholeOriginalAndNotes` 测试专用输入构造器：同 Bot 且旧任务取消、新任务运行时完整携带原请求、按顺序的用户补充与后续请求；超出测试预算、跨 Bot 和无效任务被拒绝，完整 JSON 到达脚本模型。它没有生产级原子关联或模型上下文预算预留，也没有验证真实模型遵守或动作层强制约束；不能用于恢复功能或推断登录/验证安全性。
- `TestExperimentalAtomicContinuation` 在临时数据库的测试专用表中把旧任务取消、新任务排队、完整用户输入快照和唯一关联放进一个事务；三个写入阶段的注入错误均回滚，8 个并发相同请求返回一个任务，跨 Bot、过期版本和超预算被拒绝。该原型使用现有单连接数据库，不验证多进程并发；没有生产迁移/API、持久快照完整性保护，也未与实际浏览器动作锁、用户确认或真实模型端到端整合。
- `TestExperimentalObservationOnlyToolsPreserveHumanTakeover` 在隔离 Chromium 页面测试仅观察/请求人工的测试专用工具白名单，未知工具默认拒绝；观察保留原页面，模型工具列表不含点击、脚本、导航、输入或截图导出，人工登录接管请求仍可用且会封住后续模型工具。观察可能让页面自身脚本运行，不能保证页面没有副作用；此限制也不能直接交付截图。白名单未与事务或生产工具分发联动，尚未证明用户约束的完整语义或真实模型恢复成功。
- [SQLite 查询](../../internal/store/chat.go) 已有稳定的对话与消息顺序，同 Bot 的失败即使没有模型答复也能进入后续上下文。可见回复、任务状态、网页回执已分开保存。这些保留，不重做队列和历史库。
- 当前按模型窗口设置和保守的字节估算带入近期完整轮次，超过后才自动整理较早轮次。摘要存储与[原文翻阅和短语搜索](../../internal/tasks/assistant.go)并存。[Responses 适配器](../../internal/provider/responses.go) 接收报告的 `usage` 并在每次请求前检查实际序列化大小，但暂未用真服务商样本校准，也不把本地估算当服务商实际 tokenizer。
- [上下文回归](../../internal/httpapi/chat_test.go) 检查了模型收到的消息：近期原文、之前的失败原因、旧约定摘要以及可查回的原文；换模型并重启后，即使追加整理失败也能读取已保存摘要。这证明了传递链路，不证明真实模型会在自然追问时主动想起那个约定。

## 长对话改进的边界

1. **先测模型实际收到什么。** 把模型上下文窗口和输出余量纳入预算：已有文本、当前用户原话、系统说明、工具声明与后续工具结果分别计入；能拿到服务商的用量时用于校准，未知窗口时用明确的保守上限。不按轮数裁剪，也不因一句问法而派特殊任务。
2. **只有确实放不下时才压缩旧段。** 按完整轮次保留近期原文，旧段由当前配置的模型生成摘要（无工具）；按对话和覆盖的消息边界单独保存，作为参考材料随下次请求自动带入。失败原因、用户更正、未完成事项和已核对产物都要能续上。原始记录和原文查询保留；摘要失败不覆盖上次有效摘要、不改写聊天、不换模型。恢复上下文不能重放已执行的动作。
3. **验收以用户感觉得到的结果为准。** 用同一真模型通过 HTTP、产品队列和 Eino 跑短对话失败追问，以及长对话中用不同措辞追问旧决定；重启后再问一次。检查模型在不过限时收到原文、压缩后仍能引用旧决定并回查字面细节，压缩失败不丢记录。另一 Bot、未来轮次和授权私页内容不得进入原文回放、摘要或检索。公开网页内容仍只是证据，不额外授予工具权限。
