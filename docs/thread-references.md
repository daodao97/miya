# 会话引用约定

URL 解析、转义、跨重启持久化、无效引用拦截与剪贴板行为由 `tests/integration/thread_reference_test.go` 与 `tests/integration/view_thread_refs_test.go` 覆盖。本文仅保留核心契约与用户行为边界：

- **稳定身份**：会话链接格式为 `miya://<source-id>/thread/<backend>/<session-id>`（`<backend>` 为 `internal/agent/catalog` 注册的任意 Agent ID）。引用永久绑定该三元组，绝不按标题或本地数字 ID 猜测，分叉会话不改写原引用，链接本身不含凭据。
- **纯上下文，不触发委派**：在输入框用 `@` 引用其他会话只读取上下文，不会启动委派任务，也不会通知来源对话；只有显式调用协作工具（`start_task` / `send_thread` / `delegate`）才产生委派交付。
- **粘贴默认保持纯文本**：直接粘贴 `miya://` 链接默认保留为普通文本，仅在用户主动选择「粘贴为会话引用」时才转换为引用，避免意外加载上下文。
