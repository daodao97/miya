package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	svcproto "miya/internal/service/protocol"
)

func openTestProject(t *testing.T) (*Project, string) {
	t.Helper()
	dir := t.TempDir()
	p, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, dir
}

func testCall(name, params string) svcproto.WorkspaceCall {
	return svcproto.WorkspaceCall{Tool: name, Arguments: json.RawMessage(params)}
}

func TestProjectTools(t *testing.T) {
	p, dir := openTestProject(t)
	calls := 0
	p.Review = func(ctx context.Context, name, detail string) bool {
		calls++
		if !NeedsApproval(name) || detail == "" {
			t.Errorf("bad review %q %q", name, detail)
		}
		return true
	}
	p.Command = func(ctx context.Context, r svcproto.RemoteWorkRun) (svcproto.RemoteWorkOutput, error) {
		if r.Project != p.root.Name() || r.Path != "src" || strings.Join(r.Argv, " ") != "echo x" {
			t.Errorf("wrong command %+v", r)
		}
		return svcproto.RemoteWorkOutput{Output: "x", ExitCode: 7}, nil
	}
	for _, step := range []struct {
		tool, args, want string
		reviews          int
	}{
		{Write, `{"path":"src/main.go","text":"package main\nhello\n"}`, "Wrote src/main.go", 1},
		{Read, `{"path":"src/main.go","start":2,"limit":1}`, "2\thello", 1},
		{Edit, `{"path":"src/main.go","old":"hello","new":"🌎"}`, "Wrote src/main.go", 2},
		{List, `{}`, "src/", 2},
		{List, `{"path":"src"}`, "main.go", 2},
		{Glob, `{"pattern":"**/*.go"}`, "src/main.go", 2},
		{Grep, `{"pattern":"🌎","glob":"*.go"}`, "src/main.go:2:🌎", 2},
		{Run, `{"path":"src","argv":["echo","x"]}`, `"exit_code":7`, 3},
	} {
		v, err := p.Call(t.Context(), testCall(step.tool, step.args))
		if err != nil || !strings.Contains(v, step.want) || calls != step.reviews {
			t.Fatalf("%s: got %q, %v, %d approvals", step.tool, v, err, calls)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "src/main.go"))
	if err != nil || string(data) != "package main\n🌎\n" {
		t.Fatalf("updated file %q, %v", data, err)
	}
}

func TestProjectScopeAndConsent(t *testing.T) {
	p, dir := openTestProject(t)
	outside := t.TempDir()
	err := os.WriteFile(filepath.Join(outside, "file"), []byte("out"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "external")); err != nil {
		t.Skip(err)
	}
	p.Command = func(context.Context, svcproto.RemoteWorkRun) (svcproto.RemoteWorkOutput, error) {
		t.Fatal("unexpected command")
		return svcproto.RemoteWorkOutput{}, nil
	}
	for _, call := range []svcproto.WorkspaceCall{
		testCall(Read, `{"path":"../file"}`), testCall(Read, `{"path":"/etc/hosts"}`), testCall(Read, `{"path":"external/file"}`),
		testCall(List, `{"path":"external"}`), testCall(Write, `{"path":"external/file","text":"changed"}`),
		testCall(Read, `{"path":"x","project":"another"}`), testCall("run_shell", `{}`),
		testCall(Write, `{"path":"denied","text":"x","approved":true}`),
		testCall(Run, `{"argv":["echo","x"],"env":[]}`), testCall(Run, `{"argv":["echo","x"],"path":"external"}`),
		testCall(Run, `{"argv":["echo","x"]}`), testCall(Write, `{"path":"denied","text":"x"}`),
		testCall(Write, `{"path":"denied","text":"x"}{}`), testCall(Grep, `{"pattern":"("}`),
	} {
		if _, err := p.Call(t.Context(), call); err == nil {
			t.Errorf("unexpected acceptance of %v", call)
		}
	}
	p.Review = func(context.Context, string, string) bool { return true }
	if _, err := p.Call(t.Context(), testCall(Write, `{"path":"external/missing","text":"x"}`)); err == nil {
		t.Fatal("write followed symlink")
	}
	if _, err := os.Stat(filepath.Join(dir, "denied")); !os.IsNotExist(err) {
		t.Fatal("unapproved write")
	}
	data, err := os.ReadFile(filepath.Join(outside, "file"))
	if err != nil || string(data) != "out" {
		t.Fatal("overwrote outside project")
	}
	if _, err := Open(string(filepath.Separator)); err == nil {
		t.Fatal("allowed filesystem root")
	}
}

