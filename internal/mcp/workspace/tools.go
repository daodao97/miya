// Package workspace describes the project tools available to an agent on a
// paired computer. It has no access to the general Miya MCP tool registry.
package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	mcpproto "miya/internal/mcp/protocol"
	projectfiles "miya/internal/project/files"
	svcproto "miya/internal/service/protocol"
)

const (
	Read      = "workspace_read"
	List      = "workspace_list"
	Glob      = "workspace_glob"
	Grep      = "workspace_grep"
	Write     = "workspace_write"
	Edit      = "workspace_edit"
	Run       = "workspace_run"
	MaxOutput = 128 << 10
)

// Tools is shared by native function calls and MCP. No tool accepts a project,
// host, environment, approval flag, or the address of another MCP server.
func Tools() []mcpproto.Tool {
	str := map[string]any{"type": "string"}
	num := map[string]any{"type": "integer", "minimum": 1}
	tool := func(name, desc string, props map[string]any, required ...string) mcpproto.Tool {
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(required) > 0 {
			schema["required"] = required
		}
		return mcpproto.Tool{Name: name, Description: desc, InputSchema: schema,
			Annotations: map[string]any{"readOnlyHint": !NeedsApproval(name)}}
	}
	return []mcpproto.Tool{
		tool(List, "List a directory in the project. Omit path for the root.", map[string]any{"path": str}),
		tool(Read, "Read project text with line numbers. Optional start and limit are in lines, starting at 1.", map[string]any{"path": str, "start": num, "limit": num}, "path"),
		tool(Glob, "Find files using a glob, such as **/*.go. A plain name pattern matches at any depth.", map[string]any{"pattern": str}, "pattern"),
		tool(Grep, "Search text files for a Go regular expression. Optionally narrow to a filename glob.", map[string]any{"pattern": str, "glob": str}, "pattern"),
		tool(Write, "Create or replace an entire UTF-8 file. Requires confirmation.", map[string]any{"path": str, "text": str}, "path", "text"),
		tool(Edit, "Replace one unique literal occurrence in a UTF-8 file. Requires confirmation.", map[string]any{"path": str, "old": str, "new": str}, "path", "old", "new"),
		tool(Run, "Run a program on the project computer after confirmation. Supply an argv array with executable and arguments. For shell syntax use an explicit shell. Optional path is a relative working directory.", map[string]any{
			"path": str, "argv": map[string]any{"type": "array", "items": str, "minItems": 1, "maxItems": 128},
		}, "argv"),
	}
}

func NeedsApproval(tool string) bool { return tool == Write || tool == Edit || tool == Run }

type Project struct {
	root *os.Root
	// Review runs on the project side, even if the caller indicates that
	// the remote CLI already approved the operation.
	Review  func(context.Context, string, string) bool
	Command func(context.Context, svcproto.RemoteWorkRun) (svcproto.RemoteWorkOutput, error)
}

func Open(dir string) (*Project, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("Choose a project folder")
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	if filepath.Dir(actual) == actual {
		return nil, errors.New("Choose a project folder below the home or filesystem root")
	}
	r, err := os.OpenRoot(actual)
	if err != nil {
		return nil, err
	}
	// Resolve aliases (including differently cased paths on macOS) by identity.
	if home, err := os.UserHomeDir(); err == nil {
		h, homeErr := os.Stat(home)
		d, dirErr := r.Stat(".")
		if homeErr == nil && dirErr == nil && os.SameFile(h, d) {
			r.Close()
			return nil, errors.New("Choose a project folder below the home or filesystem root")
		}
	}
	return &Project{root: r}, nil
}

func (p *Project) Close() error { return p.root.Close() }

// The CLI receives only a project-relative attachment name. Verify it can
// actually be read with the same rules as workspace_read before submitting.
func (p *Project) CanReadText(path string) bool {
	if !filepath.IsLocal(path) || !p.sameRoot() {
		return false
	}
	_, _, err := p.read(path)
	return err == nil
}

// Indexing and commands need a path. Keep checking that the path still
// names the handle we opened before any tool requests were accepted.
func (p *Project) sameRoot() bool {
	before, err := p.root.Stat(".")
	current, statErr := os.Stat(p.root.Name())
	return err == nil && statErr == nil && os.SameFile(before, current)
}

type arguments struct {
	Path    string   `json:"path"`
	Pattern string   `json:"pattern"`
	Glob    string   `json:"glob"`
	Text    *string  `json:"text"`
	Old     string   `json:"old"`
	New     *string  `json:"new"`
	Start   int      `json:"start"`
	Limit   int      `json:"limit"`
	Argv    []string `json:"argv"`
}

func (p *Project) review(ctx context.Context, name, detail string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.Review == nil || !p.Review(ctx, name, detail) {
		return errors.New("The user declined this operation")
	}
	if !p.sameRoot() {
		return errors.New("Project directory changed")
	}
	return ctx.Err()
}

