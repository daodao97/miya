package desktopui

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	projectfiles "miya/internal/project/files"
)

// OpenPathHook opens a local file with the operating system's default app.
// Tests may override it to avoid launching external applications.
var OpenPathHook = func(path string) error {
	return mygo.Shell.OpenPath(path)
}

// RevealPathHook reveals a local file in Finder / the OS file manager.
// Tests may override it to avoid opening external file manager windows.
var RevealPathHook = func(path string) {
	mygo.Shell.ShowItemInFolder(path)
}

// Message file links use the conversation's workspace, just as the agent does.
// Text, Markdown, HTML, and image files inside the workspace open in the files
// surface (preserving unsaved editor content); binary deliverables (such as
// .xlsx/.pdf/.docx) and files outside the workspace open in the OS default app.
func (app *App) OpenMessageLink(link string) bool {
	if _, ok := model.ParseThreadURL(link); ok {
		app.openCollaborationThread(link)
		return true
	}
	cwd := app.C.State().Cwd
	if rel, ok := msgfmt.LocalFileLink(cwd, link); ok {
		abs := filepath.Clean(filepath.Join(cwd, rel))
		if !app.C.RemoteHost() && shouldOpenExternally(rel, abs) {
			go func() {
				if err := OpenPathHook(abs); err != nil {
					app.C.Dispatch(func() {
						app.setNotice(tr("Unable to open this file") + ": " + err.Error())
					})
				}
			}()
			return true
		}
		p := app.Panel()
		app.openSurface(p, SurfaceFiles)
		app.openFile(p.Project, rel)
		return true
	}
	if ui.SafeToOpen(link) {
		go mygo.Shell.OpenExternal(link)
	}
	return true
}

// RevealMessageFile opens the containing folder with the file selected on a
// local desktop host.
func (app *App) RevealMessageFile(link string) {
	if app.C.RemoteHost() {
		return
	}
	cwd := app.C.State().Cwd
	if rel, ok := msgfmt.LocalFileLink(cwd, link); ok {
		abs := filepath.Clean(filepath.Join(cwd, rel))
		go RevealPathHook(abs)
	}
}

func shouldOpenExternally(rel, abs string) bool {
	if !filepath.IsLocal(rel) {
		return true
	}
	if projectfiles.ImageFileKind(rel) != "" {
		return false
	}
	if isExternalDeliverableExt(filepath.Ext(rel)) {
		return true
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return false
	}
	if info.Size() > projectfiles.MaxEditableFile {
		return true
	}
	f, err := os.Open(abs)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := io.ReadFull(f, buf)
	return n > 0 && projectfiles.IsBinary(buf[:n])
}

func isExternalDeliverableExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".xlsx", ".xls", ".xlsm", ".xlsb", ".ods", ".numbers",
		".pdf", ".doc", ".docx", ".pages", ".ppt", ".pptx", ".key", ".odt", ".odp", ".rtf", ".epub",
		".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar", ".dmg", ".pkg",
		".mp3", ".wav", ".m4a", ".aac", ".flac", ".ogg",
		".mp4", ".mov", ".m4v", ".mkv", ".webm", ".avi",
		".parquet", ".feather", ".arrow", ".sqlite", ".db",
		".psd", ".ai", ".fig", ".sketch", ".wasm", ".exe", ".dll", ".so", ".dylib":
		return true
	}
	return false
}
