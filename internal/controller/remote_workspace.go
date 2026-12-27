package controller

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"miya/internal/agent/integrations"
	"miya/internal/agent/quota"
	"miya/internal/async"
	"miya/internal/fsutil"
	phoneserver "miya/internal/phone/server"
	projectfiles "miya/internal/project/files"
	projectgit "miya/internal/project/git"
	projecticon "miya/internal/project/icon"
	svcproto "miya/internal/service/protocol"
	"miya/internal/thumbnail"
	"miya/internal/usagestats"
)

func (c *Controller) PrepareHost(r svcproto.HostRequest) (async.Reply, error) {
	// Desktop clients have the same authority as a local window. Project
	// operations still bind their root, so an old tab cannot silently follow
	// a different client's selected project.
	if r.Project != "" {
		if !c.hasHostProject(r.Project) {
			return nil, errors.New("Project is not in the server's project list")
		}
	}
	var enabledAgents []string
	var quotaTargets []quota.Target
	if r.Action == "usage" || r.Action == "usage-reset" {
		enabledAgents = c.EnabledAgents()
		quotaTargets = c.quotaTargets()
	}
	return func() (any, error) {
		ctx, cancel := context.WithTimeout(c.Ctx, 20*time.Second)
		defer cancel()
		switch r.Action {
		case "browse":
			root := r.Path
			if root == "" {
				root, _ = os.UserHomeDir()
			}
			if !filepath.IsAbs(root) {
				return nil, errors.New("Enter an absolute path on the server")
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				return nil, err
			}
			out := []svcproto.HostEntry{}
			for _, e := range entries {
				if e.IsDir() {
					out = append(out, svcproto.HostEntry{Name: e.Name(), Path: filepath.Join(root, e.Name()), Dir: true})
				}
			}
			return out, nil
		case "upload":
			return phoneserver.SaveImages(r.Images)
		case "upload-files":
			return phoneserver.SaveDesktopUploads(r.Images)
		case "preview":
			return thumbnail.File(r.Path)
		case "copy-image":
			return thumbnail.Original(r.Path)
		case "usage":
			return integrations.Quotas().ReadTargets(ctx, quotaTargets, r.IncludeUsageAccount, enabledAgents), nil
		case "usage-stats":
			return usagestats.ScanLocal(ctx), nil
		case "usage-reset":
			if r.Reset == nil {
				return nil, errors.New("Confirmed reset operation missing")
			}
			for _, t := range quotaTargets {
				if (r.Reset.ProfileID != "" && t.ProfileID == r.Reset.ProfileID) || (r.Reset.Home != "" && t.Home == r.Reset.Home) {
					return integrations.Quotas().ResetProfile(ctx, t, *r.Reset)
				}
			}
			return integrations.Quotas().Reset(ctx, *r.Reset)
		}
		if r.Project == "" {
			return nil, errors.New("Server project not specified")
		}
		switch r.Action {
		case "create-file":
			return nil, projectfiles.CreateFile(r.Project, r.Path, r.FileName)
		case "project-icon":
			var pixels image.Image
			var template bool
			if graphic := projecticon.Load(ctx, r.Project, r.ProjectName); graphic != nil {
				if r.ProjectIconColor {
					pixels, template = graphic.Image, graphic.Template
				} else if mask := graphic.Mask(); mask != nil {
					pixels = mask
				}
			}
			var output bytes.Buffer
			if pixels != nil {
				if err := png.Encode(&output, pixels); err != nil {
					return nil, err
				}
			}
			if r.ProjectIconColor {
				return svcproto.HostProjectIcon{PNG: output.Bytes(), Template: template}, ctx.Err()
			}
			return output.Bytes(), ctx.Err()
		case "index":
			return projectfiles.IndexProjectFiles(ctx, r.Project)
		case "diff":
			if r.Source < projectgit.SourceUncommitted || r.Source > projectgit.SourceBranch {
				return nil, errors.New("Invalid diff source")
			}
			return projectgit.CollectDiff(ctx, r.Project, r.Source)
		case "git-status":
			return projectgit.CollectRepoStatus(ctx, r.Project)
		case "sides":
			if _, err := projectfiles.ProjectPath(r.Project, r.File.Path); err != nil {
				return nil, err
			}
			old, new := projectgit.FileSides(ctx, r.Project, r.Snapshot, r.File)
			if len(old)+len(new) > 2*projectfiles.MaxEditableFile {
				return nil, errors.New("Diff is too large")
			}
			return svcproto.HostSides{Old: old, New: new}, nil
		}
		path, err := projectfiles.ProjectPath(r.Project, r.Path)
		if err != nil {
			return nil, err
		}
		switch r.Action {
		case "dir":
			entries, err := projectfiles.ReadDirEntries(r.Project, r.Path)
			out := make([]svcproto.HostEntry, 0, len(entries))
			for _, e := range entries {
				out = append(out, svcproto.HostEntry{Name: e.Name, Path: e.Rel, Dir: e.Dir})
			}
			return out, err
		case "read":
			return projectfiles.ReadTextFile(path)
		case "image":
			if projectfiles.ImageFileKind(r.Path) != "bitmap" {
				return nil, errors.New("Not a previewable image")
			}
			return projectfiles.ReadImageFile(path)
		case "write":
			if len(r.Text) > projectfiles.MaxEditableFile || projectfiles.IsBinary([]byte(r.Text)) {
				return nil, errors.New("Unable to save this file")
			}
			return nil, fsutil.WriteFileAtomic(path, func(f *os.File) error { _, err := io.WriteString(f, r.Text); return err })
		}
		return nil, errors.New("Unknown server operation")
	}, nil
}

func (c *Controller) hasHostProject(path string) bool {
	if path == "" {
		return false
	}
	if path == c.Cwd {
		return true
	}
	for _, project := range c.Projects() {
		if project.Path == path {
			return true
		}
	}
	return false
}

func (c *Controller) hostCall(r svcproto.HostRequest, out any) error {
	if !c.RemoteHost() {
		return errors.New("Server disconnected")
	}
	return c.Remote.Call("host", r, out)
}

// Read local attachments before crossing the machine boundary. Server-side
// retry/draft paths are already server paths and must not be re-uploaded.
func (c *Controller) UploadRemoteAttachments(paths []string) ([]string, error) {
	result := append([]string(nil), paths...)
	var local []string
	var positions []int
	for i, path := range paths {
		if strings.HasPrefix(path, "miya-server:") {
			result[i] = strings.TrimPrefix(path, "miya-server:")
			continue
		}
		local, positions = append(local, path), append(positions, i)
	}
	images, err := phoneserver.ReadDesktopUploads(local)
	if err != nil {
		return nil, err
	}
	if len(images) == 0 {
		return result, nil
	}
	var uploaded []string
	if err := c.hostCall(svcproto.HostRequest{Action: "upload-files", Images: images}, &uploaded); err != nil {
		return nil, err
	}
	if len(uploaded) != len(positions) {
		return nil, errors.New("Incomplete server upload result")
	}
	for i, pos := range positions {
		result[pos] = uploaded[i]
	}
	return result, nil
}
