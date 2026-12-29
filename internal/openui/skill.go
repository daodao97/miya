package openui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"miya/internal/automation"
	"miya/internal/mcpguides"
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

// EnsureSkillRoot materializes Miya's managed progressive-disclosure skills
// (miya-ui, miya-workspace, miya-automation, miya-manage) under
// <baseDir>/skills/<name>/SKILL.md and returns <baseDir>/skills.
func EnsureSkillRoot(baseDir string) (string, error) {
	if strings.TrimSpace(baseDir) == "" {
		return "", os.ErrInvalid
	}
	root := filepath.Join(baseDir, "skills")
	if err := writeSkillIfChanged(root, SkillName, SkillMarkdown()); err != nil {
		return "", err
	}
	for _, spec := range mcpguides.ManagedSkills(automation.RecipeDir(), automation.RecipeHints()) {
		if err := writeSkillIfChanged(root, spec.Name, spec.Markdown); err != nil {
			return "", err
		}
	}
	return root, nil
}

func writeSkillIfChanged(root, name, content string) error {
	skillDir := filepath.Join(root, name)
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(skillDir, "SKILL.md")
	want := []byte(content)
	if got, err := os.ReadFile(path); err == nil && bytes.Equal(got, want) {
		return nil
	}
	return os.WriteFile(path, want, 0o600)
}
