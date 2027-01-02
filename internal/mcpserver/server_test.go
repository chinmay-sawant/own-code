package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type reply struct {
	ID     any             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type client struct {
	t   *testing.T
	in  *io.PipeWriter
	out *bufio.Reader
}

func start(t *testing.T, root string) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := Serve(context.Background(), root, inR, outW)
		_ = outW.Close()
		done <- err
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Serve did not return after input closed")
		}
	})
	return &client{t: t, in: inW, out: bufio.NewReader(outR)}
}

func (c *client) send(line string) reply {
	c.t.Helper()
	go func() { _, _ = io.WriteString(c.in, line+"\n") }()
	data, err := c.out.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("read: %v", err)
	}
	var r reply
	if err := json.Unmarshal(data, &r); err != nil {
		c.t.Fatalf("bad reply %s: %v", data, err)
	}
	return r
}

func (c *client) call(name string, args any) (string, bool) {
	c.t.Helper()
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}})
	r := c.send(string(line))
	if r.Error != nil {
		c.t.Fatalf("%s: %+v", name, r.Error)
	}
	var result struct {
		Content []struct{ Text string }
		IsError bool
	}
	if err := json.Unmarshal(r.Result, &result); err != nil || len(result.Content) != 1 {
		c.t.Fatalf("%s: bad result %s", name, r.Result)
	}
	return result.Content[0].Text, result.IsError
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

const leak = "LEAKED_VALUE"

// repo is a git repository with changes, secrets, ignored files and symlinks
// that point outside it.
func repo(t *testing.T) string {
	t.Helper()
	outside := t.TempDir()
	write(t, outside, "outside.txt", leak+" outside\n")
	write(t, outside, "out_test.go", "package a\nimport \"testing\"\nfunc Test"+leak+"(t *testing.T) {}\n")
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.com/a\n\ngo 1.26\n")
	write(t, dir, "a.go", "package a\n\ntype T struct{}\n\nfunc (t *T) Hello() {}\n\nfunc Add(x, y int) int { return x + y }\n")
	write(t, dir, "a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {}\n")
	write(t, dir, ".env", "KEY="+leak+"\n")
	write(t, dir, ".gitignore", "ignored.txt\n")
	write(t, dir, "zz.txt", "old\n")
	write(t, dir, "kind", "regular\n")
	git(t, dir, "init", "-q")
	git(t, dir, "add", "-A", "-f")
	git(t, dir, "commit", "-qm", "one")
	write(t, dir, "ignored.txt", leak+" ignored\n")
	write(t, dir, "a.go", "package a\n\ntype T struct{}\n\nfunc (t *T) Hello() {}\n\nfunc Add(x, y int) int { return y + x }\n")
	// A file that became a symlink has two patches under one name, ahead of
	// the sensitive file.
	if err := os.Remove(filepath.Join(dir, "kind")); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"kind":        "a.go",
		"escape.txt":  filepath.Join(outside, "outside.txt"),
		"escdir":      outside,
		"out_test.go": filepath.Join(outside, "out_test.go"),
		"env.txt":     ".env",
		"ig.txt":      "ignored.txt",
		"gitconf":     ".git/config",
		"inside.go":   "a.go",
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
	}
	write(t, dir, ".env", "KEY="+leak+"2\n")
	write(t, dir, "zz.txt", "new\n")
	write(t, dir, "fresh.txt", "brand new\n")
	write(t, dir, "secrets/x.txt", leak+" secret\n")
	return dir
}

