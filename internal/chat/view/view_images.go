package view

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	mobileui "github.com/egoist/mygo/ui/mobile"

	"miya/internal/widgets"
)

func (app *View) imageThumbnail(c *ui.Context, src string) {
	load := app.ImagePreview
	if load == nil {
		load = widgets.CachedImage
	}
	label := tr("Image preview")
	if img := load(src); img != nil {
		button := ui.ButtonBase(c).Size(80, 80).Radius(8).Clip().Role(ui.RoleButton).Cursor(ui.CursorPointer).Label(label).Tooltip(label)
		button.Children(func() {
			ui.Image(c, img).Size(80, 80).Fit(ui.Cover)
		})
		if button.Clicked() {
			app.previewImage = img
			app.previewZoom.Reset()
		}
		return
	}
	icon := "file"
	if videoName(src) {
		icon, label = "player-play", tr("Video")
	}
	ui.Box(c).Size(80, 80).Radius(8).Background(widgets.Bubble).Label(label).Center().Children(func() {
		widgets.Icon(c, icon, 24, widgets.Muted)
	})
}

func (app *View) imageDialog(c *ui.Context) {
	const margin, closeSize, gap = 16, 44, 8
	top, right, bottom, left := c.SafeArea()
	bounds := c.Root().Bounds()
	maxWidth := max(0, bounds.W-left-right-2*margin)
	maxHeight := max(0, bounds.H-top-bottom-2*margin-closeSize-gap)
	img := app.previewImage
	w, h := ui.ImageSize(img)
	scale := min(maxWidth/max(w, 1), maxHeight/max(h, 1))

	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		// The picture settles in from a little smaller as the backdrop
		// darkens, and both fade away as it closes.
		widgets.DialogMotion(c, backdrop, panel)
		backdrop.Background(ui.RGBA(0, 0, 0, 0.85)).Padding(top+margin, right+margin, bottom+margin, left+margin)
		panel.Column().AlignItems(ui.End).Gap(gap).Label(tr("Image preview"))
		label := tr("Close")
		closeButton := widgets.Quiet(c.Key("close")).Size(closeSize, closeSize).PaddingX(0).Justify(ui.Center).
			Radius(closeSize / 2).Background(ui.RGBA(255, 255, 255, 0.18)).Role(ui.RoleButton).Label(label).Tooltip(label).AutoFocus()
		closeButton.Children(func() { widgets.Icon(c, "x", 20, ui.RGB(255, 255, 255)) })
		if closeButton.Clicked() {
			open = false
			c.After(0)
		}
		if app.Mobile {
			mobileui.Zoomable(c.Key("zoom"), &app.previewZoom, mobileui.ZoomOptions{Min: 1, Max: 4, DoubleTap: 2.5}, func() {
				ui.Image(c.Key("image"), img).Size(w*scale, h*scale).Fit(ui.Contain).Label(tr("Image preview"))
			}).Size(w*scale, h*scale)
		} else {
			ui.Image(c.Key("image"), img).Size(w*scale, h*scale).Fit(ui.Contain).Label(tr("Image preview"))
		}
	})
	if !open {
		app.previewImage = nil
		app.previewZoom.Reset()
	}
}

// videoName reports whether src names a video, which shows as a mark.
func videoName(src string) bool {
	switch strings.ToLower(filepath.Ext(src)) {
	case ".mp4", ".mov", ".m4v":
		return true
	}
	return false
}
