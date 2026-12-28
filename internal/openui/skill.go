package openui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// SkillName is the managed Codex/agent skill that teaches Miya's native
// generative UI surfaces via progressive disclosure.
const SkillName = "miya-ui"

const skillHeader = `---
name: miya-ui
description: "Render Miya native interactive UI in replies via fenced ` + "```openui" + ` blocks (KPI cards, charts, monthly/financial breakdowns, comparisons, parameter calculators, architecture/flow Svg diagrams, forms) or ` + "`mcp__miya__show_ui`" + ` (custom HTML/Canvas animations and simulations). Proactively use whenever visual structure, charts, or interactive controls clarify the answer—even when an Excel/report file is also exported."
---

# Miya Generative UI

Miya natively renders two interactive UI surfaces on both desktop and mobile. Never emit ` + "`\ue200visualize\ue202`" + ` HTML fragments—Miya does not render them.

## Choose the Right Surface
- **Fenced ` + "```openui" + ` block (preferred default for structured data & controls)**: KPI summaries, monthly/time-series charts, revenue/profit attribution, multi-option comparisons, interactive what-if calculators (` + "`Slider`" + `/` + "`Input`" + ` + ` + "`$var`" + `), architecture/flow diagrams (` + "`Svg`" + ` or layered ` + "`Card`" + `), checklists, and forms.
  - **Even when you also export an Excel workbook, CSV, or report file**, include a compact inline ` + "```openui" + ` overview (KPIs + main chart or interactive parameter calculator) directly in your final reply so the user can inspect trends and adjust assumptions immediately without opening a spreadsheet first.
- **` + "`mcp__miya__show_ui`" + ` (sandboxed HTML/CSS/JS)**: Real-time physics/traffic/algorithm animations, Canvas 2D/WebGL simulations, WebAudio, or custom multi-panel web apps that OpenUI primitives cannot express.
- **Plain Markdown**: Short direct answers, prose explanations, and source code snippets.

## Minimal Working Example

` + "````openui" + `
root = Card([
  Title("Profit Summary & What-If", "md"),
  Grid([
    Card([Caption("Total Profit"), Title("$48.6M", "lg"), Badge("+40.6% vs base", "success")], "soft"),
    Card([Caption("Simulated Unit Margin"), Title(@Format($price - $cost, "currency", 2, "USD"), "lg")], "soft")
  ], 2),
  Chart("bar", [
    {m: "Q1", base: 10, opt: 14},
    {m: "Q2", base: 11, opt: 18}
  ], "m", ["base", "opt"], "number", false, 180),
  Slider($cost, 1, 20, 0.5, "Unit Cost ($)", "$")
])
$price = 24.99
$cost = 15
` + "````" + `

---

`

// SkillMarkdown returns the full SKILL.md document for the managed miya-ui skill.
func SkillMarkdown() string {
	return skillHeader + strings.TrimLeft(GuideMarkdown, "\n")
}

// EnsureSkillRoot materializes <baseDir>/skills/miya-ui/SKILL.md and returns
// the extra skill root directory (<baseDir>/skills) for agents that support
// progressive-disclosure skill roots (e.g. Codex skills/extraRoots/set).
func EnsureSkillRoot(baseDir string) (string, error) {
	if strings.TrimSpace(baseDir) == "" {
		return "", os.ErrInvalid
	}
	root := filepath.Join(baseDir, "skills")
	skillDir := filepath.Join(root, SkillName)
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(skillDir, "SKILL.md")
	want := []byte(SkillMarkdown())
	if got, err := os.ReadFile(path); err == nil && bytes.Equal(got, want) {
		return root, nil
	}
	if err := os.WriteFile(path, want, 0o600); err != nil {
		return "", err
	}
	return root, nil
}