func TestProtocol(t *testing.T) {
	c := start(t, t.TempDir())
	r := c.send(`{"jsonrpc":"2.0","id":"i","method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if r.ID != "i" || !strings.Contains(string(r.Result), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("initialize: %s", r.Result)
	}
	r = c.send(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if !strings.Contains(string(r.Result), protocolVersions[0]) {
		t.Fatalf("version fallback: %s", r.Result)
	}
	// Notifications and stray responses get no reply: the next reply is ping's.
	_, _ = io.WriteString(c.in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n\n")
	_, _ = io.WriteString(c.in, `{"jsonrpc":"2.0","id":9,"result":{}}`+"\n")
	if r = c.send(`{"jsonrpc":"2.0","id":3,"method":"ping"}`); r.ID != float64(3) || r.Error != nil {
		t.Fatalf("ping: %+v", r)
	}
	r = c.send(`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)
	var list struct {
		Tools []struct {
			Name        string
			InputSchema map[string]any
		}
	}
	if err := json.Unmarshal(r.Result, &list); err != nil || len(list.Tools) != len(tools) || list.Tools[0].InputSchema["type"] != "object" {
		t.Fatalf("tools/list: %v %s", err, r.Result)
	}
	for line, code := range map[string]int{
		`{not json`: codeParse,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`:                                        codeInvalidRequest,
		`{"id":1,"method":"ping"}`:                                                          codeInvalidRequest,
		`{"jsonrpc":"2.0","id":{},"method":"ping"}`:                                         codeInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`:                                codeNoMethod,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"rm"}}`:             codeInvalidParams,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":7}`:                         codeInvalidParams,
		`{"jsonrpc":"2.0","id":1,"method":"ping","x":"` + strings.Repeat("a", 3<<20) + `"}`: codeInvalidRequest,
	} {
		if r = c.send(line); r.Error == nil || r.Error.Code != code {
			t.Errorf("%.60s: got %+v, want %d", line, r.Error, code)
		}
	}
	if r = c.send(`{"jsonrpc":"2.0","id":5,"method":"ping"}`); r.Error != nil {
		t.Fatal("server did not survive bad input")
	}
	if text, isError := c.call("read_file", map[string]any{"path": "x", "nope": 1}); !isError || !strings.Contains(text, "invalid arguments") {
		t.Errorf("unknown argument: %q", text)
	}
	if text, isError := c.call("list_changes", nil); !isError || !strings.Contains(text, "not inside a git") {
		t.Errorf("no repository: %q", text)
	}
}

func TestTools(t *testing.T) {
	dir := repo(t)
	c := start(t, dir)
	for _, tc := range []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"list_changes", nil, []string{`"a.go" +1 -1`, `"fresh.txt" new`, "sensitive file(s) not shown"}},
		{"get_diff", nil, []string{"return y + x", "+brand new", "+new"}},
		{"get_diff", map[string]any{"path": "zz.txt"}, []string{`=== "zz.txt"`, "-old"}},
		{"search_code", map[string]any{"query": "func add", "path": "a.go"}, []string{"a.go:7:1: func Add"}},
		{"search_code", map[string]any{"query": `func \(t`, "regex": true}, []string{"a.go:5:1:"}},
		{"read_file", map[string]any{"path": "a.go", "start_line": 3, "line_count": 1}, []string{"    3 type T struct{}", "start_line=4"}},
		{"read_file", map[string]any{"path": "inside.go", "line_count": 1}, []string{"package a"}},
		{"go_symbols", map[string]any{"name": "hello"}, []string{"a.go:5: method T.Hello"}},
		{"list_go_tests", nil, []string{"a_test.go:5: test TestAdd (package example.com/a)"}},
	} {
		text, isError := c.call(tc.tool, tc.args)
		for _, want := range tc.want {
			if isError || !strings.Contains(text, want) {
				t.Errorf("%s %v: missing %q in:\n%s", tc.tool, tc.args, want, text)
			}
		}
		if strings.Contains(text, leak) {
			t.Errorf("%s %v leaked:\n%s", tc.tool, tc.args, text)
		}
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", "two")
	text, isError := c.call("get_diff", map[string]any{"scope": "committed", "base": "HEAD~1"})
	if isError || !strings.Contains(text, "return y + x") || strings.Contains(text, leak+"2") {
		t.Errorf("committed diff:\n%s", text)
	}
}

