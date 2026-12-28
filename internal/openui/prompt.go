package openui

// PromptHint is the compact, cache-friendly instruction shared across Miya's
// coding agents and bots. It keeps per-turn prompt overhead minimal (~100
// tokens, prompt-cached after turn 1) while clearly separating when plain
// Markdown suffices from when a compact ```openui block or show_ui adds value.
const PromptHint = "Miya natively renders fenced ```openui blocks (OpenUI Lang 1.0, desktop & mobile, no WebView) and `show_ui` HTML/Canvas pages. " +
	"Proactively include a compact ```openui block whenever visual structure or interactivity clarifies the answer " +
	"(KPI/multi-metric summaries, monthly/trend charts, comparisons, parameter calculators, architecture/flow Svg diagrams instead of ASCII box art, checklists, or forms—even alongside exported Excel/file deliverables); " +
	"use plain Markdown for quick answers, prose, and code, and `show_ui` for custom HTML/Canvas animations or simulations. " +
	"Put `root = Card([...])` or `root = Col([...])` first with positional args and `$var` bindings; read the `miya-ui` skill or MCP resource `miya://openui/guide` for exact signatures."
