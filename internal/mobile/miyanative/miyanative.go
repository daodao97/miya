// Package miyanative is Miya's own native code on phones, as a MyGo plugin
// (mygo-plugin.json): the sheet that shows a desktop's project files and web
// services on iOS, and the entitlements the app signs with.
package miyanative

import (
	"context"
	"encoding/base64"
	"errors"
	"sync/atomic"

	"github.com/egoist/mygo"
)

const pluginID = "miya"

// ErrICloudNotFound reports that no synchronized Keychain item exists yet.
var ErrICloudNotFound = errors.New("miyanative: iCloud secret not found")

var ids atomic.Int64

// AttachmentThumbnail decodes a local image using iOS ImageIO, including
// HEIF images whose original file is kept for sending.
func AttachmentThumbnail(ctx context.Context, path string, pixels int) ([]byte, error) {
	p := mygo.Native(pluginID)
	if !p.Available() {
		return nil, errors.ErrUnsupported
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := p.Call(ctx, "attachmentThumbnail", map[string]any{"path": path, "pixels": pixels}, &res); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.Data)
}

// OpenFiles shows rawURL, the phone's file proxy, in a sheet with a web view
// that downloads, previews and shares files, and returns as the user closes
// it or ctx ends. It reports errors.ErrUnsupported where the app has no such
// sheet (Android, desktops): show the page in the browser there.
func OpenFiles(ctx context.Context, rawURL string) error {
	p := mygo.Native(pluginID)
	if !p.Available() {
		return errors.ErrUnsupported
	}
	id := ids.Add(1)
	err := p.Call(ctx, "openFiles", map[string]any{"id": id, "url": rawURL}, nil)
	if ctx.Err() != nil {
		go p.Call(context.Background(), "closeFiles", map[string]any{"id": id}, nil)
		return ctx.Err()
	}
	var n *mygo.NativeError
	if errors.As(err, &n) && (n.Code == "NoPlugin" || n.Code == "NoMethod") {
		return errors.ErrUnsupported
	}
	return err
}

// ReadICloudSecret reads a synchronizable Data Protection Keychain item on iOS.
func ReadICloudSecret(ctx context.Context, service, account, accessGroup string) ([]byte, error) {
	p := mygo.Native(pluginID)
	if !p.Available() {
		return nil, errors.ErrUnsupported
	}
	var res struct {
		Data string `json:"data"`
	}
	err := p.Call(ctx, "icloudRead", map[string]any{
		"service":     service,
		"account":     account,
		"accessGroup": accessGroup,
	}, &res)
	if err != nil {
		var n *mygo.NativeError
		if errors.As(err, &n) {
			switch n.Code {
			case "NotFound":
				return nil, ErrICloudNotFound
			case "NoPlugin", "NoMethod", "MissingEntitlement":
				return nil, errors.ErrUnsupported
			}
		}
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.Data)
}

// WriteICloudSecret writes a synchronizable Data Protection Keychain item on iOS.
func WriteICloudSecret(ctx context.Context, service, account, accessGroup string, data []byte) error {
	p := mygo.Native(pluginID)
	if !p.Available() {
		return errors.ErrUnsupported
	}
	err := p.Call(ctx, "icloudWrite", map[string]any{
		"service":     service,
		"account":     account,
		"accessGroup": accessGroup,
		"data":        base64.StdEncoding.EncodeToString(data),
	}, nil)
	if err != nil {
		var n *mygo.NativeError
		if errors.As(err, &n) && (n.Code == "NoPlugin" || n.Code == "NoMethod" || n.Code == "MissingEntitlement") {
			return errors.ErrUnsupported
		}
		return err
	}
	return nil
}
