package desktopui

import (
	"github.com/egoist/mygo"

	"miya/internal/uiruntime"
)

func (app *App) hasNativeWindow() bool {
	if app == nil || app.Mobile {
		return false
	}
	w := app.hostWindow()
	return w != nil && !w.IsDestroyed()
}

// confirmDestructive presents a native OS destructive confirmation alert on
// desktop (with a red destructive button, no Enter default, and Escape cancel).
// In headless tests where no OS window is attached, it runs onConfirm directly
// unless confirmPrompt is installed to inspect the request.
func (app *App) confirmDestructive(title, message, confirmLabel string, onConfirm func()) {
	if onConfirm == nil {
		return
	}
	if app.confirmPrompt != nil {
		app.confirmPrompt(title, message, confirmLabel, onConfirm)
		return
	}
	parent := app.hostWindow()
	if app.Mobile || parent == nil || parent.IsDestroyed() {
		onConfirm()
		app.Bump()
		return
	}
	if confirmLabel == "" {
		confirmLabel = tr("Delete")
	}
	uiruntime.GoAsync(func() {
		choice, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:             parent,
			Type:               mygo.MessageWarning,
			Title:              title,
			Message:            message,
			Buttons:            []string{confirmLabel, tr("Cancel")},
			DefaultButton:      -1,
			CancelButton:       1,
			DestructiveButtons: []int{0},
		})
		if err != nil || choice.Button != 0 {
			return
		}
		app.C.Dispatch(func() {
			onConfirm()
			app.Bump()
		})
	})
}
