// Package checkpoints takes silent, per-turn Git snapshots in hidden refs
// (refs/miya/<conversation>/<turn>/before|after) using a temporary index file,
// leaving the user's real Git index, staged changes, HEAD, and branches intact.
package checkpoints

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"miya/internal/processenv"
)

const (
	// RefPrefix is the hidden Git ref namespace owned by Miya checkpoints.
	RefPrefix = "refs/miya"
	// MaxFiles bounds the number of changed files stored/returned per turn.
	MaxFiles = 500
	// MaxPatchBytes bounds unified diff payloads returned to callers.
	MaxPatchBytes = 1 << 20
	// MaxNewFileBytes skips huge untracked files (videos, archives, datasets)
	// so snapshots stay fast and bounded.
	MaxNewFileBytes = 10 << 20
	// DefaultRetention is how long hidden checkpoint refs are kept before sweep.
	DefaultRetention = 30 * 24 * time.Hour

	gitTimeout = 60 * time.Second
)

var (
	ErrNotGitRepo = errors.New("checkpoints: directory is not a git repository")
	ErrNotFound   = errors.New("checkpoints: snapshot not found")
	ErrRepoBusy   = errors.New("checkpoints: another conversation in this repository is running or awaiting approval")
)

// ChangedFile describes one file modified between two snapshots.
type ChangedFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Added   *int   `json:"added,omitempty"`
	Removed *int   `json:"removed,omitempty"`
}

