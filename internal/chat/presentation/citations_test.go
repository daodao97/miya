package presentation

import "testing"

func TestParseStandaloneCitations(t *testing.T) {
	raw := `:codex-file-citation{path="/Users/daodao/work/bihu/bihu_focusbi/outputs/gpt-2026-1228/2026年ChatGPT代充毛利复核.xlsx" artifact_kind="workbook" purpose="output"}`
	cits, ok := ParseStandaloneCitations(raw)
	if !ok || len(cits) != 1 {
		t.Fatalf("ParseStandaloneCitations = %+v, %v; want 1 citation", cits, ok)
	}
	c := cits[0]
	if c.DisplayName() != "2026年ChatGPT代充毛利复核.xlsx" {
		t.Fatalf("DisplayName = %q", c.DisplayName())
	}
	if c.ArtifactKind != "workbook" || c.Purpose != "output" {
		t.Fatalf("unexpected metadata: %+v", c)
	}
	if c.IconName() != "chart-bar" {
		t.Fatalf("IconName = %q, want chart-bar", c.IconName())
	}
	if got := c.MetaSummary(); got != "XLSX · outputs/gpt-2026-1228" {
		t.Fatalf("MetaSummary = %q, want %q", got, "XLSX · outputs/gpt-2026-1228")
	}
	dest := c.LinkDest()
	if got, ok := RemoteFileLink("/Users/daodao/work/bihu/bihu_focusbi", dest); !ok || got != c.Path {
		t.Fatalf("RemoteFileLink(%q) = %q, %v; want %q", dest, got, ok, c.Path)
	}
	if rel, ok := LocalFileLink("/Users/daodao/work/bihu/bihu_focusbi", dest); !ok || rel != "outputs/gpt-2026-1228/2026年ChatGPT代充毛利复核.xlsx" {
		t.Fatalf("LocalFileLink(%q) = %q, %v", dest, rel, ok)
	}
}

func TestParseStandaloneCitationsVariants(t *testing.T) {
	multi := "::codex-file-citation[利润复核表]{path=\"/tmp/report (v2).xlsx\" artifact_kind=\"workbook\" purpose=\"output\"}\n" +
		":codex-file-citation{path='src/calc.py'\n  line_range_start=\"42\" line_range_end=\"47\" purpose=\"source\"}"
	cits, ok := ParseStandaloneCitations(multi)
	if !ok || len(cits) != 2 {
		t.Fatalf("ParseStandaloneCitations = %+v, %v; want 2", cits, ok)
	}
	if cits[0].DisplayName() != "利润复核表" {
		t.Fatalf("first DisplayName = %q", cits[0].DisplayName())
	}
	if cits[0].LinkDest() != "file:///tmp/report%20%28v2%29.xlsx" {
		t.Fatalf("first LinkDest = %q", cits[0].LinkDest())
	}
	if cits[1].LineRange != "L42-L47" || cits[1].StartLine() != "42" {
		t.Fatalf("second LineRange = %q start=%q", cits[1].LineRange, cits[1].StartLine())
	}
	if cits[1].LinkDest() != "src/calc.py:42" {
		t.Fatalf("second LinkDest = %q", cits[1].LinkDest())
	}
	if cits[1].IconName() != "code" {
		t.Fatalf("second IconName = %q, want code", cits[1].IconName())
	}
}

func TestFormatCitationsStandaloneInlineAndCode(t *testing.T) {
	input := "修正版 Excel 已完成。\n" +
		":codex-file-citation{path=\"/work/out/report.xlsx\" artifact_kind=\"workbook\" purpose=\"output\"}\n" +
		"详情见:codex-file-citation{path=\"src/calc.py\" line_range=\"L10-L20\" purpose=\"source\"}。\n\n" +
		"- 列表项：:codex-file-citation{path=\"/work/out/summary.pdf\" artifact_kind=\"document\"}\n\n" +
		"行内代码 `:codex-file-citation{path=\"/ignored.txt\"}` 不应转换。\n\n" +
		"```markdown\n:codex-file-citation{path=\"/also-ignored.txt\"}\n```"

	got := FormatCitations(input, false)
	want := "修正版 Excel 已完成。\n\n" +
		":codex-file-citation{path=\"/work/out/report.xlsx\" artifact_kind=\"workbook\" purpose=\"output\"}\n\n" +
		"详情见[calc.py (L10-L20)](src/calc.py:10)。\n\n" +
		"- 列表项：[summary.pdf](file:///work/out/summary.pdf)\n\n" +
		"行内代码 `:codex-file-citation{path=\"/ignored.txt\"}` 不应转换。\n\n" +
		"```markdown\n:codex-file-citation{path=\"/also-ignored.txt\"}\n```"

	if got != want {
		t.Fatalf("FormatCitations mismatch:\ngot:\n%s\n\nwant:\n%s", got, want)
	}

	copied := FormatCitationsForCopy(input)
	wantCopy := "修正版 Excel 已完成。\n" +
		"[report.xlsx](file:///work/out/report.xlsx)\n" +
		"详情见[calc.py (L10-L20)](src/calc.py:10)。\n\n" +
		"- 列表项：[summary.pdf](file:///work/out/summary.pdf)\n\n" +
		"行内代码 `:codex-file-citation{path=\"/ignored.txt\"}` 不应转换。\n\n" +
		"```markdown\n:codex-file-citation{path=\"/also-ignored.txt\"}\n```"
	if copied != wantCopy {
		t.Fatalf("FormatCitationsForCopy mismatch:\ngot:\n%s\n\nwant:\n%s", copied, wantCopy)
	}
}

func TestFormatCitationsStreamingIncomplete(t *testing.T) {
	in := "已完成。\n\n:codex-file-citation{path=\"/work/report.xlsx\""
	if got := FormatCitations(in, true); got != "已完成。\n\n" {
		t.Fatalf("streaming incomplete standalone = %q, want %q", got, "已完成。\n\n")
	}
	if got := FormatCitations(in, false); got != in {
		t.Fatalf("non-streaming incomplete standalone should stay intact, got %q", got)
	}

	inline := "参见 :codex-file-citation{path=\"/work/a"
	if got := FormatCitations(inline, true); got != "参见 " {
		t.Fatalf("streaming incomplete inline = %q, want %q", got, "参见 ")
	}
}

func TestHasTrailingCitationDirective(t *testing.T) {
	if !HasTrailingCitationDirective("完成。\n\n:codex-file-citation{path=\"/a/b.xlsx\" purpose=\"output\"}\n") {
		t.Fatal("expected trailing citation directive to be detected")
	}
	if HasTrailingCitationDirective("完成。\n\n普通文本") {
		t.Fatal("unexpected trailing citation directive on plain text")
	}
}
