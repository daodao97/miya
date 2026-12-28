# 原生 Intelligent UI（OpenUI Lang）架构与上游跟进指引

本文档记录 Miya 原生 **Intelligent UI（OpenUI Lang 1.0）** 的实现架构、能力基线、设计边界，以及后续跟进上游主仓 [thesysdev/openui](https://github.com/thesysdev/openui)（原独立示例仓 [thesysdev/open-intelligent-ui](https://github.com/thesysdev/open-intelligent-ui) 已迁入主仓 `packages/libraries/intelligent-ui`）的标准同步流程。

---

## 1. 定位与边界

在 Miya 的开发会话与 Bot 对话中，Agent 或助手可以直接在回复正文中输出 ```` ```openui ````（兼容 ```` ```oui ````、```` ```openui-lang ````）围栏代码块。Miya 在桌面端与手机端通过纯 Go + `mygo` 原生组件与 `ui.Painter` 矢量引擎实时流式渲染，**不启动 WebView**，无嵌套滚动断层，完整遵循 [UI 设计规范](ui-design-guidelines.md)（浅色/深色双主题、弹簧动效、`tnum` 等宽数字与移动端 44pt 触控热区）。

与 [Agent 生成的交互页面（show_ui）](agent-ui.md) 的分工边界：

| 场景 | 推荐方案 | 原因 |
| --- | --- | --- |
| 计算器、参数试算、KPI 卡片、对比表、图表、待办清单、校验表单、SVG 示意图 | **原生 OpenUI（```` ```openui ````）** | 随消息流式渐进渲染、原生排版无割裂、双端一致、交互本地即时重算 |
| Canvas 2D/WebGL 小游戏、WebAudio 合成器、自定义 HTML/JS 多步应用、需要右侧面板/全屏常驻 | **`show_ui` / `update_ui`** | 需要完整浏览器运行时、独立窗口/侧栏生命周期或文件资源热重载 |

---

## 2. 上游基线信息

后续跟进上游变更时，以本节记录的基线作为 diff 起点，并在每次同步后更新此表。

| 项目 | 当前对齐基线 |
| --- | --- |
| 上游主仓 | <https://github.com/thesysdev/openui>（`packages/lang-core`、`packages/libraries/intelligent-ui`） |
| 对齐 Commit | `85b35865`（2026-12-24，`fix(intelligent-ui): scope form actions and preserve wizard defaults (#2038)`） |
| 同步日期 | 2026-12-28 |
| `@openuidev/intelligent-ui-library` | `0.0.7` + `#2038` |
| `@openuidev/lang-core` / `react-lang` | `1.4.2`（核心语言 1.0 对齐；跳过云端/网络查询相关特性） |
| OpenUI Lang 文档基线 | <https://www.openui.com/docs/openui-lang>（2026-12-22） |
| 上游差异对比入口 | <https://github.com/thesysdev/openui/compare/85b35865...main> |

### 上游重点关注路径

检查上游更新时，优先看 `thesysdev/openui` 主仓的这几个位置：

1. `packages/lang-core/CHANGELOG.md`：语言语法、解析器、内置函数与求值行为是否变化。
2. `packages/libraries/intelligent-ui/CHANGELOG.md`：`intelligent-ui-library` 版本升级与组件 QA 修复。
3. `packages/libraries/intelligent-ui/src/lib/`：新增/调整的组件原语、位置参数顺序、枚举选项与别名。
4. `packages/libraries/intelligent-ui/src/lib/functions/`：新增或调整的内置 `@` 函数（如 `@Payment` 等）。
5. `docs/content/docs/openui-lang/`：面向模型与开发者的 OpenUI Lang 规范变化。

---

## 3. 架构与文件映射

Miya 将 OpenUI 拆为 **纯语言引擎**、**原生渲染层**、**宿主接入层** 三层，与上游职责一一对应：

| 上游来源 / 概念 | Miya 对应文件 | 职责说明 |
| --- | --- | --- |
| `@openuidev/lang-core` / `react-lang`（AST、值类型） | `internal/openui/ast.go`<br>`internal/openui/value.go` | 语句、表达式、`$var` 绑定、动作节点、动态值转换与类型辅助 |
| `@openuidev/lang-core`（流式词法与语法解析） | `internal/openui/parser.go` | 容错流式解析器，支持未闭合块增量解析、字符串/数组/对象/三元/算术与逻辑表达式 |
| `@openuidev/react-lang`（求值与响应式运行时） | `internal/openui/eval.go` | 符号表求值、循环引用保护、`@Each` 迭代上下文、`$var` 状态存储与持久化合并 |
| `@openuidev/lang-core`（`@内置函数`） | `internal/openui/builtins.go` | 70+ 个纯函数（聚合、集合、数学、财务、文本、日期、分组/透视/统计等） |
| `src/lib/library.ts`（组件库） | `internal/openui/render/render.go` | 布局、内容、表单/输入控件、校验作用域 `formScope`、表格与动作分发 |
| `src/lib/library.ts`（图表与 SVG） | `internal/openui/render/charts_svg.go` | `mygo` `ui.Painter` 矢量渲染：`Chart`（7 种图表 + 悬停 Tooltip）与 `Svg` 图元 |
| 主题与语义色板 | `internal/openui/render/theme.go` | 映射到 `internal/widgets` 语义色板（浅色/深色自动切换，图表序列色） |
| `src/lib/actions.ts` + Markdown 代码块挂钩 | `internal/chat/view/openui.go` | 拦截助手/Bot 回复中的 `openui`/`oui`/`openui-lang` 代码块；绑定剪贴板、外链、追问回调 |
| 宿主对话视图、翻译与页内查找 | `internal/chat/view/conversation_view.go`<br>`internal/chat/view/find_highlight.go`<br>`internal/chat/view/view_translate.go` | 接入 `assistantMarkdown()`，确保用户自己发的代码块保持原样、翻译与查找不破坏 OpenUI 块 |
| 桌面端 / 移动端 `@ToAssistant` 发送 | `internal/controller/chat_controller.go`<br>`internal/ui/app.go`<br>`internal/ui/host.go`<br>`internal/mobile/mobile.go` | `SendPrompt` / `sendInteractivePrompt`：发追问消息且保留输入框草稿、跳过斜杠命令 |
| `src/generated/system-prompt.txt`（精简指引 + 渐进式技能/按需速查） | `internal/openui/{prompt,guide,skill}.go`<br>`internal/mcp/{openui_resource,server}.go`<br>`internal/mcp/config/launch.go`<br>`internal/bot/preamble.go`<br>`internal/agent/codex/{send,session,adapter}.go`<br>`internal/controller/codex_runtime.go`<br>`internal/agent/claude/send.go`<br>`internal/agent/antigravity/session.go`<br>`internal/agent/pi/native/assets/miya-system.md` | 统一精简常量 `openui.PromptHint`（~100 tokens，首轮后走 prompt cache）直注全量 Agent，共享单一真源 `openui.GuideMarkdown` 同时供 MCP 只读资源 `miya://openui/guide` 与受管渐进式技能 `miya-ui`（Codex 连接时通过 `skills/extraRoots/set` 自动注册）使用；Codex 会话级通过 `disabledPluginIds` 精准屏蔽不兼容的 `visualize`/`work-pets` 插件，并将 `show_ui`/`update_ui`/`close_ui` 纳入免审批与 MCP 前 250 字摘要 |
| 单元测试与双端集成/截图测试 | `internal/openui/openui_test.go`<br>`tests/integration/openui_test.go` | 语法/求值/内置函数单测 + 桌面端/移动端流式渲染、表单校验、交互与双主题快照测试 |

---

## 4. 当前已实现能力清单

### 4.1 语言与流式语义

- **位置参数语法**：`root = Card([header, body])`，未闭合的流式围栏按已完整解析的语句渐进渲染；尚未到达的子定义自动留空，定义到达后原位补齐。
- **状态绑定**：以 `$` 开头的变量（如 `$dau = 12000`）作为响应式状态源；流式续传不会覆盖用户已经拖动、勾选或输入的 `$var` 值。
- **动作原语**：
  - `@Set($var, expr)`：更新状态变量并在本地即时重算所有依赖节点。
  - `@Reset($var1, ...)`：将指定状态重置为初始默认值。
  - `@CopyToClipboard(text)`：写入系统剪贴板并弹出 `Copied` 轻提示。
  - `@OpenUrl(url)`：仅放行安全 `http(s)://` 链接并交由系统默认浏览器打开。
  - `@ToAssistant(message, context?)`：在 `Form` 内触发时先执行全部注册字段校验，通过后将消息（及表单汇总上下文）直接发送回当前会话。

### 4.2 组件原语

- **布局**：`Col`、`Row`（兼容 `Buttons`）、`Box`、`Grid`、`Card`（`outline` / `soft` / `sunk` / `clear`）、`Carousel`、`Popover`、`Divider`、`Spacer`。
- **排版与内容**：`Title`、`Text`（含行内 Markdown / 内联混排）、`Caption`、`Label`、`Badge`、`Link`、`List` / `ListItem`（含 `timeline` 与小写图标名 marker 渲染）、`Markdown`、`Quote`、`Callout`、`Code`（带一键复制）、`Math`、`Icon`、`Image`（兼容 `Photo` / `SearchImage`）、`Flashcard`、`Celebration`。
- **交互输入与表单**：`Button`、`IconButton`、`Pressable`、`Input`、`TextArea`、`Select`、`SegmentedControl`（支持 `onChange` 动作与 `label`）、`Slider`、`Checkbox`、`RadioGroup`（`list` / `pills` / `cards`）、`DatePicker`、`Timer`、`Form`（兼容 `Form(children)` 与 `Form(name, children)`；校验规则：`required`、`min`、`max`、`minLength`、`maxLength`、`email`、`url`、`numeric`、`pattern`）。
- **数据与矢量图形**：
  - `Table(columns, rows)`（同时兼容 `Table([Col(...)])` 旧签名；数值列自动右对齐并开启 `tnum` 等宽数字，单元格支持嵌套组件）。
  - `Chart(type, data, x, series, format?, stacked?, height?)`：支持 `bar`、`horizontal-bar`、`line`、`area`、`pie`、`donut`、`scatter`（同时兼容 `BarChart` / `LineChart` / `AreaChart` / `HorizontalBarChart` / `PieChart` 别名）。
  - `Svg` 及子图元 `G`、`Rect`、`Circle`、`Ellipse`、`Line`、`Path`、`Polyline`、`Polygon`、`SvgText`。

### 4.3 内置纯函数（`internal/openui/builtins.go`）

- **集合与聚合**：`@Each`、`@Count`、`@First`、`@Last`、`@Sum`、`@Avg`、`@Min`、`@Max`、`@Sort`、`@Filter`、`@Append`、`@Prepend`、`@Concat`、`@Remove`、`@RemoveAt`、`@Update`、`@Toggle`、`@Includes`、`@Find`、`@IndexOf`、`@Take`、`@Slice`、`@Unique`、`@Reverse`、`@Range`、`@Pick`、`@Shuffle`、`@Flatten`、`@Chunk`。
- **数据分析与统计**：`@GroupBy`、`@Pivot`、`@Top`、`@Between`、`@Bucket`、`@Cumulative`、`@MovingAvg`、`@Histogram`、`@Stats`。
- **数值与财务**：`@Round`、`@Abs`、`@Floor`、`@Ceil`、`@Pow`、`@Sqrt`、`@Random`、`@Clamp`、`@Percent`、`@Lerp`、`@Allocate`、`@Payment`、`@Convert`、`@Change`。
- **文本、颜色与格式化**：`@Format`、`@Join`、`@Plural`、`@Pad`、`@Upper`、`@Lower`、`@Trim`、`@Capitalize`、`@Split`、`@Replace`、`@Duration`、`@Default`、`@MixColor`。
- **日期时间**：`@Now`、`@Today`、`@FormatDate`、`@AddDays`、`@AddMonths`、`@DaysBetween`、`@MonthsBetween`、`@StartOf`。

---

## 5. Miya 有意差异与设计护栏

后续同步上游更新时，以下规则属于 Miya 自身的架构与安全护栏，**不可因对齐上游而回退**：

1. **纯原生渲染，不回退 WebView**：`openui` 代码块始终走 `internal/openui/render`（`mygo` 原生渲染），确保桌面与手机端一致、零 WebView 进程开销与滚动穿透。
2. **仅渲染助手/Bot 回复，不渲染用户消息**：[openui.go](../internal/chat/view/openui.go) 仅挂在 `assistantMarkdown()` 上；用户自己贴的 ```` ```openui ```` 代码示例按普通代码块展示。
3. **无 `root` 时回退为普通代码块**：当围栏已闭合且解析结果不存在 `root` 定义时，回退到 `markdown.DefaultCodeBlock`，避免误拦截非 OpenUI 代码片段。
4. **安全与离线边界**：
   - 不自动发起外部网络请求或加载远程脚本/字体；
   - `@OpenUrl` 必须经过 `ui.SafeToOpen(dest)`（仅允许安全外链）；
   - `@ToAssistant` 走独立发送通道（`SendPrompt` / `sendInteractivePrompt`），**不得触发本地 `/` 斜杠命令**，且**不得清空**用户在输入框里正在编辑的草稿或附件。
5. **Apple HIG / Miya UI 约束**：
   - `Card` 内部嵌套 `Card`（`cardDepth > 0`）不重复画外描边与阴影（防卡片套卡片）；
   - `Popover` 必须通过原生浮层渲染，不被卡片 `Overflow(Clip)` 裁切；
   - 移动端交互控件（按钮、复选框、分段控件、行点击等）保持 44pt 触控热区；
   - 新增面向用户的界面文案必须遵守 `tr("...")` 英文目录规范并同步 `locales/en.json` 与 `locales/zh-Hans.json`（见 [领域设计取舍](domain-decisions.md)）。

---

## 6. 后续跟进上游的标准作业流程（Sync Playbook）

### 第一步：检查上游差异

```bash
# 1. 查看自当前基线 85b35865 以来的 lang-core 与 intelligent-ui 提交
curl -sL "https://api.github.com/repos/thesysdev/openui/commits?path=packages/lang-core&since=2026-12-24T00:00:00Z&per_page=30" \
  | python3 -c 'import sys, json; [print("-", c["sha"][:8], c["commit"]["author"]["date"][:10], c["commit"]["message"].splitlines()[0]) for c in json.load(sys.stdin)]'
curl -sL "https://api.github.com/repos/thesysdev/openui/commits?path=packages/libraries/intelligent-ui&since=2026-12-24T00:00:00Z&per_page=30" \
  | python3 -c 'import sys, json; [print("-", c["sha"][:8], c["commit"]["author"]["date"][:10], c["commit"]["message"].splitlines()[0]) for c in json.load(sys.stdin)]'

# 2. 查看上游最新关键文件（CHANGELOG / 组件库 / 内置函数 / 规范文档）
curl -sL "https://raw.githubusercontent.com/thesysdev/openui/main/packages/lang-core/CHANGELOG.md" | head -n 80
curl -sL "https://raw.githubusercontent.com/thesysdev/openui/main/packages/libraries/intelligent-ui/CHANGELOG.md" | head -n 80
curl -sL "https://www.openui.com/docs/openui-lang/specification.mdx" | head -n 80
```

### 第二步：按变更类型落地改动

| 上游变更类型 | 需同步的 Miya 文件 | 注意事项 |
| --- | --- | --- |
| 语法新特性（新运算符、解构、流式规则等） | `internal/openui/{ast,parser,eval,value}.go`<br>`internal/openui/openui_test.go` | 保持对未闭合流式输入的容错；补充边界与循环引用测试 |
| 新增 / 修改 `@内置函数` | `internal/openui/builtins.go`<br>`internal/openui/openui_test.go` | 保持纯函数无副作用、空值/异常类型安全返回 |
| 新增 / 改签通用组件原语 | `internal/openui/render/render.go`<br>`internal/openui/render/theme.go` | 遵循浅/深双主题、`cardDepth` 防嵌套描边与移动端 44pt 热区；表单控件需注册到 `formScope` |
| 新增图表类型或 SVG 图元 | `internal/openui/render/charts_svg.go` | 矢量绘制走 `ui.Painter`，数值开启 `tnum`，支持指针悬停提示 |
| 新增宿主动作（`@Action`） | `internal/openui/render/render.go`<br>`internal/chat/view/openui.go`<br>必要时 `internal/ui/app.go` & `internal/mobile/mobile.go` | 确认桌面端与移动端均有实现，严守第 5 节安全边界 |
| 更新提示词与按需速查资源 | `internal/mcp/openui_resource.go`<br>`internal/mcp/server.go`<br>`internal/bot/preamble.go`<br>`internal/agent/antigravity/session.go`<br>`internal/agent/pi/native/assets/miya-system.md` | 完整原语与参数签名统一维护在 `miya://openui/guide`；各 Agent 系统提示词只保留 1 行触发说明与资源 URI，避免常驻膨胀 |
| 本指引同步记录 | `docs/intelligent-ui.md` | 更新第 2 节对齐 Commit、依赖版本及第 4 节已实现清单 |

### 第三步：验收与双主题视觉自检

每次同步上游或改动渲染层后，按以下顺序完成验收：

```bash
# 1. 静态检查与多语言目录校验
go vet ./...
go tool mygo i18n check

# 2. 语言引擎、视图层与双端集成测试
go test ./internal/openui/... ./internal/chat/view/... ./tests/integration -run 'TestOpenUI'

# 3. 桌面端 + 移动端、浅色 + 深色 4 组截图自检（参考 docs/ui-design-guidelines.md）
MIYA_SNAPSHOT=/tmp/miya-openui-snapshots go test -v ./tests/integration -run 'TestOpenUI'
```

检查生成的 4 张截图（桌面浅色/深色、移动浅色/深色），确认：
- 无卡片套卡片双重描边、无文字/数字裁切或重叠、图表柱条与标签可读；
- 浅色与深色对比度均符合规范，控件状态与表单错误提示清晰可见。

---

## 7. 快速示例

````markdown
```openui
root = Card([title, stepper, list, copy])
$guests = 4
$got = []
title = Title("意面晚餐 · " + $guests + " 人份", "lg")
stepper = Row([IconButton("minus", @Set($guests, @Clamp($guests - 1, 1, 20)), "减少"), Text($guests + " 人", "md", null, "semibold"), IconButton("plus", @Set($guests, @Clamp($guests + 1, 1, 20)), "增加")], 3)
lines = @Each(base, "i", {name: i.name, qty: @Round(i.qty * $guests / 4) + i.unit})
list = Col(@Each(lines, "l", Pressable([Row([Icon(@Includes($got, l.name) ? "check-circle" : "circle", "sm"), Text(l.qty + " " + l.name, "sm", null, null, false, @Includes($got, l.name))], 2)], @Set($got, @Toggle($got, l.name)), @Includes($got, l.name), 2)), 1)
copy = Button("复制采购清单", @CopyToClipboard(@Join(@Each(lines, "l", l.qty + " " + l.name), "\n")), "outline", null, "sm", "copy")
base = [{name: "意大利面", qty: 400, unit: "g"}, {name: "番茄", qty: 6, unit: "个"}, {name: "帕玛森干酪", qty: 80, unit: "g"}]
```
````