// DiffResult contains the file summary and optional unified patch between two snapshots.
type DiffResult struct {
	Files     []ChangedFile `json:"files"`
	Total     int           `json:"total"`
	Patch     string        `json:"patch,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
}

// SanitizeRefComponent normalizes an identifier into a safe Git ref component.
func SanitizeRefComponent(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "default"
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == '.':
			b.WriteRune('_')
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "default"
	}
	return out
}

// RefName builds a hidden checkpoint ref name under refs/miya/.
func RefName(convKey, turnID, side string) string {
	return fmt.Sprintf("%s/%s/%s/%s", RefPrefix, SanitizeRefComponent(convKey), SanitizeRefComponent(turnID), SanitizeRefComponent(side))
}

// LocateRepo resolves the canonical top-level directory of the Git repository
// containing cwd, or returns ("", false) when cwd is not inside a Git repo.
func LocateRepo(ctx context.Context, cwd string) (string, bool) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "", false
	}
	out, err := runGit(ctx, cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false
	}
	top := strings.TrimSpace(out)
	if top == "" {
		return "", false
	}
	if real, err := filepath.EvalSymlinks(top); err == nil {
		top = real
	}
	return filepath.Clean(top), true
}

// Snapshot commits the working tree at top (respecting .gitignore and excluding
// huge untracked files) through a temporary GIT_INDEX_FILE and points refName at
// the resulting commit. The user's real index, HEAD, and branches are untouched.
func Snapshot(ctx context.Context, top, refName string) (string, error) {
	if top == "" {
		return "", ErrNotGitRepo
	}
	tmpDir, err := os.MkdirTemp("", "miya-ckpt-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	indexPath := filepath.Join(tmpDir, "index")
	pathspecPath := filepath.Join(tmpDir, "pathspec")
	env := snapshotEnv(indexPath)

	copied := false
	if relIndex, err := runGit(ctx, top, nil, "rev-parse", "--git-path", "index"); err == nil {
		realIndex := strings.TrimSpace(relIndex)
		if realIndex != "" {
			if !filepath.IsAbs(realIndex) {
				realIndex = filepath.Join(top, realIndex)
			}
			if copyFilePreservingTimes(realIndex, indexPath) == nil {
				copied = true
			}
		}
	}
	if !copied {
		if _, err := runGit(ctx, top, env, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
			if _, err := runGit(ctx, top, env, "read-tree", "HEAD"); err != nil {
				return "", err
			}
		} else {
			if _, err := runGit(ctx, top, env, "read-tree", "--empty"); err != nil {
				return "", err
			}
		}
	}

	large, err := largeUntrackedFiles(ctx, top, env)
	if err != nil {
		return "", err
	}
	if len(large) > 0 {
		specs := make([]string, 0, len(large)+1)
		specs = append(specs, ".")
		for _, p := range large {
			specs = append(specs, ":(exclude,literal)"+p)
		}
		if err := os.WriteFile(pathspecPath, []byte(strings.Join(specs, "\x00")), 0o600); err != nil {
			return "", err
		}
		if _, err := runGit(ctx, top, env, "add", "-A", "--pathspec-from-file="+pathspecPath, "--pathspec-file-nul"); err != nil {
			return "", err
		}
	} else {
		if _, err := runGit(ctx, top, env, "add", "-A", "--", "."); err != nil {
			return "", err
		}
	}

	treeOut, err := runGit(ctx, top, env, "write-tree")
	if err != nil {
		return "", err
	}
	tree := strings.TrimSpace(treeOut)
	commitOut, err := runGit(ctx, top, env, "commit-tree", tree, "-m", "miya "+refName)
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(commitOut)
	if _, err := runGit(ctx, top, env, "update-ref", refName, commit); err != nil {
		return "", err
	}
	return commit, nil
}

// CommitExists reports whether every commit SHA is still present in top's object store.
func CommitExists(ctx context.Context, top string, commits ...string) bool {
	for _, c := range commits {
		if c == "" {
			return false
		}
		if _, err := runGit(ctx, top, nil, "cat-file", "-e", c+"^{commit}"); err != nil {
			return false
		}
	}
	return true
}

// Changes returns the files that differ between commit from and commit to.
func Changes(ctx context.Context, top, from, to string) ([]ChangedFile, error) {
	statusOut, err := runGit(ctx, top, nil, "diff", "--no-renames", "--name-status", "-z", from, to)
	if err != nil {
		return nil, err
	}
	numOut, err := runGit(ctx, top, nil, "diff", "--no-renames", "--numstat", "-z", from, to)
	if err != nil {
		return nil, err
	}
	type counts struct {
		added, removed *int
	}
	stats := map[string]counts{}
	for _, entry := range strings.Split(numOut, "\x00") {
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		var c counts
		if n, err := strconv.Atoi(parts[0]); err == nil {
			c.added = &n
		}
		if n, err := strconv.Atoi(parts[1]); err == nil {
			c.removed = &n
		}
		stats[parts[2]] = c
	}

	rawParts := strings.Split(statusOut, "\x00")
	var files []ChangedFile
	for i := 0; i+1 < len(rawParts); i += 2 {
		status := rawParts[i]
		path := rawParts[i+1]
		if status == "" || path == "" {
			continue
		}
		cf := ChangedFile{Path: path, Status: status}
		if c, ok := stats[path]; ok {
			cf.Added, cf.Removed = c.added, c.removed
		}
		files = append(files, cf)
	}
	return files, nil
}

// DiffNames returns just the file paths differing between from and to.
func DiffNames(ctx context.Context, top, from, to string) ([]string, error) {
	out, err := runGit(ctx, top, nil, "diff", "--no-renames", "--name-only", "-z", from, to)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			names = append(names, p)
		}
	}
	return names, nil
}

// Diff computes both the changed file list and unified patch between from and to.
// When path is non-empty, the patch is narrowed to that literal path.
func Diff(ctx context.Context, top, from, to, path string) (DiffResult, error) {
	if !CommitExists(ctx, top, from, to) {
		return DiffResult{}, ErrNotFound
	}
	files, err := Changes(ctx, top, from, to)
	if err != nil {
		return DiffResult{}, err
	}
	args := []string{"diff", "--no-color", from, to, "--"}
	if path != "" {
		args = append(args, ":(literal)"+path)
	}
	patch, err := runGit(ctx, top, nil, args...)
	if err != nil {
		return DiffResult{}, err
	}
	truncated := false
	if len(patch) > MaxPatchBytes {
		patch = patch[:MaxPatchBytes]
		truncated = true
	}
	shown := files
	if len(shown) > MaxFiles {
		shown = shown[:MaxFiles]
	}
	return DiffResult{
		Files:     shown,
		Total:     len(files),
		Patch:     patch,
		Truncated: truncated,
	}, nil
}

// PutBack restores only the listed files to their state at targetCommit.
// Files with Status == "A" (added after targetCommit) are removed; all other
// files are checked out via a temporary index so the user's index stays intact.
func PutBack(ctx context.Context, top, targetCommit string, files []ChangedFile) error {
	if len(files) == 0 {
		return nil
	}
	var toRemove []string
	var toCheckout []string
	for _, f := range files {
		if f.Path == "" {
			continue
		}
		if f.Status == "A" {
			toRemove = append(toRemove, f.Path)
			continue
		}
		toCheckout = append(toCheckout, f.Path)
	}
	if len(toRemove) == 0 && len(toCheckout) == 0 {
		return nil
	}
	tmpDir, err := os.MkdirTemp("", "miya-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	indexPath := filepath.Join(tmpDir, "index")
	env := snapshotEnv(indexPath)
	if _, err := runGit(ctx, top, env, "read-tree", targetCommit); err != nil {
		return err
	}
	const batchSize = 200
	for start := 0; start < len(toCheckout); start += batchSize {
		end := min(start+batchSize, len(toCheckout))
		args := append([]string{"checkout-index", "-f", "--"}, toCheckout[start:end]...)
		if _, err := runGit(ctx, top, env, args...); err != nil {
			return err
		}
	}
	for _, rel := range toRemove {
		abs := filepath.Join(top, filepath.FromSlash(rel))
		if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func deleteRefs(ctx context.Context, top string, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	var in strings.Builder
	for _, name := range refs {
		in.WriteString("delete ")
		in.WriteString(name)
		in.WriteString("\x00\x00")
	}
	_, err := runGitStdin(ctx, top, nil, in.String(), "update-ref", "--stdin", "-z")
	return err
}

// ForgetConversation removes every refs/miya/<convKey>/* ref from top.
func ForgetConversation(ctx context.Context, top, convKey string) error {
	prefix := fmt.Sprintf("%s/%s/", RefPrefix, SanitizeRefComponent(convKey))
	out, err := runGit(ctx, top, nil, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil {
		return err
	}
	var refs []string
	for _, name := range strings.Split(out, "\n") {
		if name = strings.TrimSpace(name); name != "" {
			refs = append(refs, name)
		}
	}
	return deleteRefs(ctx, top, refs)
}

// SweepExpired deletes refs/miya/* refs whose commit timestamp is older than
// olderThan relative to now, returning the number of refs deleted.
func SweepExpired(ctx context.Context, top string, olderThan time.Duration, now time.Time) (int, error) {
	if olderThan <= 0 {
		olderThan = DefaultRetention
	}
	cutoff := now.Add(-olderThan).Unix()
	out, err := runGit(ctx, top, nil, "for-each-ref", "--format=%(refname)\t%(committerdate:unix)", RefPrefix+"/")
	if err != nil {
		return 0, err
	}
	var expired []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		ts, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		if err != nil || ts >= cutoff {
			continue
		}
		expired = append(expired, parts[0])
	}
	if len(expired) == 0 {
		return 0, nil
	}
	if err := deleteRefs(ctx, top, expired); err == nil {
		return len(expired), nil
	}
	deleted := 0
	for _, name := range expired {
		if _, err := runGit(ctx, top, nil, "update-ref", "-d", name); err == nil {
			deleted++
		}
	}
	return deleted, nil
}

func largeUntrackedFiles(ctx context.Context, top string, env []string) ([]string, error) {
	out, err := runGit(ctx, top, env, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var large []string
	for _, rel := range strings.Split(out, "\x00") {
		if rel == "" {
			continue
		}
		info, err := os.Stat(filepath.Join(top, filepath.FromSlash(rel)))
		if err == nil && info.Mode().IsRegular() && info.Size() > MaxNewFileBytes {
			large = append(large, rel)
		}
	}
	return large, nil
}

func snapshotEnv(indexPath string) []string {
	base := os.Environ()
	env := make([]string, 0, len(base)+5)
	for _, kv := range base {
		if strings.HasPrefix(kv, "GIT_INDEX_FILE=") ||
			strings.HasPrefix(kv, "GIT_AUTHOR_NAME=") ||
			strings.HasPrefix(kv, "GIT_AUTHOR_EMAIL=") ||
			strings.HasPrefix(kv, "GIT_COMMITTER_NAME=") ||
			strings.HasPrefix(kv, "GIT_COMMITTER_EMAIL=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_INDEX_FILE="+indexPath,
		"GIT_AUTHOR_NAME=Miya",
		"GIT_AUTHOR_EMAIL=miya@localhost",
		"GIT_COMMITTER_NAME=Miya",
		"GIT_COMMITTER_EMAIL=miya@localhost",
	)
}

func copyFilePreservingTimes(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		return os.ErrNotExist
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}

func runGit(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return runGitStdin(ctx, dir, env, "", args...)
}

func runGitStdin(ctx context.Context, dir string, env []string, stdin string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	gctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := processenv.CommandContext(gctx, "git", append([]string{"-C", dir}, args...)...)
	if env != nil {
		cmd.Env = env
	}
	processenv.Prepare(cmd)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}
