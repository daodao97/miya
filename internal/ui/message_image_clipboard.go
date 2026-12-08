package desktopui

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"strings"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	svcproto "miya/internal/service/protocol"
	"miya/internal/widgets"
)

func (app *App) copyMessageImage(c *ui.Context, source string, preview ui.ImageSource) {
	read := widgets.ReadImageBytes
	if app.C.RemoteHost() && !strings.HasPrefix(source, "data:") {
		client := app.C.State().Remote
		read = func(path string) ([]byte, error) {
			var data []byte
			err := client.Call("host", svcproto.HostRequest{Action: "copy-image", Path: path}, &data)
			return data, err
		}
	}
	dark := c.Theme().Dark
	go func() {
		data, err := imageClipboardPNG(source, preview, dark, read)
		c.Post(func() {
			if err != nil {
				app.setNotice(tr("Copy failed"))
				return
			}
			c.Clipboard().SetData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))
		})
	}()
}

func imageClipboardPNG(source string, preview ui.ImageSource, dark bool, read func(string) ([]byte, error)) ([]byte, error) {
	var pixels image.Image
	if svg, ok := preview.(*ui.SVG); ok {
		w, h := svg.Size()
		if w <= 0 || h <= 0 || float64(w)*float64(h) > 64_000_000 {
			return nil, errors.New("invalid image size")
		}
		pixels = svg.WithDark(dark).Image(max(1, int(w)), max(1, int(h)), nil)
	} else {
		data, err := read(widgets.ImageSourcePath(source))
		if err != nil {
			return nil, err
		}
		reader := bytes.NewReader(data)
		config, format, err := image.DecodeConfig(reader)
		if err != nil {
			return nil, err
		}
		if format == "png" {
			return data, nil
		}
		if int64(config.Width)*int64(config.Height) > 64_000_000 {
			return nil, errors.New("invalid image size")
		}
		reader.Reset(data)
		pixels, _, err = image.Decode(reader)
		if err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	err := png.Encode(&out, pixels)
	return out.Bytes(), err
}
