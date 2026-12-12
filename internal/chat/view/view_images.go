package view

import (
	"context"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mobileui "github.com/egoist/mygo/ui/mobile"

	"miya/internal/widgets"
)

func drawImageSource(src ui.ImageSource) *ui.ImageElement {
	switch img := src.(type) {
	case *ui.Bitmap:
		return ui.Image(img)
	case *ui.SVG:
		return ui.Image(img)
	default:
		return nil
	}
}

// FileImagePreview loads a message thumbnail off the UI thread. The
// reactive source can change when a remote thumbnail arrives on the phone.
func FileImagePreview(path func() string) func() ui.ImageSource {
	return ui.NewAsync(path, func(_ context.Context, path string) (ui.ImageSource, error) {
		if path == "" {
			return nil, nil
		}
		img, _ := widgets.LoadImage(path)
		return img, nil
	}).Get
}

func (app *View) imageThumbnail(src string) {
	var image func() ui.ImageSource
	if app.ImagePreview == nil {
		image = FileImagePreview(func() string { return src })
	} else {
		image = app.ImagePreview(src)
	}
	label := tr("Image preview")
	placeholder := func() {
		icon, name := "file", label
		if videoName(src) {
			icon, name = "player-play", tr("Video")
		}
		ui.Box().Style(s.Width(80), s.Height(80), s.Radius(8), s.Background(widgets.Bubble), s.Align(s.Center), s.Justify(s.Center)).Label(name).Children(func() {
			widgets.Icon(icon, 24, widgets.Muted)
		})
	}
	ui.Loading(placeholder, func() {
		// A remote thumbnail can resolve to nil before the file arrives.
		// Track the source directly so nil never becomes a pointer key.
		ui.Dynamic(func() {
			img := image()
			if img == nil {
				placeholder()
				return
			}
			button := ui.ButtonBase().Style(s.Width(80), s.Height(80), s.Radius(8), s.Overflow(s.Clip), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(label).Tooltip(label)
			button.Children(func() {
				if el := drawImageSource(img); el != nil {
					el.Fit(ui.Cover).Style(s.Width(80), s.Height(80))
				}
			})
			button.OnClick(func() { app.setPreviewImage(img) })
			app.imageContextMenu(button, src, img)
		})
	})
}

func (app *View) imageDialog() {
	c := ui.Current()
	const margin, closeSize, gap = 16, 44, 8
	open := ui.NewSignal(false)
	imgSig := app.sigPreviewImage()
	zoomSig := app.sigPreviewZoom()
	ui.Watch(imgSig.Get, func(img, _ ui.ImageSource) {
		open.Set(img != nil)
	})
	ui.Watch(open.Get, func(isOpen, _ bool) {
		if !isOpen && imgSig.Peek() != nil {
			app.previewImage = nil
			imgSig.Set(nil)
			zoomSig.Set(mobileui.Zoom{})
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		img := imgSig.Peek()
		if img == nil {
			return
		}
		w, h := ui.ImageSize(img)
		size := func() (float32, float32) {
			insets := c.SafeArea().Get()
			win := c.Size().Get()
			maxW := max(0, win.Width-insets.Left-insets.Right-2*margin)
			maxH := max(0, win.Height-insets.Top-insets.Bottom-2*margin-closeSize-gap)
			scale := min(maxW/max(w, 1), maxH/max(h, 1))
			return w * scale, h * scale
		}
		widgets.DialogMotion(backdrop, panel)
		backdrop.Style(
			s.Background(s.RGBA(0, 0, 0, 0.85)),
			s.Dynamic(func() s.Attr {
				insets := c.SafeArea().Get()
				return s.Padding(insets.Top+margin, insets.Right+margin, insets.Bottom+margin, insets.Left+margin)
			}),
		)
		panel.Style(s.Direction(s.Vertical), s.Align(s.End), s.Gap(gap)).Label(tr("Image preview"))
		label := tr("Close")
		closeButton := widgets.Quiet().Key("close").Style(
			s.Width(closeSize), s.Height(closeSize), s.Padding(0, 0), s.Justify(s.Center),
			s.Radius(closeSize/2), s.Background(s.RGBA(255, 255, 255, 0.18)),
		).Role(ui.RoleButton).Label(label).Tooltip(label)
		closeButton.Children(func() { widgets.Icon("x", 20, s.RGB(255, 255, 255)) })
		closeButton.OnClick(func() {
			open.Set(false)
		})
		imgStyle := s.Dynamic(func() s.Attr {
			iw, ih := size()
			return s.Of(s.Width(iw), s.Height(ih))
		})
		if app.Mobile {
			mobileui.Zoomable(zoomSig, mobileui.ZoomOptions{Min: 1, Max: 4, DoubleTap: 2.5}, func() {
				drawImageSource(img).Fit(ui.Contain).Key("image").Style(imgStyle).Label(tr("Image preview"))
			}).Key("zoom").Style(imgStyle)
		} else {
			drawImageSource(img).Fit(ui.Contain).Key("image").Style(imgStyle).Label(tr("Image preview"))
		}
	})
}

// videoName reports whether src names a video, which shows as a mark.
func videoName(src string) bool {
	switch strings.ToLower(filepath.Ext(src)) {
	case ".mp4", ".mov", ".m4v":
		return true
	}
	return false
}