func (p *Project) Call(ctx context.Context, call svcproto.WorkspaceCall) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !p.sameRoot() {
		return "", errors.New("Project directory changed")
	}
	var args arguments
	dec := json.NewDecoder(bytes.NewReader(call.Arguments))
	dec.DisallowUnknownFields()
	if len(call.Arguments) > 2*projectfiles.MaxEditableFile || dec.Decode(&args) != nil || dec.Decode(new(any)) != io.EOF {
		return "", errors.New("Invalid project tool arguments")
	}
	path := filepath.FromSlash(args.Path)
	if path == "" {
		path = "."
	}
	if !filepath.IsLocal(path) || strings.ContainsRune(path, 0) {
		return "", errors.New("Use a project-relative path")
	}
	path = filepath.Clean(path)
	switch call.Tool {
	case List:
		dir, err := p.root.OpenRoot(path)
		if err != nil {
			return "", err
		}
		defer dir.Close()
		entries, err := fs.ReadDir(dir.FS(), ".")
		if err != nil {
			return "", err
		}
		var out strings.Builder
		for _, e := range entries {
			if e.Name() == ".git" {
				continue
			}
			out.WriteString(e.Name())
			if e.IsDir() {
				out.WriteByte('/')
			}
			out.WriteByte('\n')
			if out.Len() >= MaxOutput {
				break
			}
		}
		return clipped(out.String()), nil
	case Read:
		data, _, err := p.read(path)
		if err != nil {
			return "", err
		}
		start, limit := max(1, args.Start), args.Limit
		if limit <= 0 {
			limit = 2000
		}
		var out strings.Builder
		n := 0
		for line := range strings.SplitSeq(data, "\n") {
			n++
			if n < start {
				continue
			}
			if n-start >= limit || out.Len() >= MaxOutput {
				out.WriteString("\n[truncated]")
				break
			}
			fmt.Fprintf(&out, "%d\t%s\n", n, line)
		}
		return clipped(out.String()), nil
	case Glob, Grep:
		return p.search(ctx, call.Tool, args)
	case Write, Edit:
		return p.change(ctx, call.Tool, path, args)
	case Run:
		r := svcproto.RemoteWorkRun{Project: p.root.Name(), Path: path, Argv: args.Argv}
		if err := r.ValidateCommand(); err != nil {
			return "", err
		}
		if p.Command == nil {
			return "", errors.New("Commands are unavailable")
		}
		dir, err := p.root.Stat(path)
		if err != nil || !dir.IsDir() {
			return "", errors.New("Choose a directory inside the project")
		}
		if err := p.review(ctx, Run, commandPreview(path, args.Argv)); err != nil {
			return "", err
		}
		ctx, cancel := context.WithTimeout(ctx, svcproto.RemoteWorkRunTimeout)
		defer cancel()
		result, err := p.Command(ctx, r)
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(result)
		return string(data), err
	default:
		return "", errors.New("Unknown project tool")
	}
}

// Keep argument boundaries visible on the approval card. This text is
// never executed: the command runner receives the original argv.
func commandPreview(path string, argv []string) string {
	quote := func(value string) string {
		if value != "" && strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/+-=:,@%") == "" {
			return value
		}
		return strconv.Quote(value)
	}
	var out strings.Builder
	if path != "." {
		out.WriteString(quote(path) + "\n")
	}
	for i, arg := range argv {
		if i > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(quote(arg))
	}
	return out.String()
}

func clipped(s string) string {
	if len(s) <= MaxOutput {
		return s
	}
	return strings.ToValidUTF8(s[:MaxOutput], "") + "\n[truncated]"
}

func (p *Project) read(path string) (string, os.FileMode, error) {
	st, err := p.root.Lstat(path)
	if err != nil {
		return "", 0, err
	}
	if !st.Mode().IsRegular() || st.Size() > projectfiles.MaxEditableFile {
		return "", 0, errors.New("Expected a regular text file up to 4 MiB")
	}
	f, err := p.root.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, projectfiles.MaxEditableFile+1))
	if err != nil {
		return "", 0, err
	}
	if len(data) > projectfiles.MaxEditableFile || projectfiles.IsBinary(data) {
		return "", 0, errors.New("Not an editable UTF-8 file")
	}
	return string(data), st.Mode().Perm(), nil
}

