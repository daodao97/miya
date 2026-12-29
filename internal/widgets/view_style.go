package widgets

import (
	"container/list"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/uiruntime"
)

//go:embed assets/icons/*.svg
var icons embed.FS

var Canvas = style.LightDark(DesktopLight.Canvas, DesktopDark.Canvas)

var Side = style.LightDark(DesktopLight.side, DesktopDark.side)

var Panel = style.LightDark(DesktopLight.panel, DesktopDark.panel)

var Ink = style.LightDark(DesktopLight.Ink, DesktopDark.Ink)

var Muted = style.LightDark(DesktopLight.Muted, DesktopDark.Muted)

var Line = style.LightDark(DesktopLight.Line, DesktopDark.Line)

var Hover = style.LightDark(DesktopLight.Hover, DesktopDark.Hover)

var Chosen = style.LightDark(DesktopLight.chosen, DesktopDark.chosen)

var Bubble = style.LightDark(DesktopLight.bubble, DesktopDark.bubble)

var Danger = style.LightDark(DesktopLight.Danger, DesktopDark.Danger)

var Failed = style.LightDark(DesktopLight.failed, DesktopDark.failed)

var Added = style.LightDark(DesktopLight.added, DesktopDark.added)

var Hunk = style.LightDark(DesktopLight.hunk, DesktopDark.hunk)

var CodeBg = style.LightDark(DesktopLight.codeBg, DesktopDark.codeBg)

var CodeInk = style.LightDark(DesktopLight.codeInk, DesktopDark.codeInk)

var Shadow = style.LightDark(DesktopLight.shadow, DesktopDark.shadow)

var MonoFont = defaultMonoFont()

func defaultMonoFont() string {
	if runtime.GOOS == "darwin" {
		return "SF Mono"
	}
	return "Menlo"
}

func AppTheme() *ui.Theme { return ApplyDesktopPalette(false) }

var iconMu sync.Mutex

var iconCache = map[string]*ui.SVG{}

// svgIcon parses an embedded Tabler icon once. Icons take the text color.
func svgIcon(name string) *ui.SVG {
	iconMu.Lock()
	defer iconMu.Unlock()
	if s, ok := iconCache[name]; ok {
		return s
	}
	data, err := icons.ReadFile("assets/icons/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	s := ui.MustParseSVG(data)
	iconCache[name] = s
	return s
}

// IconSVG is the icon of name, for a Painter to draw.
func IconSVG(name string) *ui.SVG { return svgIcon(name) }

func Icon(name string, size float32, color style.Color) ui.Element {
	return ui.Icon(svgIcon(name)).Style(style.FontSize(size), style.TextColor(color), style.NoShrink(true))
}

// agentImages keeps the decoded bitmap icons of agents, by agent ID.
var agentImages sync.Map

// agentIcon draws the icon an agent's adapter describes.
func AgentIcon(agent string, size float32) {
	spec := AgentSpec(agent)
	if spec.SVG != "" {
		Icon(spec.SVG, size, style.Hex(spec.Color))
		return
	}
	src, ok := agentImages.Load(agent)
	if !ok {
		img, err := ui.DecodeImage(spec.PNG)
		if err != nil {
			return
		}
		src, _ = agentImages.LoadOrStore(agent, img)
	}
	switch img := src.(type) {
	case *ui.Bitmap:
		ui.Image(img).Style(style.Width(size), style.Height(size), style.NoShrink(true))
	case *ui.SVG:
		ui.Image(img).Style(style.Width(size), style.Height(size), style.NoShrink(true))
	}
}

// Quiet is the app's borderless button: transparent until hovered or pressed.
func Quiet() ui.Element {
	return ui.ButtonBase().Style(
		style.Direction(style.Horizontal),
		style.Align(style.Center),
		style.Justify(style.Start),
		style.Gap(8),
		style.Height(32),
		style.Padding(0, 9, 0, 9),
		style.Radius(7),
		style.TextColor(Ink),
		style.FontSize(12),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Background(Hover)),
		style.Pressed(style.Background(Pressed)),
		style.Disabled(style.Background(style.Transparent)),
	)
}

