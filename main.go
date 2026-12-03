package main

import (
	"os"
	"runtime"

	"miya/internal/agent/integrations"
	"miya/internal/chromecookiesync"
	"miya/internal/controller"
	"miya/internal/mobile"
	desktopui "miya/internal/ui"
)

func main() {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		mobile.MobileEntry()
		return
	}
	if runtime.GOOS == "darwin" && len(os.Args) > 1 && os.Args[1] == "-chrome-cookie-native" {
		if len(os.Args) > 2 {
			chromecookiesync.RunNativeHost(os.Args[2], os.Stdin, os.Stdout)
		}
		return
	}
	if controller.RunCommands() {
		return
	}
	desktopui.DesktopMain()
}

func init() {
	desktopui.ConfigureEnvironment(desktopui.Environment{
		Quotas:          integrations.Quotas,
		NewWindow:       func() desktopui.Host { return controller.NewWindowController() },
		NewLocal:        func() desktopui.Host { return controller.NewLocalWindowController() },
		NewMirror:       func() desktopui.Host { return controller.NewMirrorController() },
		LocalConnection: controller.LocalWindowConnection,
	})
}
