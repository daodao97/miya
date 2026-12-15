package mobile

import "github.com/egoist/mygo/ui"

// The hotspot stays at the input coordinates. Use a fixed light/dark pair:
// the remote content can have either appearance regardless of the phone.
func drawDesktopCursor(painter *ui.Painter, shape string, x, y float32) {
	ink, outline := LightPalette.ink, LightPalette.Bg
	path := new(ui.Path)
	switch shape {
	case "text":
		path.MoveTo(x-4, y-9).LineTo(x+4, y-9).
			MoveTo(x, y-9).LineTo(x, y+9).
			MoveTo(x-4, y+9).LineTo(x+4, y+9)
	case "crosshair":
		path.MoveTo(x-10, y).LineTo(x+10, y).
			MoveTo(x, y-10).LineTo(x, y+10)
	case "resize-horizontal":
		path.MoveTo(x-10, y).LineTo(x+10, y).
			MoveTo(x-6, y-4).LineTo(x-10, y).LineTo(x-6, y+4).
			MoveTo(x+6, y-4).LineTo(x+10, y).LineTo(x+6, y+4)
	case "resize-vertical":
		path.MoveTo(x, y-10).LineTo(x, y+10).
			MoveTo(x-4, y-6).LineTo(x, y-10).LineTo(x+4, y-6).
			MoveTo(x-4, y+6).LineTo(x, y+10).LineTo(x+4, y+6)
	case "pointer":
		path.MoveTo(x-2, y+11).LineTo(x-2, y+2).
			QuadTo(x, y-2, x+2, y+2).LineTo(x+2, y+8).
			QuadTo(x+4, y+5, x+6, y+8).
			QuadTo(x+8, y+6, x+10, y+9).
			QuadTo(x+14, y+8, x+13, y+14).
			LineTo(x+11, y+21).LineTo(x, y+21).LineTo(x-7, y+12).
			QuadTo(x-8, y+8, x-2, y+11).Close()
		painter.FillPath(path, outline)
		painter.StrokePath(path, 1.6, ink)
		return
	default:
		path.MoveTo(x, y).LineTo(x, y+17).LineTo(x+4.2, y+13.2).
			LineTo(x+7.4, y+19.4).LineTo(x+9.8, y+18.2).
			LineTo(x+6.6, y+12.2).LineTo(x+12.2, y+12.2).Close()
		painter.FillPath(path, ink)
		painter.StrokePath(path, 1.8, outline)
		return
	}
	painter.StrokePath(path, 4, outline)
	painter.StrokePath(path, 2, ink)
}
