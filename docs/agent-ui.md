# Agent 生成的交互页面

在 Miya 的交互会话里，让 Agent 调用 `show_ui` 就能显示它编写的 HTML、CSS 和 JavaScript。桌面和手机使用同一份页面，页面可以自己决定布局、控件、图表和交互逻辑。Miya 提供 WebView、显示位置、主题信息和数据回传。

可以直接对 Agent 说：

> 用 Miya 的 show_ui 做一个交互式发布清单。把待发布项列成可勾选的列表，显示已选数量，让我点确认后用 miya.submit 返回选择。设置 waitForResponse 为 true。不要执行发布。

## 显示页面

调用 `show_ui`，传入一段完整 HTML 或片段。

```json
{
  "title": "发布清单",
  "display": "inline",
  "waitForResponse": true,
  "html": "<label><input type='checkbox' id='docs'> 更新文档</label> <button onclick='miya.submit({docs: document.getElementById(\"docs\").checked})'>确认</button>"
}
```

也可以让 Agent 在工作区写文件，再传入文件路径。下面的路径对应 `.miya/ui/index.html`、`.miya/ui/style.css` 和 `.miya/ui/app.js`。

```json
{
  "title": "发布清单",
  "display": "panel",
  "path": ".miya/ui/index.html",
  "assets": ["style.css", "app.js"],
  "data": {"items": ["更新文档", "运行测试"]},
  "waitForEvent": true
}
```

- `inline` 是默认值，页面出现在对话里。桌面端的 `panel` 出现在右侧，`fullscreen` 占满应用内容区。手机上的两个展开模式都使用会话正文区域。
- 内嵌页面默认按内容自动调整高度，内容增减、图片加载或宽度变化后会重新测量。高度至少为 80，最多占用消息区扣除输入框和卡片标题后的可用空间。内容更长时可在页面内滚动。侧栏和全屏仍填满可用区域。
- 点消息卡片的标题或折叠箭头，可以在消息流中直接展开或收起页面。页面在侧栏中时，点原消息的标题可将它移回消息流。
- 桌面端点卡片右侧的 ↗「打开」会使用右侧面板。拖动分隔条可调整宽度，点「展开」可进入全屏。点面板右上角的 ×、全屏左上角的「返回对话」或按 Esc，页面会回到原消息。手机上点 ↗ 打开全屏，点「收起」返回。
- 收起卡片或面板只影响当前窗口，不会结束本轮等待。在消息的「更多」菜单选择「关闭页面」会结束等待。已关闭、已提交或重启后收起的页面，都可以从原消息直接展开，继续操作、收发事件和提交。
- `html` 和 `path` 二选一。路径使用工作区相对路径和正斜线。静态文件按 HTML 所在目录解析，必须在 `assets` 中逐个列出。支持 JS、MJS、CSS、常见图片和 WOFF 字体。最多 64 个资源，页面与资源总计最多 2 MiB。
- 文件模式在打开或替换后的 10 分钟内约每 1.5 秒检查保存变化。成功读取新版后重载页面。若要使用前端框架，先把依赖打包到本地文件中。页面不能直接从 CDN 加载库。
- `waitForResponse` 等一次提交或关闭。`waitForEvent` 也会在收到事件时返回，页面可以继续交互。两者互斥，最多等待 10 分钟。默认立即返回页面 ID。页面事件不会自行启动新一轮 Agent 对话。

## 使用页面 API

| JavaScript | 行为 |
| --- | --- |
| `miya.theme`、`miya.locale` | 当前主题（light / dark）和语言 |
| `miya.data` | 初始或最近更新的 JSON 数据 |
| `miya.on('update', fn)` | 接收数据更新，返回取消订阅的函数 |
| `miya.on('error', fn)` | 接收宿主投递失败提示 |
| `miya.resize(height)` | 手动指定内嵌高度（CSS 像素），仍受可用空间限制。首次有效调用后停止自动测高，直到页面重载 |
| `miya.emit(name, data)` | 发送一个有名称的事件，保持页面打开 |
| `miya.submit(data)` | 提交本轮 JSON 结果并收起页面 |
| `miya.close()` | 关闭页面，不提交结果 |

页面可使用 `--miya-bg`、`--miya-fg` 和 `--miya-accent` 三个 CSS 变量。外部传入的文本建议用 `textContent` 显示。脚本可监听 `update` 并只刷新需要变化的 DOM，以保留用户正在编辑的内容。

## 在多次工具调用之间交互

第一次调用返回的 `id` 只在原会话、原执行配置和原工作区内使用。例如页面发出 `miya.emit('filter', {days: 7})` 后，等待事件的调用会返回：

```json
{"id":"…","status":"open","events":[{"seq":1,"name":"filter","data":{"days":7}}],"cursor":1}
```

Agent 计算新数据后，调用 `update_ui` 更新同一页面并等待下一个事件：

```json
{"id":"…","data":{"days":7,"commits":42},"after":1,"waitForEvent":true}
```

- 只传 `id` 可以查询状态、事件和已提交的结果。用上一次的 `cursor` 作为 `after` 只读取新事件。最近的事件最多保留 32 条，累计数据最多 64 KiB。单次提交或数据更新最多 64 KiB。
- 更新打开页面的 `title` 或 `data` 无需重载。消息、右侧面板和全屏之间直接切换会复用同一个 WebView。传入新的 `html` 或 `path` 会替换文档。离屏释放、连接变化或切换主题可能重建 WebView。重要状态应通过事件与 `data` 同步。
- `miya.submit` 使状态变为 `submitted`，最近一次提交结果位于返回值的 `data`。调用 `close_ui` 并传入 `{"id":"…"}` 会把打开的页面收起，状态变为 `closed`。桌面和手机每轮共用一次提交机会。
- 重新打开时，Miya 使用保存的 HTML、资源和 `miya.data`，从头运行页面脚本。页面沿用原 ID，旧窗口不能向新版本重复提交。Agent 也可以通过 `update_ui` 修改内容、标题或显示位置来重新打开页面。仅查询结果不会打开页面。

## 权限和记录

生成页面在独立的临时 WebView 会话和沙箱 iframe 中运行。宿主限制网络请求、跳转、弹窗和资源来源。页面没有 Shell、任意 MCP 调用或工作区文件接口。脚本可以自行发送事件或提交数据，**页面返回值不能作为操作授权**。不要在页面输入密码、密钥或验证码。

后台服务在 Miya 数据目录的 `agent-ui` 下保存页面快照和提交结果。每个会话最多同时打开 8 个页面，服务保留最近 64 份记录，空间不足时优先淘汰已结束的记录。重启服务后，原来的页面先收起，浏览历史消息不会自动运行脚本。删除会话会清理对应记录。Agent 自身的工具调用记录仍按各自的历史机制保存。
