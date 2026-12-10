package geminiweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/fsutil"
	"miya/internal/processenv"
)

const (
	origin          = "https://gemini.google.com"
	DefaultStartURL = origin + "/app"
)

var (
	conversation = regexp.MustCompile(`^/(?:u/([0-9]+)/)?(app|devmode)/([a-zA-Z0-9_-]+)/?$`)
	rootPath     = regexp.MustCompile(`^/(?:u/([0-9]+)/)?(app|devmode)/?$`)
	accountID    = regexp.MustCompile(`^u([0-9]+)$`)
)

func ConversationID(input string) string {
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || u.Scheme != "https" || u.Host != "gemini.google.com" || u.User != nil {
		return ""
	}
	match := conversation.FindStringSubmatch(u.Path)
	if match == nil {
		return ""
	}
	if match[1] != "" {
		return "u" + match[1] + "-" + match[2] + "-" + match[3]
	}
	return match[2] + "-" + match[3]
}

// NormalizeURL accepts either a concrete Gemini conversation URL or a Gemini
// start/root URL (such as https://gemini.google.com/app or /devmode).
func NormalizeURL(input string) string {
	if id := ConversationID(input); id != "" {
		return ConversationURL(id)
	}
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || u.Scheme != "https" || u.Host != "gemini.google.com" || u.User != nil {
		return ""
	}
	match := rootPath.FindStringSubmatch(u.Path)
	if match == nil {
		return ""
	}
	if match[1] != "" {
		return origin + "/u/" + match[1] + "/" + match[2]
	}
	return origin + "/" + match[2]
}

// StartURL returns the URL used to open a new Gemini Web conversation.
func StartURL(configured string) string {
	if u := NormalizeURL(configured); u != "" && ConversationID(u) == "" {
		return u
	}
	return DefaultStartURL
}

func ConversationURL(id string) string {
	head, rest, ok := strings.Cut(id, "-")
	if !ok {
		return ""
	}
	var path string
	if m := accountID.FindStringSubmatch(head); m != nil {
		mode, key, ok := strings.Cut(rest, "-")
		if !ok || strings.Contains(key, "/") {
			return ""
		}
		path = "/u/" + m[1] + "/" + mode + "/" + key
	} else {
		if strings.Contains(rest, "/") {
			return ""
		}
		path = "/" + head + "/" + rest
	}
	if !conversation.MatchString(path) {
		return ""
	}
	return origin + path
}

func askTimeoutSeconds(ctx context.Context) int {
	const (
		defaultTimeout = 170
		minTimeout     = 10
		maxTimeout     = 3600
		graceSeconds   = 10
	)
	deadline, ok := ctx.Deadline()
	if !ok {
		return defaultTimeout
	}
	secs := int(time.Until(deadline).Seconds()) - graceSeconds
	if secs < minTimeout {
		return minTimeout
	}
	if secs > maxTimeout {
		return maxTimeout
	}
	return secs
}

func ask(ctx context.Context, binary, targetURL, expectedID, prompt string) (reply, sessionID string, err error) {
	if NormalizeURL(targetURL) == "" {
		return "", "", errors.New("invalid Gemini conversation")
	}
	var result struct {
		URL      string `json:"url"`
		Response string `json:"response"`
	}
	timeout := strconv.Itoa(askTimeoutSeconds(ctx))
	if err := command(ctx, binary, prompt, &result, "ask", "--url", targetURL, "--timeout", timeout); err != nil {
		return "", "", err
	}
	gotID := ConversationID(result.URL)
	if gotID == "" || (expectedID != "" && gotID != expectedID) || strings.TrimSpace(result.Response) == "" {
		return "", "", errors.New("Gemini returned an invalid reply. Check the Chrome conversation before sending again")
	}
	return result.Response, gotID, nil
}

func command(ctx context.Context, binary, input string, result any, args ...string) error {
	cmd := processenv.CommandContext(ctx, binary, args...)
	cmd.Env = processenv.Environ(binary)
	processenv.Prepare(cmd)
	if runtime.GOOS != "windows" && cmd.Cancel != nil {
		original := cmd.Cancel
		cmd.Cancel = func() error {
			if cmd.Process != nil {
				if err := cmd.Process.Signal(syscall.SIGTERM); err == nil {
					return nil
				}
			}
			return original()
		}
		cmd.WaitDelay = 3 * time.Second
	}
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return errors.New(detail)
		}
		return fmt.Errorf("gemini-web: %w", err)
	}
	return json.Unmarshal(data, result)
}

func historyPath(id string) string {
	if ConversationURL(id) == "" {
		return ""
	}
	dir := appdir.File("quickgui-gemini-web")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, id+".json")
}

func History(id string) ([]model.Message, error) {
	path := historyPath(id)
	if path == "" {
		return nil, errors.New("invalid Gemini conversation")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var messages []model.Message
	err = json.Unmarshal(data, &messages)
	return messages, err
}

func saveHistory(t model.Thread) error {
	if path := historyPath(t.ServerID); path != "" {
		return fsutil.WritePrivateJSON(path, t.Messages)
	}
	return errors.New("unable to save Gemini Web history")
}