func TestReviewChanges(t *testing.T) {
	dir := repo(t)
	c := start(t, dir)
	review := func(args map[string]any, want, not []string) {
		t.Helper()
		text, isError := c.call("review_changes", args)
		if isError || strings.Contains(text, leak) {
			t.Errorf("%v: %s", args, text)
		}
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%v: missing %q in:\n%s", args, w, text)
			}
		}
		for _, n := range not {
			if strings.Contains(text, n) {
				t.Errorf("%v: unwanted %q in:\n%s", args, n, text)
			}
		}
	}
	// Nothing staged: every uncommitted change, with the instructions.
	review(nil, []string{"yourself: uncommitted changes", "- Concurrency:", "return y + x", "+brand new"}, nil)
	git(t, dir, "add", "zz.txt")
	review(nil, []string{"yourself: staged changes", `=== "zz.txt"`}, []string{"return y + x"})
	review(map[string]any{"scope": "working"}, []string{"return y + x"}, nil)
	git(t, dir, "commit", "-qm", "two")
	review(map[string]any{"base": "HEAD~1"}, []string{"..HEAD", `=== "zz.txt"`}, []string{"return y + x"})
	review(map[string]any{"scope": "staged"}, []string{"Nothing to review"}, []string{"Check for"})
	// Files that do not fit are named instead of cut off.
	for _, name := range []string{"big1.txt", "big2.txt"} {
		write(t, dir, name, strings.Repeat("a line of text\n", 4000))
	}
	git(t, dir, "add", "big1.txt", "big2.txt")
	review(nil, []string{`=== "big1.txt"`, `ask for each with path: "big2.txt"]`}, []string{"output truncated"})
}

func TestRefusedPaths(t *testing.T) {
	dir := repo(t)
	c := start(t, dir)
	for _, p := range []string{
		"../outside.txt", "a/../../x", "/etc/passwd", `..\x`, "a.go\x00", ".env", "secrets/x.txt", "ignored.txt",
		".git/config", "escape.txt", "escdir/outside.txt", "env.txt", "ig.txt", "gitconf", ".", "nope",
	} {
		if text, isError := c.call("read_file", map[string]any{"path": p}); !isError || strings.Contains(text, leak) {
			t.Errorf("read_file %q allowed: %s", p, text)
		}
	}
	for _, tool := range []string{"search_code", "go_symbols", "list_go_tests", "get_diff", "review_changes"} {
		args := map[string]any{"path": "../"}
		if tool == "search_code" {
			args["query"] = "x"
		}
		if text, isError := c.call(tool, args); !isError {
			t.Errorf("%s accepted a path outside: %s", tool, text)
		}
	}
	text, _ := c.call("search_code", map[string]any{"query": leak})
	if text != "No matches." {
		t.Errorf("search leaked:\n%s", text)
	}
	if text, isError := c.call("get_diff", map[string]any{"scope": "committed", "base": "--output=/tmp/x"}); !isError {
		t.Errorf("option as revision accepted: %s", text)
	}
}

func TestRepositoryConfigRunsNothing(t *testing.T) {
	dir := repo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	run := "touch " + marker + "; cat"
	write(t, dir, ".gitattributes", "*.txt filter=evil diff=evil\n*.md filter=a=b\n")
	write(t, dir, "n.md", "one\n")
	git(t, dir, "add", "n.md")
	git(t, dir, "commit", "-q", "-m", "md")
	write(t, dir, "n.md", "two\n")
	git(t, dir, "config", "filter.a=b.clean", run)
	for key, value := range map[string]string{
		"core.fsmonitor": run, "filter.evil.clean": run, "filter.evil.process": run,
		"diff.external": run, "diff.evil.textconv": run, "diff.evil.command": run,
	} {
		git(t, dir, "config", key, value)
	}
	c := start(t, dir)
	for _, name := range []string{"list_changes", "get_diff", "review_changes", "go_symbols"} {
		if text, isError := c.call(name, nil); isError {
			t.Errorf("%s: %s", name, text)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a program named by the repository ran")
	}
}
