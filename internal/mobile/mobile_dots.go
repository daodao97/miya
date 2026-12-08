package mobile

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dotGlyphs are 5×7 dot-matrix capitals and digits, a row a string, for
// the composer's effort: what a model thinks with reads as a display's.
var dotGlyphs = map[rune][7]string{
	'A': {".###.", "#...#", "#...#", "#####", "#...#", "#...#", "#...#"},
	'B': {"####.", "#...#", "#...#", "####.", "#...#", "#...#", "####."},
	'C': {".###.", "#...#", "#....", "#....", "#....", "#...#", ".###."},
	'D': {"####.", "#...#", "#...#", "#...#", "#...#", "#...#", "####."},
	'E': {"#####", "#....", "#....", "####.", "#....", "#....", "#####"},
	'F': {"#####", "#....", "#....", "####.", "#....", "#....", "#...."},
	'G': {".###.", "#...#", "#....", "#.###", "#...#", "#...#", ".####"},
	'H': {"#...#", "#...#", "#...#", "#####", "#...#", "#...#", "#...#"},
	'I': {".###.", "..#..", "..#..", "..#..", "..#..", "..#..", ".###."},
	'J': {"..###", "...#.", "...#.", "...#.", "...#.", "#..#.", ".##.."},
	'K': {"#...#", "#..#.", "#.#..", "##...", "#.#..", "#..#.", "#...#"},
	'L': {"#....", "#....", "#....", "#....", "#....", "#....", "#####"},
	'M': {"#...#", "##.##", "#.#.#", "#.#.#", "#...#", "#...#", "#...#"},
	'N': {"#...#", "#...#", "##..#", "#.#.#", "#..##", "#...#", "#...#"},
	'O': {".###.", "#...#", "#...#", "#...#", "#...#", "#...#", ".###."},
	'P': {"####.", "#...#", "#...#", "####.", "#....", "#....", "#...."},
	'Q': {".###.", "#...#", "#...#", "#...#", "#.#.#", "#..#.", ".##.#"},
	'R': {"####.", "#...#", "#...#", "####.", "#.#..", "#..#.", "#...#"},
	'S': {".####", "#....", "#....", ".###.", "....#", "....#", "####."},
	'T': {"#####", "..#..", "..#..", "..#..", "..#..", "..#..", "..#.."},
	'U': {"#...#", "#...#", "#...#", "#...#", "#...#", "#...#", ".###."},
	'V': {"#...#", "#...#", "#...#", "#...#", "#...#", ".#.#.", "..#.."},
	'W': {"#...#", "#...#", "#...#", "#.#.#", "#.#.#", "#.#.#", ".#.#."},
	'X': {"#...#", "#...#", ".#.#.", "..#..", ".#.#.", "#...#", "#...#"},
	'Y': {"#...#", "#...#", ".#.#.", "..#..", "..#..", "..#..", "..#.."},
	'Z': {"#####", "....#", "...#.", "..#..", ".#...", "#....", "#####"},
	'0': {".###.", "#...#", "#..##", "#.#.#", "##..#", "#...#", ".###."},
	'1': {"..#..", ".##..", "..#..", "..#..", "..#..", "..#..", ".###."},
	'2': {".###.", "#...#", "....#", "...#.", "..#..", ".#...", "#####"},
	'3': {"#####", "...#.", "..#..", "...#.", "....#", "#...#", ".###."},
	'4': {"...#.", "..##.", ".#.#.", "#..#.", "#####", "...#.", "...#."},
	'5': {"#####", "#....", "####.", "....#", "....#", "#...#", ".###."},
	'6': {"..##.", ".#...", "#....", "####.", "#...#", "#...#", ".###."},
	'7': {"#####", "....#", "...#.", "..#..", ".#...", ".#...", ".#..."},
	'8': {".###.", "#...#", "#...#", ".###.", "#...#", "#...#", ".###."},
	'9': {".###.", "#...#", "#...#", ".####", "....#", "...#.", ".##.."},
}

// dotWidth is how wide text is in dot-matrix with dots pitch apart: five
// dots a letter and one between letters.
func dotWidth(text string, pitch float32) float32 {
	n := len([]rune(text))
	if n == 0 {
		return 0
	}
	return float32(n*6-1) * pitch
}

// drawDots paints text in dot-matrix from x, y (its top left), each dot
// size wide, pitch from the next. Letters it has no dots for are blank.
func drawDots(p *ui.Painter, text string, x, y, pitch, size float32, color s.Color) {
	for i, r := range []rune(strings.ToUpper(text)) {
		glyph, ok := dotGlyphs[r]
		if !ok {
			continue
		}
		left := x + float32(i*6)*pitch
		for row, line := range glyph {
			for col, on := range line {
				if on == '#' {
					p.Fill(ui.Rect{X: left + float32(col)*pitch, Y: y + float32(row)*pitch, W: size, H: size}, color, size/2)
				}
			}
		}
	}
}

// dotLabel is text set in dot-matrix, sized to it, pitch apart.
func dotLabel(text string, pitch float32, color s.Color) ui.Element {
	size := pitch * 0.72
	return ui.Box().Style(s.Width(dotWidth(text, pitch)), s.Height(7*pitch), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		drawDots(p, text, r.X, r.Y, pitch, size, color)
	})
}

// effortCode is the short capitals an effort reads as in dot-matrix.
func effortCode(effort string) string {
	switch effort {
	case "minimal":
		return "MIN"
	case "medium":
		return "MED"
	case "xhigh":
		return "XHIGH"
	case "":
		return "AUTO"
	}
	return strings.ToUpper(effort)
}
