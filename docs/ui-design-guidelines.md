# Miya UI 设计规范

面向 macOS 桌面端（`internal/ui`）、移动端（`internal/mobile`）与共享组件（`internal/widgets`）的视觉、交互与自检规范。目标是在保持原生 Apple HIG 克制质感的同时，避免 AI 生成界面常见的模板化噪音与回归。

## 1. 视觉流派与红线（黑名单）

- **审美基准**：macOS AppKit + iOS UIKit / Apple HIG 原生工具风，克制、清晰、高对比。
- **严禁裸色，统一走语义 Token**：
  - 桌面端配色见 [view_palette.go](../internal/widgets/view_palette.go) 与 [view_style.go](../internal/widgets/view_style.go)。
  - 移动端配色见 [mobile.go](../internal/mobile/mobile.go) 的 `LightPalette`（`#FFFFFF` / `#F2F2F7`）与 `DarkPalette`（OLED `#000000` / `#1C1C1E`）。
  - 业务页面禁止写死裸 Hex；确有新层次需求时先在主题 Token 层定义并补齐 Light / Dark 双色值。
- **强调色克制**：
  - 全局唯一交互强调色为 `Accent` / `link`（`#007aff` / `#0a84ff`），仅用于主 CTA、激活状态点（如 `widgets.RunningLabel`）、选中态与链接。
  - `ok` / `warn` / `danger` 仅用于状态语义，不作装饰配色。
- **视觉黑名单（硬红线）**：
  - 严禁蓝紫渐变、霓虹外发光、背景装饰光斑、无意义同心圆环、黑金/米金配色。
  - 严禁卡片套卡片（Inset Grouped 卡片内部禁止再嵌套带描边或阴影的二级卡片）。
  - 层次优先用背景阶梯（`Canvas → Side/Surface → Panel`）与 `1/scale` 物理像素细线（`hairline` / `insetSeparator`）区分，不堆砌重阴影。

## 2. 双端组件与空间节奏

### 移动端（`internal/mobile`）
- **优先复用 [mobile_design.go](../internal/mobile/mobile_design.go) 统一原语**：`navBar`、`navAction` / `navActionTinted`、`hairline` / `insetSeparator`、`mobileInput` / `mobileTextArea`、`settingsSwitchRow`、`mobileSegmented`、`primaryActionButton` / `secondaryActionButton`、`bottomActionBar`、`mobileBottomSheet`、`mobileAlertConfirm`、`groupedSurface`。
- **圆角阶梯固定**：`10`（输入框与表单控件）、`12`（分组容器）、`14`（卡片、主次按钮、弹窗）、`22`（`44×44` 圆形导航按钮）。
- **触控与安全区**：可点击热区不小于 `44×44pt`，设置/列表行高不小于 `52pt`；顶底边距必须通过 `ctx.SafeArea()` 动态计算，禁止写死状态栏或 Home Indicator 高度。
- **一屏聚焦原则**：单屏只保留 **1 个视觉主角 + 1 个核心交互区**，留足呼吸感。例如远程桌面页让画面占主角、控制条克制悬浮；首页聚焦输入与待关注会话，不堆砌次要设置与技术明细。

### 桌面端（`internal/ui`）
- 图标与轻量按钮复用 `widgets.Quiet()` / `widgets.ToolButton()`，浮层复用 `widgets.PopupPanel()`。
- 侧边栏与工具栏保持低存在感，把最高视觉对比度留给对话正文、代码与 Diff。

## 3. 信息减法与文案排版

