package desktopui

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	qrcode "github.com/skip2/go-qrcode"

	"miya/internal/widgets"
)

// phoneSettings shows the QR code a phone scans to watch this desktop. With
// the background service, the service serves phones and this window shows
// its status and forwards the actions.
func (app *App) phoneSettings() {
	c := ui.Current()
	st, act, ok := app.C.PhoneControls()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !ok {
		// Phones talk to the background service; without it, say so rather
		// than leave the page blank.
		ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
			widgets.SettingsHeader(tr("Mobile connections"), "", nil)
			widgets.SettingsCard().Style(s.Align(s.Center)).Style(s.Padding(32, 20)).Style(s.Gap(10)).Children(func() {
				widgets.Icon("device-mobile", 28, widgets.Faint)
				ui.Text(tr("Miya background service is not running. Open Miya first.")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			})
		})
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
		help := tr("Scan with the Miya mobile app to continue conversations and handle approvals. Settings cannot be changed from your phone. Connections use Tailcat end-to-end encryption.")
		if app.C.RemoteHost() {
			help = tr("Scan the server's QR code with Miya on your phone. Desktop and mobile share the server's projects and conversations. Connections use Tailcat end-to-end encryption.")
		}
		widgets.SettingsHeader(tr("Mobile connections"), help, nil)
		widgets.SettingsCard().Style(s.Padding(20)).Style(s.Gap(14)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case st.Busy:
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Spinner()
					widgets.MutedText(tr("Enabling mobile connections…"))
				})
			case st.Link == "":
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(16)).Children(func() {
					widgets.SettingLabel(tr("Disabled"), tr("Enable to generate a QR code, then scan it with your phone.")).Style(s.Grow(1))
					ui.PrimaryButton(tr("Enable mobile connections")).Key("phone-start").OnClick(func() {
						defer app.Bump()
						act("start")
					})
				})
			default:
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(24)).Children(func() {
					if qr := phoneQR(st.Link); len(qr) > 0 {
						// A QR code reads on white in either theme.
						ui.Box().Key("phone-qr-frame").Style(s.NoShrink(true), s.Padding(10), s.Background(s.Hex("#ffffff")), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12)).Children(func() {
							ui.Box().Key("phone-qr").Label(tr("Mobile connection QR code")).Style(s.Width(200), s.Height(200), s.Background(s.Hex("#ffffff"))).Draw(func(painter *ui.Painter, r ui.Rect) { paintQR(painter, r, qr) })
						})
					}
					ui.Column().Style(s.Grow(1), s.Basis(240), s.MinWidth(0), s.Gap(14)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							dot, status := widgets.Muted, tr("Waiting for your phone to scan…")
							if st.Peers > 0 {
								dot, status = widgets.Added, fmt.Sprintf(tr("%d phones connected"), st.Peers)
							}
							ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(dot), s.NoShrink(true))
							ui.Text(status).Style(s.FontSize(14), s.FontWeight(500))
						})
						access := tr("The connection code grants viewing access. Keep it private. Resetting requires your phone to scan again.")
						if app.C.RemoteHost() {
							access = tr("The server connection code lets desktop clients act as the server account. Share only with trusted devices. Resetting requires all devices to reconnect.")
						}
						ui.Text(access).Style(s.TextColor(widgets.Muted), s.FontSize(12), s.LineHeight(1.5))
						ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
							// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
							widgets.SmallButton(tr("Copy connection code"), false).Key("phone-copy").OnClick(func() {
								defer app.Bump()
								c.WriteClipboard(st.Link)
							})
							widgets.SmallButton(tr("Reset QR code"), false).Key("phone-reset").OnClick(func() {
								defer app.Bump()
								act("reset")
							})
							widgets.SmallButton(tr("Close"), false).Key("phone-stop").Style(s.TextColor(widgets.Danger)).OnClick(func() {
								defer app.Bump()
								act("stop")
							})
						})
					})
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Message != "" {
				ui.Text(st.Message).Style(s.TextColor(widgets.Danger), s.FontSize(12))
			}
		})
	})
}

// phoneQR encodes the link once, not on every frame.
var qrCache struct {
	link string
	qr   [][]bool
}

func phoneQR(link string) [][]bool {
	if link == "" {
		return nil
	}
	if qrCache.link != link {
		qrCache.link, qrCache.qr = link, nil
		if code, err := qrcode.New(link, qrcode.Medium); err == nil {
			qrCache.qr = code.Bitmap()
		}
	}
	return qrCache.qr
}

func paintQR(p *ui.Painter, r ui.Rect, code [][]bool) {
	if len(code) == 0 {
		return
	}
	p.Fill(r, s.Hex("#ffffff"), 0)
	size := float32(math.Floor(float64(min(r.W, r.H)*p.Scale()/float32(len(code))))) / p.Scale()
	x, y := r.X+(r.W-size*float32(len(code)))/2, r.Y+(r.H-size*float32(len(code)))/2
	for row, cells := range code {
		for col, on := range cells {
			if on {
				p.Fill(ui.Rect{X: x + float32(col)*size, Y: y + float32(row)*size, W: size, H: size}, s.Hex("#000000"), 0)
			}
		}
	}
}
