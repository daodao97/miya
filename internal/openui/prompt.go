package openui

// PromptHint is the compact, cache-friendly instruction shared across Miya's
// coding agents and bots. It keeps per-turn prompt overhead minimal (~90
// tokens, prompt-cached after turn 1) while clearly separating when plain
// Markdown is preferred from when a compact ```openui block adds value.
const PromptHint = "Miya natively renders fenced ```openui blocks (OpenUI Lang 1.0, desktop & mobile, no WebView). " +
	"Use plain Markdown by default for quick answers, explanations, and code; " +
	"prefer a compact ```openui block when visual structure or interactivity clearly helps " +
	"(project/architecture overviews, architecture or flow diagrams using Svg/Cards instead of ASCII box art, multi-metric summaries, comparisons, charts, calculators, checklists, or forms). " +
	"Put `root = Card([...])` or `root = Col([...])` first, use positional args and `$var` bindings, and read Miya MCP resource `miya://openui/guide` before complex layouts; reserve `show_ui` for custom HTML/Canvas."
