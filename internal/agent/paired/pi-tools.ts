// Executed only by the paired Pi process. All arguments go through the same
// validated project tools and approval path as the other clients.
import { writeFileSync } from "node:fs"

export default function (pi: any) {
  const url = process.env.MIYA_PROJECT_URL
  const token = process.env.MIYA_PROJECT_TOKEN
  const tools = JSON.parse(process.env.MIYA_PROJECT_TOOLS || "[]")
  const names = tools.map((tool: { name: string }) => tool.name)
  // Older versions may ignore command-line switches or fail to load an
  // extension without exiting. Confirm the actual tools before Go sends input.
  pi.on("session_start", () => {
    pi.setActiveTools(names)
    const active: string[] = pi.getActiveTools()
    if (active.length === names.length && names.every((name: string) => active.includes(name))) {
      writeFileSync(new URL("./tools.ready", import.meta.url), "", { flag: "wx", mode: 0o600 })
    }
  })
  pi.on("tool_call", (event: { toolName: string }) => {
    if (!names.includes(event.toolName)) return { block: true, reason: "Only project tools are available" }
  })
  let next = 0
  for (const tool of tools) {
    pi.registerTool({
      name: tool.name,
      label: tool.name,
      description: tool.description,
      parameters: tool.inputSchema,
      async execute(_id: string, args: unknown, signal: AbortSignal) {
        const r = await fetch(url, {
          method: "POST",
          signal,
          headers: { "Content-Type": "application/json", Authorization: "Bearer " + token },
          body: JSON.stringify({ jsonrpc: "2.0", id: ++next, method: "tools/call", params: { name: tool.name, arguments: args } }),
        })
        if (!r.ok) throw new Error("Project connection closed")
        const msg = await r.json()
        if (!msg.result || msg.result.isError) throw new Error(msg.result?.content?.[0]?.text || "Project tool failed")
        return { content: msg.result.content, details: {} }
      },
    })
  }
}