// ToolButton is a square icon button with a tooltip naming it.
func ToolButton(name, label string) ui.Element {
	return Quiet().Style(style.Width(32), style.Justify(style.Center), style.Padding(0, 0, 0, 0), HoverColors).Label(label).Tooltip(label).Children(func() {
		Icon(name, 17, Muted)
	})
}

func PopupPanel(panel ui.Element, width float32) {
	panel.Style(
		style.Width(width),
		style.Padding(14),
		style.Gap(10),
		style.Background(Canvas),
		style.BorderWidth(1),
		style.BorderColor(Border),
		style.Radius(12),
		style.Shadow(style.BoxShadow{Y: 8, Blur: 24, Color: Shadow}),
		style.Margin(8, 0, 0, 0),
	)
}

func MutedText(s string) ui.Element {
	return ui.Text(s).Style(style.TextColor(Muted), style.FontSize(12))
}

const (
	maxImageCacheEntries = 256
	imageFailureTTL      = 30 * time.Second
)

var ImageMu sync.Mutex

// ImageCache holds decoded images keyed by normalized source key (file paths
// as-is; data: URIs hashed via SHA-256). Bounded by maxImageCacheEntries via
// LRU eviction; kept exported for test cache invalidation under ImageMu.
var (
	ImageCache    = map[string]ui.ImageSource{}
	imageLRU      = list.New()
	imageLRUIndex = map[string]*list.Element{}
	imageFailures = map[string]time.Time{}
	imageLoading  = map[string]bool{}
)

