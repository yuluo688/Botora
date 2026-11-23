# BotHub · 精致紧凑版（v2）

2026-11-22：实际软件已按本设计重做，源码、数据库接口与验收结果见 [软件实现记录](../../../docs/ui-redesign-20261122.md)。以下记录描述本目录的 Figma 与交互预览。

**当前版本：表情系统 v10。** [打开外观选择](http://127.0.0.1:8317/interaction.html?scene=17-flat-eyes&v=10)，[查看表情总览](http://127.0.0.1:8317/interaction.html?scene=18-eye-system&v=10)。新建 Bot 支持 10 种颜色、6 种形状、平面 / 立体效果和 16 种眼神，独立选择并即时预览。示例 Bot 的列表、标题和对话使用相同外观；刷新后保留全部选择。

参考 OpenBot 公开头像编辑器中的 16 种眼睛选择，重画眼形、大小、眼睑、瞳孔和视线差异。眼神区使用桌面 8 × 2、手机 4 × 4 的缩略图网格，选中名称只显示一处，支持随机眼神、键盘切换和「随状态」开关。桌面弹窗仍为 448 × 576，手机为 366 × 670；短窗口通过内部滚动显示操作按钮。

「自然」在工作、等待、完成、出错、暂停时切换相应表情；其他眼形在日常工作中保持特征，完成与出错可临时切换表情。关闭「随状态」会始终保留选中的眼神，身体动作仍跟随状态。工作使用小幅轻摆和瞳孔扫动，空闲偶尔眨眼，完成轻弹一次，出错停止轻摆，暂停停止所有动作。缩略图保持静止；后台、屏幕外和系统减少动态效果会暂停或关闭循环。预览状态不代表实际任务结果。

Figma 已更新 81 个头像，并保留旧内容为隐藏图层。新增 `17-flat-eyes` 外观选择、`18-eye-system` 表情与状态规范，同时更新 `16-avatar-motion` 和 `m07-new-bot`。Figma 展示静态状态，真实动效在浏览器预览中实现。此次仍为设计与交互预览，生产 Vue / Go 代码未变更；实际接入需保存 `color`、`shape`、`style`、`eyes`、`followState` 并传入真实运行状态。旧预览配置默认使用立体效果、自然眼神和随状态。

**右键与长按。** [交互预览](http://127.0.0.1:8317/interaction.html?scene=01-conversation)；画廊中的对话、手机 Bot 列表和手机对话也已接入交互预览。

- Bot：置顶 / 取消置顶、重命名、打开工作区、Bot 设置、定时例程、删除。
- 用户消息：复制文本、引用回复、编辑并重发、删除。
- Bot 回复：复制文本、引用回复、复制 Markdown、重新生成、删除；运行时禁用重新生成。
- 右键不切换当前 Bot。运行中或等待确认的 Bot 不允许删除。删除 Bot 和消息分别有确认框。
- 手机长按 500ms 打开操作面板；移动超过 10px 取消。菜单支持方向键、Enter、Esc、Shift+F10，并限制在窗口内。

新增 `11–15` 五个桌面状态与 `M05–M06` 两个手机状态。置顶、重命名、发送和删除仅操作预览中的示例数据；导航项跳转到对应设计页面。产品 Vue / Go 代码与运行数据未变更；后端尚未提供 Bot 置顶、删除 Bot 和删除历史消息接口，实际接入时需补齐。

**当前文案版本：plain-copy。** 已删除口号、重复归属说明和装饰性副标题，缩短状态、输入提示和示例回复。登录页使用居中表单，例程页移除大标题区。浏览器示例为文档内容。保留文件大小限制、设置生效范围、密钥说明和浏览器控制状态。

**当前工作区：画面 / 文件 / 管理。** 桌面、手机均已移除任务页签、全局任务入口与独立任务历史。聊天中的执行进度和运行状态保留；定时例程入口为「查看上次结果」。[查看工作台预览](http://127.0.0.1:8317/index.html?v=6&screen=01-conversation)。

**当前浏览器版本：全窗口接管。** [Figma 全屏浏览器](https://www.figma.com/design/LNQ9ZyZkvm5XhXeoayZ5O3/Bothub?node-id=8-2219)，[直接预览](http://127.0.0.1:8317/index.html?v=6&screen=02-takeover)。桌面网页画面为 1440 × 800，仅顶部保留 100px 的控制条、标签页与地址栏。手机网页画面占满宽度，保留等比缩放与拖动查看入口。

返回对话保持人工控制；交还 Bot 后重新观察并继续任务。文字输入按需展开，账号输入与取消任务等低频操作收进更多入口。Figma 中旧接管内容保留为隐藏图层，画板 ID 不变；`previews/fullscreen/` 保存此次真实插件导出。画廊打开浏览器画板时铺满预览窗口。

根据「太大个了，精致一点」调整。保留 Grokbot / OpenBot 的深色对话工作区方向，压缩界面容器和控件，正文保留 13px，提升同屏内容密度。

[Figma 主工作台](https://www.figma.com/design/LNQ9ZyZkvm5XhXeoayZ5O3/Bothub?node-id=8-1961)。页面 `BotHub · 精致紧凑版`，页面 ID `8:1960`。上一版仍保留在原页面，方便比较。

| 项目 | 上一版 | 紧凑版 |
| --- | --- | --- |
| 桌面画板 | 1440 × 960 | 1440 × 900 |
| 左侧图标栏 | 64px | 48px |
| Bot 侧栏 | 248px | 216px |
| 工作区右栏 | 440px | 344px |
| 顶栏 | 76px | 60px |
| Bot 列表行 | 76px | 54px |
| 常用桌面按钮 | 38–42px | 30–32px |
| 交付文件卡片 | 90px | 58px |
| 消息输入区 | 118px | 80px |
| 控件圆角 | 10px | 6px |

头像、图标、描边与标题同步收紧。主工作台新增一轮追问，右侧使用并排操作、紧凑标签页与文件条目。手机保留 390 × 844 画板，缩小头像、列表行与容器间距，头像与名称已对齐。工作区统一使用三个页签。

当前展示包含 16 个桌面画板、7 个手机画板、视觉规范和设计总览，共 25 个画板；规范中包含 10 个原生 Figma Component。所有画板为可编辑图层。Figma 尚未连接 Prototype 跳转，交互验证通过本地预览完成。

## 文件与生成

- 上一级 `index.html` 已切换为紧凑版预览，缩小画廊标题、卡片间距与预览窗口。
- `previews/`：当前 25 个画板的真实 Figma 导出 PNG，以及桌面和手机拼图。
- `previews/expression-system-v10/`：本次 25 张原生 Figma 导出。
- `previews/eyes-qa/expression-editor.jpg`：本次实际浏览器截图。
- `expression-browser-audit.json`、`expression-native-audit.json`、`expression-source-audit.json`：表情系统的浏览器、原生布局与组合检查。
- `avatar-sync-v10.json`、`expression-native-sync.json`：当前头像、表单和新增画板的节点索引与替换记录。
- 上一级 `expression-reference.md`：本次 OpenBot 观察与设计取舍。
- `previews/avatar-motion-final/`：本次最终原生导出。
- `previews/avatar-qa/`：创建选择、工作状态和手机端的实际浏览器 JPEG 截图。
- `avatar-browser-audit.json`、`avatar-native-audit.json`：本次交互和原生布局检查。
- `avatar-sync-v8.json`、`avatar-figma-updates.json`：之前的头像同步记录。
- `previews/no-task-history/`：移除任务入口后更新的 8 张原生导出。
- `previews/plain-copy/`：文案清理后的 14 张原生导出。
- `previews/context-menus/`：7 个新增菜单、确认状态，以及更新后的总览。
- `previews/interactive-qa/`：实际浏览器右键、长按、确认框与画廊检查截图。
- `layers/`：最终可导入图层 JSON。
- `manifest.json`、`figma-nodes.json`、`native-components.json`：画板、来源和节点索引。
- `tokens.json`：当前尺寸、颜色及上一版对照。
- 上一级 `generate-compact.mjs`：紧凑版生成器；依赖 `generate.mjs?library` 导出的共用构造函数。
- 上一级 `refine-copy.mjs`：当前文案及对应布局调整；`copy-changes.json` 记录修改前的节点信息与改动。
- 上一级 `context-menus.mjs`：共享菜单定义与原生 Figma 菜单画板构造。
- 上一级 `bot-appearance.mjs`：颜色、形状、效果、16 种眼神、6 种预览状态、矢量头像、新建表单与规范来源；`bot-appearance.css` 绑定状态动画和减少动态效果规则。
- 上一级 `interaction.html`、`interaction.css`、`interaction.mjs`：加载同一套图层来源，提供右键、长按、引用、编辑及确认状态预览。
- 上一级 `gallery-template.mjs`：画廊与交互预览嵌入。
- 上一级 `qa-context.mjs`：在独立 Chrome CDP 端口 `9223` 检查交互；结果保存到 `context-browser-audit.json`。
- 上一级 `qa-preview.py`：接受本目录作为参数，检查导出尺寸并生成拼图。

任务历史画板 `8:2600` 和被移除的入口在 Figma 中保留为隐藏图层，已排除出当前清单与画廊；历史来源和导出保留供回溯。`figma-nodes.json` 的 `activeSourceLayerCount` 对应当前图层来源，原 `layerCount`、`expectedLayerCount` 保留初次导入记录。

本次验证：25 张最终 PNG 尺寸正确，生成来源和本次替换的原生布局无越界；81 个头像新内容均可见，旧内容均已隐藏。通过 15 项实际浏览器检查，包括 16 种不同的静态眼神、六种状态、外观独立选择、随机眼神、键盘切换、创建与刷新保留、手机显示、工作变换、暂停和减少动态效果；浏览器未记录脚本错误。桌面 1280 × 800 断点已验证，视口和媒体模拟已恢复。生成器另外检查了 1,920 种颜色 / 形状 / 眼神 / 效果组合，不等同于逐一进行视觉验收。菜单和文案的上一轮检查保留在 `context-browser-audit.json`、`context-native-audit.json` 和 `copy-audit.json`。