排版准则参考 [Notes by Cuvii · 字体排版](https://cuvii.dev/notes/zh/typography/)，统一原语定义在 [typography.go](../internal/widgets/typography.go)：

- **细粒度字号体系与可调消息字号**：桌面端 UI 控件在 `11–14px` 间按职责分档——`11px`（`TypeCaption`：分组眉标、时间戳、统计）、`12px`（`TypeMeta`：文件名、次要说明与脚注）、`13px`（`TypeUI`：侧栏、设置项、常规正文）、`14px`（`TypeTitle`：顶栏/面板标题）；桌面端对话正文默认保持 `13px`（与工具调用 `12px` 区分），支持在「设置 → 通用 → 消息字体大小」切换 `13 / 14 / 15 / 16px` 并联动输入框与工具调用字号；移动端正文跟随系统 Dynamic Type（基准 `16pt`）。
- **行宽与阅读节奏**：桌面端对话内容版心收紧在 `ReadableContentWidth`（`680px`），正文行高 `1.6`（移动端 `1.58`），代码块行高 `1.5`，避免宽屏长行回扫串行。
- **亲密性（内紧外松）优先于分隔线**：标题上方留白大于下方（Markdown `H1–H6` 保持 `Top > 2×Bottom`），设置项标题与说明紧贴（`4px`）、相邻分区与分组留足外距；除 Apple HIG Inset Grouped 列表细线外，不堆砌多余分隔线。
- **按字号调行高、字距与断行**：大标题（`≥ 20px`）用 `widgets.DisplayTitle`（紧行高 `1.2`、光学负字距 `-0.02em`、`Balance(true)`），中标题用 `widgets.SectionTitle`，小号分组眉标用 `widgets.EyebrowLabel`（略放宽字距 `+0.02em`），多行说明与正文用 `widgets.ProseBody`（`Pretty(true)` 减少段尾孤字）。
- **行内代码光学缩放与中英混排**：等宽字体（`widgets.MonoFont`）视觉偏大，行内代码统一缩至 `0.84–0.85em`，并配轻微内外边距（`InlineCodePadding: 0.24em`、`InlineCodeMargin: 0.14em`）与正文协调对齐；避免给中文正文施加负字距。
- **清除「假专业」技术噪音**：列表行、卡片与顶栏默认只呈现 **标题 + 状态 + 最多 1 项决策必需元信息**。模型 ID、端口号、内部编号、协议参数、装饰性英文副标题收进二级详情或折叠区；预览图与缩略图上不叠多余角标文字。
- **数字等宽对齐**：所有计时、Token 速率、配额百分比、行数、进度、时间戳等动态或对齐数值必须开启 `widgets.TabularNums`（`style.FontFeatures("tnum")`），防止刷新抖动。
- **诚实文案与 i18n 边界**：遵守 [domain-decisions.md](domain-decisions.md)，不夸大安全或能力边界；不把用户消息、文件路径、工作区名、模型 ID 或协议字段传入 `tr(...)`。

## 4. 动效、物理手感与性能平衡

- **统一动效词汇表**：弹出、展开、行增删、切换、按压统一复用 [motion.go](../internal/widgets/motion.go)（`SpringQuick`、`SpringSmooth`、`SpringSheet`、`PopoverMotion`、`DialogMotion`、`RowMotion`、`Disclosure`、`Reveal`、`PressScale`）与 [mobile_composer_look.go](../internal/mobile/mobile_composer_look.go)（`morphSpring`、`composerMorph`、`fadeX`），禁止在业务页随意引入生硬线性跳变或浮夸弹跳。
- **交互状态完整**：核心控件需完整覆盖默认态、悬停/按压态（移动端配 `mygo.Haptics` 与按压反馈）、选中态、禁用态与空状态。
- **刷新时保留滚动位置**：移动端把 `ScrollView` 放在定时器和数据刷新重建的子树外，轮询页面优先复用 [`timedPageBody`](../internal/mobile/mobile_settings.go)。必须重建容器时，按页面和数据源隔离 `ScrollState`。回归测试应先滚动，再验证定时刷新和数据更新后同一行的位置。
- **微交互回归保护**：输入框思考强度滑动、远程桌面缩放/拖拽阻尼、输入框形态变形、抽屉手势等已打磨手感的交互，重构或改版时必须保留行为与动效单测，禁止静默退化为普通点击或瞬切。
- **常驻态禁循环高帧重绘**：把高帧率物理动效留给用户正在交互的瞬间；常驻运行态（如 `widgets.WorkingLabel` / `widgets.RunningLabel`）严禁无休止的连续帧动画，避免空耗 CPU 与电量。

## 5. 图标与视觉资产

- 功能图标统一使用 `internal/widgets/assets/icons/` 下的 Tabler SVG，Agent 图标统一走 `widgets.AgentIcon`。
- 空状态插画、配对引导、桌面缩略图等复杂写实视觉，不靠 `ui.Painter` 硬画粗糙几何图形，应使用精简透明 PNG/WebP 资产或真实缩略图配合统一圆角与细描边。

## 6. 视觉自检闭环（交付前必做）

修改或新增 UI 布局、配色、组件或动效后，**必须亲自查看离屏渲染截图**再交付，不能只凭代码推断效果：

1. 使用现有 `MIYA_SNAPSHOT` 测试（如 [tests/integration/ui_polish_test.go](../tests/integration/ui_polish_test.go)、[tests/integration/typography_snapshot_test.go](../tests/integration/typography_snapshot_test.go)、[tests/integration/appearance_snapshot_test.go](../tests/integration/appearance_snapshot_test.go)、[tests/integration/mobile_home_test.go](../tests/integration/mobile_home_test.go)）或为改动页面补充快照用例，输出 **Light + Dark 双主题** PNG（手机端默认 `390×844`）：
   ```sh
   MIYA_SNAPSHOT=/tmp/miya-snap go test ./tests/integration -run <SnapshotTestName>
   ```
2. 直接打开生成的 PNG 核查以下 6 项，任一不通过先修复重截：
   - 是否存在白屏、空白区域异常、文字换行挤压或按钮裁切？
   - 是否有浮层、键盘避让或动态元素遮挡导航栏、SafeArea 或输入区？
   - Light / Dark 双模式下正文对比度、分割线、浮层边缘是否清晰无白边穿帮？
   - 是否出现卡片套卡片、违背黑名单配色或残留多余技术小字？
   - 动态数值是否等宽对齐、移动端触控目标是否清晰可点？
   - 对应交互与回归测试是否全部通过？
