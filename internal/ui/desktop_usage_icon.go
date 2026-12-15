package desktopui

import "embed"

//go:embed assets/tray/*.png
var usageTrayAssets embed.FS

//go:embed assets/tray/miya.png
var miyaTrayIcon []byte

func UsageTrayIconFor(agent string) []byte {
	if supportedUsageAgent(agent) {
		if data, err := usageTrayAssets.ReadFile("assets/tray/" + agent + ".png"); err == nil {
			return data
		}
	}
	return miyaTrayIcon
}