func (p *Project) change(ctx context.Context, tool, path string, a arguments) (string, error) {
	if path == "." {
		return "", errors.New("Specify a file path")
	}
	prev, mode, err := p.read(path)
	create := os.IsNotExist(err)
	if err != nil && !(create && tool == Write) {
		return "", err
	}
	next, detail := "", ""
	if tool == Edit {
		if a.Old == "" || a.New == nil || strings.Count(prev, a.Old) != 1 {
			return "", errors.New("Provide old text that occurs exactly once and its replacement")
		}
		next = strings.Replace(prev, a.Old, *a.New, 1)
		detail = fmt.Sprintf("%q\n− %s\n+ %s", path, a.Old, *a.New)
	} else {
		if a.Text == nil {
			return "", errors.New("Provide text to write")
		}
		next = *a.Text
		detail = fmt.Sprintf("%q (%d → %d bytes)\n%s", path, len(prev), len(next), next)
	}
	if len(next) > projectfiles.MaxEditableFile || projectfiles.IsBinary([]byte(next)) {
		return "", errors.New("Expected UTF-8 text up to 4 MiB")
	}
	if len(detail) > MaxOutput {
		return "", errors.New("Change too large to review in full. Split the edit into smaller changes")
	}
	if err := p.review(ctx, tool, detail); err != nil {
		return "", err
	}
	// Never overwrite a newer local edit that arrived while the card was open.
	again, currentMode, err := p.read(path)
	if create && !os.IsNotExist(err) || !create && (err != nil || again != prev || currentMode != mode) {
		return "", errors.New("File changed during approval. Read it again")
	}
	if create {
		mode = 0600
		if err := p.root.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return "", err
		}
	}
	if err := p.replace(ctx, path, next, mode, create); err != nil {
		return "", err
	}
	return fmt.Sprintf("Wrote %s (%d bytes)", filepath.ToSlash(path), len(next)), nil
}

func (p *Project) replace(ctx context.Context, path, text string, mode os.FileMode, create bool) error {
	// Use a new inode, including for existing files with hard links.
	dir, err := p.root.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	name := filepath.Base(path)
	tmp := fmt.Sprintf(".miya-%d.tmp", time.Now().UnixNano())
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	_, err = f.WriteString(text)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if create {
		return dir.Link(tmp, name)
	}
	return dir.Rename(tmp, name)
}

func (p *Project) search(ctx context.Context, tool string, a arguments) (string, error) {
	if a.Pattern == "" || len(a.Pattern) > 4096 || len(a.Glob) > 4096 {
		return "", errors.New("Specify a pattern of up to 4096 bytes")
	}
	pat := a.Pattern
	var re *regexp.Regexp
	if tool == Grep {
		var err error
		re, err = regexp.Compile(a.Pattern)
		if err != nil {
			return "", err
		}
		pat = a.Glob
	}
	matches, err := fileMatcher(pat)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	files, err := projectfiles.IndexProjectFiles(ctx, p.root.Name())
	if err != nil {
		return "", err
	}
	if !p.sameRoot() {
		return "", errors.New("Project directory changed")
	}
	var out strings.Builder
	scanned, count := 0, 0
	for _, name := range files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if count >= 500 || out.Len() >= MaxOutput || scanned > 128<<20 {
			out.WriteString("[truncated]\n")
			break
		}
		if !matches(name) {
			continue
		}
		if re == nil {
			out.WriteString(name + "\n")
			count++
			continue
		}
		text, _, err := p.read(filepath.FromSlash(name))
		if err != nil {
			continue
		}
		scanned += len(text)
		n := 0
		for line := range strings.SplitSeq(text, "\n") {
			n++
			if re.MatchString(line) {
				fmt.Fprintf(&out, "%s:%d:%s\n", name, n, line)
				count++
				if count >= 500 || out.Len() >= MaxOutput {
					break
				}
			}
		}
	}
	return clipped(out.String()), nil
}

// fileMatcher builds a bounded RE2 expression. **/ also matches zero levels.
func fileMatcher(pattern string) (func(string) bool, error) {
	if pattern == "" {
		return func(string) bool { return true }, nil
	}
	var b strings.Builder
	b.WriteString("^")
	if !strings.Contains(pattern, "/") {
		b.WriteString("(?:.*/)?")
	}
	for pattern != "" {
		switch {
		case strings.HasPrefix(pattern, "**/"):
			b.WriteString("(?:.*/)?")
			pattern = pattern[3:]
		case strings.HasPrefix(pattern, "**"):
			b.WriteString(".*")
			pattern = pattern[2:]
		case pattern[0] == '*':
			b.WriteString("[^/]*")
			pattern = pattern[1:]
		case pattern[0] == '?':
			b.WriteString("[^/]")
			pattern = pattern[1:]
		default:
			n := strings.IndexAny(pattern, "*?")
			if n < 0 {
				n = len(pattern)
			}
			b.WriteString(regexp.QuoteMeta(pattern[:n]))
			pattern = pattern[n:]
		}
	}
	b.WriteString("$")
	r, err := regexp.Compile(b.String())
	if err != nil {
		return nil, err
	}
	return r.MatchString, nil
}