func TestApprovalDoesNotOverwriteNewerEdit(t *testing.T) {
	p, dir := openTestProject(t)
	file := filepath.Join(dir, "live.txt")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	p.Review = func(context.Context, string, string) bool {
		if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
			t.Fatal(err)
		}
		return true
	}
	if _, err := p.Call(t.Context(), testCall(Edit, `{"path":"live.txt","old":"x","new":"remote"}`)); err == nil {
		t.Fatal("stale edit succeeded")
	}
	if data, _ := os.ReadFile(file); string(data) != "local" {
		t.Fatalf("stale edit replaced local change: %q", data)
	}
	ctx, cancel := context.WithCancel(t.Context())
	p.Review = func(context.Context, string, string) bool { cancel(); return true }
	if _, err := p.Call(ctx, testCall(Write, `{"path":"live.txt","text":"remote"}`)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestProjectReviewCoversEntireOperation(t *testing.T) {
	p, dir := openTestProject(t)
	p.Review = func(context.Context, string, string) bool {
		t.Fatal("requested approval with an incomplete preview")
		return false
	}
	call := testCall(Write, `{"path":"long","text":"`+strings.Repeat("a", MaxOutput)+`"}`)
	if _, err := p.Call(t.Context(), call); err == nil {
		t.Fatal("allowed a write larger than the preview")
	}
	preview := commandPreview("dir with spaces", []string{"tool", "two words", "", "\n", "abc", "$x"})
	if want := `"dir with spaces"` + "\n" + `tool "two words" "" "\n" abc "$x"`; preview != want {
		t.Fatalf("command does not preserve argument boundaries: %q", preview)
	}
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if home, err := Open(dir); err == nil {
		home.Close()
		t.Fatal("allowed a home directory as project")
	}
}

type recorder struct{ called chan string }

func (s recorder) Text(string) error { return nil }
func (s recorder) Tool(_ context.Context, name string, args json.RawMessage) (string, error) {
	s.called <- name + " " + string(args)
	return "hello", nil
}

func TestMCPBridge(t *testing.T) {
	stream := recorder{make(chan string, 2)}
	b, err := Listen(t.Context(), stream)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	send := func(token, origin, request string, status int, contains string) {
		t.Helper()
		r, err := http.NewRequest("POST", b.URL, strings.NewReader(request))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != status || !strings.Contains(string(data), contains) {
			t.Fatalf("unexpected %d %s", resp.StatusCode, data)
		}
	}
	call := `{"id":"x","method":"tools/call","params":{"name":"workspace_list","arguments":{}}}`
	send("", "", call, 403, "")
	send(b.Token, "https://example.org", call, 403, "")
	send(b.Token, "", `{"method":"notifications/initialized"}`, 202, "")
	send(b.Token, "", `{"id":0,"method":"initialize"}`, 200, "protocolVersion")
	send(b.Token, "", `{"id":1,"method":"tools/list"}`, 200, Read)
	send(b.Token, "", strings.ReplaceAll(call, List, "unrelated"), 200, `"isError":true`)
	send(b.Token, "", call, 200, `"text":"hello"`)
	if len(stream.called) != 1 || <-stream.called != List+" {}" {
		t.Fatal("unexpected forwarded calls")
	}
}