func imageCacheKey(src string) string {
	if strings.HasPrefix(src, "data:") {
		sum := sha256.Sum256([]byte(src))
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	return src
}

func getImageLocked(key string) (ui.ImageSource, bool) {
	img, ok := ImageCache[key]
	if !ok {
		if el, has := imageLRUIndex[key]; has {
			imageLRU.Remove(el)
			delete(imageLRUIndex, key)
		}
		return nil, false
	}
	if el, has := imageLRUIndex[key]; has {
		imageLRU.MoveToFront(el)
	} else {
		imageLRUIndex[key] = imageLRU.PushFront(key)
	}
	return img, true
}

func putImageLocked(key string, img ui.ImageSource) {
	if img == nil {
		return
	}
	delete(imageFailures, key)
	ImageCache[key] = img
	if el, has := imageLRUIndex[key]; has {
		imageLRU.MoveToFront(el)
	} else {
		imageLRUIndex[key] = imageLRU.PushFront(key)
	}
	for imageLRU.Len() > maxImageCacheEntries {
		back := imageLRU.Back()
		if back == nil {
			break
		}
		evictKey := back.Value.(string)
		imageLRU.Remove(back)
		delete(imageLRUIndex, evictKey)
		delete(ImageCache, evictKey)
	}
}

func isImageFailureRecentLocked(key string, now time.Time) bool {
	if expires, ok := imageFailures[key]; ok {
		if now.Before(expires) {
			return true
		}
		delete(imageFailures, key)
	}
	return false
}

func recordImageFailureLocked(key string, now time.Time) {
	if len(imageFailures) >= maxImageCacheEntries {
		for k, exp := range imageFailures {
			if !now.Before(exp) {
				delete(imageFailures, k)
			}
		}
		if len(imageFailures) >= maxImageCacheEntries {
			var oldestKey string
			var oldestExp time.Time
			for k, exp := range imageFailures {
				if oldestKey == "" || exp.Before(oldestExp) {
					oldestKey, oldestExp = k, exp
				}
			}
			if oldestKey != "" {
				delete(imageFailures, oldestKey)
			}
		}
	}
	imageFailures[key] = now.Add(imageFailureTTL)
}

// GetCachedImage returns a decoded image already in the bounded LRU cache.
func GetCachedImage(src string) (ui.ImageSource, bool) {
	key := imageCacheKey(src)
	ImageMu.Lock()
	defer ImageMu.Unlock()
	return getImageLocked(key)
}

// SetCachedImage stores a decoded image in the bounded LRU cache.
func SetCachedImage(src string, img ui.ImageSource) {
	if img == nil {
		return
	}
	key := imageCacheKey(src)
	ImageMu.Lock()
	putImageLocked(key, img)
	ImageMu.Unlock()
}

// loadImage decodes a message image (a file URL, a path or a data URI) once.
func LoadImage(src string) (ui.ImageSource, error) {
	key := imageCacheKey(src)
	ImageMu.Lock()
	if img, ok := getImageLocked(key); ok {
		ImageMu.Unlock()
		return img, nil
	}
	ImageMu.Unlock()
	data, err := ReadImageBytes(src)
	if err != nil {
		return nil, err
	}
	img, err := ui.DecodeImage(data)
	if err != nil {
		return nil, err
	}
	ImageMu.Lock()
	putImageLocked(key, img)
	ImageMu.Unlock()
	return img, nil
}

// ReadImageBytes reads the encoded image from a path, file URL or data URI.
func ReadImageBytes(src string) ([]byte, error) {
	var data []byte
	var err error
	switch {
	case strings.HasPrefix(src, "data:image/"):
		header, payload, ok := strings.Cut(src, ",")
		if !ok {
			return nil, os.ErrInvalid
		}
		if strings.HasSuffix(header, ";base64") {
			data, err = base64.StdEncoding.DecodeString(payload)
		} else {
			var decoded string
			decoded, err = url.PathUnescape(payload)
			data = []byte(decoded)
		}
	case strings.HasPrefix(src, "file://"):
		var u *url.URL
		if u, err = url.Parse(src); err == nil {
			data, err = os.ReadFile(u.Path)
		}
	default:
		data, err = os.ReadFile(src)
	}
	return data, err
}

// cachedImage returns an image already decoded, decoding it on a goroutine
// otherwise so that a frame never waits for the disk.
func CachedImage(src string) ui.ImageSource {
	key := imageCacheKey(src)
	now := time.Now()
	ImageMu.Lock()
	if img, ok := getImageLocked(key); ok {
		ImageMu.Unlock()
		return img
	}
	if imageLoading[key] || isImageFailureRecentLocked(key, now) {
		ImageMu.Unlock()
		return nil
	}
	imageLoading[key] = true
	ImageMu.Unlock()
	go func() {
		_, err := LoadImage(src)
		ImageMu.Lock()
		delete(imageLoading, key)
		if err != nil {
			recordImageFailureLocked(key, time.Now())
		}
		ImageMu.Unlock()
		if err == nil {
			uiruntime.Invalidate()
		}
	}()
	return nil
}

// WorkingLabel shows a turn status label with its icon, still. A wave once
// flowed through it, and an animated label keeps the whole window building
// frames while a conversation runs: a third of a core at the display's
// rate, a fifth at 24 frames a second. The label changes once a second,
// using tabular numerals so elapsed counters do not jitter horizontally.
func WorkingLabel[V ui.StringValue](symbol string, s V) ui.Element {
	row := ui.Row().Style(style.Align(style.Center), style.Gap(8)).Label(s)
	row.Children(func() {
		Icon(symbol, 15, Muted).Style(style.NoShrink(true))
		ui.Text(s).Style(style.MinWidth(0), style.MaxLines(2), style.FontSize(12), style.TextColor(Muted), TabularNums)
	})
	return row
}

// RunningLabel shows an in-progress turn status with a crisp accent indicator
// dot so live work reads distinctly from completed timestamps without adding
// continuous frame redraws or shifting layout geometry on completion.
func RunningLabel[V ui.StringValue](s V) ui.Element {
	row := ui.Row().Style(style.Align(style.Center), style.Gap(8)).Label(s)
	row.Children(func() {
		RunningDot(15, Accent)
		ui.Text(s).Style(style.MinWidth(0), style.MaxLines(2), style.FontSize(12), style.TextColor(Ink), style.FontFeatures("tnum"))
	})
	return row
}

// RunningDot is a static activity indicator shared by conversations,
// sidebars and the inbox. It never schedules a frame while work is running.
func RunningDot(size float32, accent style.Color) ui.Element {
	inner := float32(6)
	if size <= 12 {
		inner = 5
	}
	return ui.Row().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size/2), style.Background(accent.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Box().Style(style.Width(inner), style.Height(inner), style.Radius(inner/2), style.Background(accent))
	})
}

func AgentSpec(id string) agentmeta.Icon { return agentmeta.For(id).Icon }
