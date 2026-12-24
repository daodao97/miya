package mobile

import (
	"math"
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

// drawDots paints a 5×7 matrix at (x, y) with independent column and row spacing.
func drawDots(p *ui.Painter, text string, x, y, dx, dy float32, color s.Color) {
	w, h := dx*0.72, dy*0.72
	for i, r := range []rune(strings.ToUpper(text)) {
		glyph, ok := dotGlyphs[r]
		if !ok {
			continue
		}
		left := x + float32(i*6)*dx
		for row, line := range glyph {
			for col, on := range line {
				if on == '#' {
					p.Fill(ui.Rect{X: left + float32(col)*dx, Y: y + float32(row)*dy, W: w, H: h}, color, w/2)
				}
			}
		}
	}
}

// Condense long labels horizontally first. Limit the aspect ratio so the
// dots still read as letters in the narrower slider column.
func dotLabel(text string, pitch, maxWidth float32, color s.Color) ui.Element {
	columns := dotWidth(text, 1)
	width := min(columns*pitch, maxWidth)
	dx := width / max(1, columns)
	dy := min(pitch, 1.7*dx)
	return ui.Box().Style(s.Width(width), s.Height(7*dy), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		drawDots(p, text, r.X, r.Y, dx, dy, color)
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

// dotHash is a fixed pseudo-random value in [0, 1) for a cell.
func dotHash(col, row int, salt uint32) float32 {
	h := uint32(col)*374761393 + uint32(row)*668265263 + salt*2246822519
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float32(h&0xffffff) / float32(0x1000000)
}

// effortSpeed is how fast the effort bar's dots flow at pos, in points a
// second: each level up about 2.6 times as fast as the one before.
func effortSpeed(pos float64) float64 { return 9 * math.Pow(2.6, pos) }

// effortHeadInset curves the leading edge of the effort flow into a
// semicircle matching the composer's capsule end, so outer rows pull back
// smoothly instead of ending in a flat vertical wall.
func effortHeadInset(r ui.Rect, rowCenterY float32) float32 {
	radius := float64(r.H) / 2
	if radius <= 0 {
		return 0
	}
	dy := math.Abs(float64(rowCenterY - (r.Y + r.H/2)))
	if dy >= radius {
		return float32(radius)
	}
	return float32(radius - math.Sqrt(radius*radius-dy*dy))
}

// drawEffortFlow paints the effort bar's track in r: dots flowing to the
// right up to pos, a level of levels or between two as a finger drags it,
// more of them, faster and longer the higher it is; the levels past it are
// small dots. travel is how far the dots have flowed, t the time in
// seconds for their flicker, both still where the desktop asks for less
// motion.
func drawEffortFlow(p *ui.Painter, r ui.Rect, pos float64, levels int, travel, t float64, ink, faint s.Color) {
	if levels < 1 {
		return
	}
	// Fine grain, as a display's: thin rows of dots, each a dash at
	// higher levels, of many lengths and shades.
	const rows = 13
	pitch := r.H / (rows + 1)
	size := pitch * 0.56
	step := r.W / float32(levels)
	head := r.X + step*(float32(pos)+0.5)
	if pos >= float64(levels)-1.01 {
		// The highest level runs the flow to the end of the track.
		head = r.X + r.W
	}
	share := math.Max(0, (pos+1)/float64(levels))
	shift := float32(math.Mod(travel, float64(pitch)))
	base := int(math.Floor(travel / float64(pitch)))
	top := r.Y + (r.H-float32(rows-1)*pitch-size)/2
	var rowHeads [rows]float32
	for row := 0; row < rows; row++ {
		rowY := top + float32(row)*pitch + size/2
		rowHeads[row] = head - effortHeadInset(r, rowY)
	}
	for k := -1; float32(k)*pitch < head-r.X+pitch; k++ {
		x := r.X + float32(k)*pitch + shift
		if x < r.X || x > head {
			continue
		}
		col := k - base
		for row := 0; row < rows; row++ {
			rowHead := rowHeads[row]
			if rowHead <= r.X || x >= rowHead {
				continue
			}
			// Dense at the curved head, thinning behind it: a narrow comet low,
			// the whole track high.
			along := float64((x - r.X) / max(rowHead-r.X, 1))
			density := float32(math.Pow(along, 1.4/(0.2+share)))
			if dotHash(col, row, 1) >= density {
				continue
			}
			flicker := dotHash(col, row, 2)
			glow := float32(0.15 + 0.85*math.Abs(math.Sin(float64(flicker)*9+t*(1+2*share))))
			c := faint.Mix(ink, glow)
			// A dash of one to a few dots, longer the higher the level.
			w := size
			if n := dotHash(col, row, 3); n < float32(share*share) {
				w = size + pitch*float32(1+int(dotHash(col, row, 4)*float32(1+5*share)))
			}
			w = min(w, rowHead-x)
			if w <= 0 {
				continue
			}
			h := min(size, w)
			y := top + float32(row)*pitch + (size-h)/2
			p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, c, h/2)
		}
	}
	// The levels past the head, where the flow would go.
	mark := size * 2.2
	for i := int(math.Floor(pos+0.5)) + 1; i < levels; i++ {
		cx := r.X + step*(float32(i)+0.5)
		p.Fill(ui.Rect{X: cx - mark/2, Y: r.Y + r.H/2 - mark/2, W: mark, H: mark}, faint, mark/2)
	}
}
