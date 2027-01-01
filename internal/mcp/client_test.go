//go:build !windows

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The test binary doubles as a fake server when MCP_FAKE is set.
func TestMain(m *testing.M) {
	if mode := os.Getenv("MCP_FAKE"); mode != "" {
		fakeServer(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeServer(mode string) {
	var mu sync.Mutex
	send := func(v map[string]any) {
		v["jsonrpc"] = "2.0"
		data, _ := json.Marshal(v)
		mu.Lock()
		defer mu.Unlock()
		_, _ = os.Stdout.Write(append(data, '\n'))
	}
	var cancelled []string
	pong := make(chan string, 1)
	initialized := false
	if mode == "stubborn" {
		signal.Ignore(syscall.SIGTERM)
	}
	if pidFile := os.Getenv("MCP_CHILD_FILE"); pidFile != "" {
		child := exec.Command("sleep", "60")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr // keeps the pipes open
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600)
	}
	fmt.Println("a log line that is not JSON")
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			break
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Error  *rpcError       `json:"error"`
			Params struct {
				Name      string                     `json:"name"`
				Arguments map[string]any             `json:"arguments"`
				Cursor    string                     `json:"cursor"`
				RequestID json.Number                `json:"requestId"`
				Meta      map[string]json.RawMessage `json:"_meta"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			os.Exit(3)
		}
		result := func(r map[string]any) { send(map[string]any{"id": msg.ID, "result": r}) }
		fail := func(code int, data any) {
			send(map[string]any{"id": msg.ID, "error": map[string]any{"code": code, "message": "nope", "data": data}})
		}
		text := func(s string, isErr bool) {
			result(map[string]any{"isError": isErr, "content": []any{map[string]any{"type": "text", "text": s}}})
		}
		// A modern server needs _meta on every request.
		if mode == "modern" && len(msg.ID) > 0 && msg.Method != "" {
			if msg.Params.Meta["io.modelcontextprotocol/protocolVersion"] == nil ||
				msg.Params.Meta["io.modelcontextprotocol/clientCapabilities"] == nil {
				fail(-32602, nil)
				continue
			}
		}
		switch msg.Method {
		case "": // the client's reply to our request
			if msg.Error != nil {
				pong <- "error " + strconv.Itoa(msg.Error.Code)
			} else {
				pong <- "ok"
			}
		case "server/discover":
			switch mode {
			case "modern":
				result(map[string]any{"resultType": "complete", "supportedVersions": []string{modernVersion}})
			case "future":
				fail(codeBadProto, map[string]any{"supported": []string{"2099-01-01"}})
			case "silent":
			case "quits":
				os.Exit(1)
			default:
				fail(codeNoMethod, nil)
			}
		case "initialize":
			if mode == "modern" {
				fail(codeNoMethod, nil)
				continue
			}
			result(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}})
		case "notifications/initialized":
			initialized = true
		case "notifications/cancelled":
			cancelled = append(cancelled, msg.Params.RequestID.String())
		case "tools/list":
			if mode != "modern" && !initialized {
				fail(-32600, nil)
				continue
			}
			tool := func(name string) map[string]any {
				return map[string]any{"name": name, "inputSchema": map[string]any{"type": "object"}}
			}
			switch msg.Params.Cursor {
			case "":
				result(map[string]any{"tools": []any{tool("echo"), tool("")}, "nextCursor": "2"})
			case "2":
				result(map[string]any{"tools": []any{tool("fail"), tool("echo")}, "nextCursor": "3"})
			default:
				big := tool("toobig")
				big["inputSchema"] = map[string]any{"description": strings.Repeat("x", maxSchemaBytes)}
				result(map[string]any{"tools": []any{big, map[string]any{"name": "bare", "description": strings.Repeat("é", maxDescription)}}})
			}
		case "tools/call":
			switch msg.Params.Name {
			case "echo":
				data, _ := json.Marshal(msg.Params.Arguments)
				text(string(data), false)
			case "env":
				wd, _ := os.Getwd()
				text(os.Getenv("MCP_SECRET")+" "+wd, false)
			case "fail":
				text("it broke", true)
			case "rpcerr":
				fail(-32602, nil)
			case "input":
				result(map[string]any{"resultType": "input_required"})
			case "mixed":
				result(map[string]any{"content": []any{
					map[string]any{"type": "image", "mimeType": "image/png", "data": "AAAA"},
					map[string]any{"type": "resource", "resource": map[string]any{"uri": "file:///a", "text": "body"}},
					map[string]any{"type": "resource_link", "uri": "file:///b", "name": "b"},
				}})
			case "structured":
				result(map[string]any{"structuredContent": map[string]any{"n": 1}})
			case "big":
				text(strings.Repeat("é", maxResultBytes), false)
			case "huge":
				text(strings.Repeat("x", maxMessageBytes), false)
			case "ping", "roots":
				method := "ping"
				if msg.Params.Name == "roots" {
					method = "roots/list"
				}
				send(map[string]any{"id": "srv-1", "method": method})
				id := msg.ID
				go func() {
					send(map[string]any{"id": id, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": <-pong}}}})
				}()
			case "hang":
			case "cancelled":
				text(strings.Join(cancelled, ","), false)
			case "crash":
				fmt.Fprintln(os.Stderr, "boom with", os.Getenv("MCP_SECRET"))
				os.Exit(7)
			}
		}
	}
	if mode == "stubborn" {
		time.Sleep(time.Minute)
	}
}

func fakeConfig(mode string) ServerConfig {
	return ServerConfig{
		Name: mode, Command: os.Args[0], Enabled: true,
		Env: map[string]string{"MCP_FAKE": mode, "GORACE": "atexit_sleep_ms=0"},
	}
}

// shrink sets a bound for one test. Clean up clients before it is restored:
// call it before starting them.
func shrink[T any](t *testing.T, v *T, to T) {
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

func testCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func startFake(t *testing.T, cfg ServerConfig) *Client {
	t.Helper()
	c, err := Start(testCtx(t), cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func call(t *testing.T, c *Client, name, args string) Result {
	t.Helper()
	res, err := c.CallTool(testCtx(t), name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func TestHandshake(t *testing.T) {
	shrink(t, &probeTimeout, 200*time.Millisecond)
	for _, mode := range []string{"modern", "legacy", "silent", "quits"} {
		t.Run(mode, func(t *testing.T) {
			c := startFake(t, fakeConfig(mode))
			if c.modern.Load() != (mode == "modern") {
				t.Fatalf("modern = %v", c.modern.Load())
			}
			tools, err := c.ListTools(testCtx(t))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, tool := range tools {
				names = append(names, tool.Name)
			}
			if got := strings.Join(names, " "); got != "echo fail bare" {
				t.Fatalf("tools = %q", got)
			}
			bare := tools[2]
			if string(bare.InputSchema) != `{"type":"object"}` || len(bare.Description) > maxDescription {
				t.Fatalf("bare = %s, %d description bytes", bare.InputSchema, len(bare.Description))
			}
		})
	}
	if _, err := Start(testCtx(t), fakeConfig("future"), t.TempDir()); err == nil || !strings.Contains(err.Error(), "common protocol version") {
		t.Fatalf("future: %v", err)
	}
	for _, bad := range []string{"", "./server", "bin/server", "no-such-program-here"} {
		if _, err := Start(testCtx(t), ServerConfig{Command: bad}, t.TempDir()); err == nil {
			t.Fatalf("%q started", bad)
		}
	}
}

func TestCallResults(t *testing.T) {
	cfg := fakeConfig("legacy")
	cfg.Env["MCP_SECRET"] = "s3cret-value"
	dir := t.TempDir()
	c, err := Start(testCtx(t), cfg, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	if got := call(t, c, "echo", "{\n \"a\": \"x\\ny\"\n}"); got.Text != `{"a":"x\ny"}` || got.IsError || got.Truncated {
		t.Fatalf("echo = %+v", got)
	}
	if got := call(t, c, "echo", ""); got.Text != "{}" {
		t.Fatalf("no args = %+v", got)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if got := call(t, c, "env", "{}"); got.Text != "s3cret-value "+real {
		t.Fatalf("env = %q", got.Text)
	}
	if got := call(t, c, "fail", "{}"); !got.IsError || got.Text != "it broke" {
		t.Fatalf("fail = %+v", got)
	}
	want := "[image image/png omitted, 4 base64 bytes]\nbody\n[resource link b file:///b]"
	if got := call(t, c, "mixed", "{}"); got.Text != want {
		t.Fatalf("mixed = %q", got.Text)
	}
	if got := call(t, c, "structured", "{}"); got.Text != `{"n":1}` {
		t.Fatalf("structured = %q", got.Text)
	}
	if got := call(t, c, "ping", "{}"); got.Text != "ok" {
		t.Fatalf("ping = %q", got.Text)
	}
	if got := call(t, c, "roots", "{}"); got.Text != "error -32601" {
		t.Fatalf("roots = %q", got.Text)
	}
	for _, tc := range [][2]string{{"rpcerr", "{}"}, {"input", "{}"}, {"echo", "[1]"}, {"echo", "{"}} {
		if _, err := c.CallTool(testCtx(t), tc[0], json.RawMessage(tc[1])); err == nil {
			t.Fatalf("%v: no error", tc)
		}
	}
}

func TestOversizedOutput(t *testing.T) {
	shrink(t, &maxMessageBytes, 256<<10)
	c := startFake(t, fakeConfig("modern"))
	got := call(t, c, "big", "{}")
	if !got.Truncated || len(got.Text) > maxResultBytes || !strings.HasSuffix(got.Text, "é") {
		t.Fatalf("big = %d bytes, truncated %v", len(got.Text), got.Truncated)
	}
	if _, err := c.CallTool(testCtx(t), "huge", nil); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatalf("huge: %v", err)
	}
	if got := call(t, c, "echo", "{}"); got.Text != "{}" {
		t.Fatalf("after huge = %+v", got)
	}
}

func TestTimeoutAndCancel(t *testing.T) {
	c := startFake(t, fakeConfig("legacy"))
	ctx, cancel := context.WithCancel(testCtx(t))
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := c.CallTool(ctx, "hang", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	shrink(t, &callTimeout, 300*time.Millisecond)
	if _, err := c.CallTool(testCtx(t), "hang", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	callTimeout = 10 * time.Second
	if got := call(t, c, "cancelled", "{}"); len(strings.Split(got.Text, ",")) != 2 {
		t.Fatalf("server saw cancellations %q", got.Text)
	}
}

func TestStartupTimeout(t *testing.T) {
	shrink(t, &probeTimeout, 50*time.Millisecond)
	shrink(t, &startTimeout, 500*time.Millisecond)
	shrink(t, &exitGrace, 100*time.Millisecond)
	_, err := Start(testCtx(t), ServerConfig{Command: "sleep", Args: []string{"60"}}, t.TempDir())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestServerCrash(t *testing.T) {
	cfg := fakeConfig("legacy")
	cfg.Env["MCP_SECRET"] = "s3cret-value"
	c := startFake(t, cfg)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, name := range []string{"hang", "crash"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = c.CallTool(testCtx(t), name, nil)
		}()
		time.Sleep(100 * time.Millisecond)
	}
	wg.Wait()
	for _, err := range append(errs, func() error { _, err := c.CallTool(testCtx(t), "echo", nil); return err }()) {
		if err == nil || !strings.Contains(err.Error(), "(exit status 7): boom with ***") {
			t.Fatalf("err = %v", err)
		}
	}
}

// gone reports whether the process has ended; a zombie counts.
func gone(pid int) bool {
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}
	defer func() { _ = f.Close() }()
	data, _ := io.ReadAll(f)
	return strings.Contains(string(data), ") Z ")
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !gone(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still running", pid)
		}
	}
}

func TestCloseKillsProcesses(t *testing.T) {
	shrink(t, &exitGrace, 100*time.Millisecond)
	shrink(t, &termGrace, 100*time.Millisecond)
	for _, mode := range []string{"legacy", "stubborn"} {
		t.Run(mode, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			cfg := fakeConfig(mode)
			cfg.Env["MCP_CHILD_FILE"] = pidFile
			c := startFake(t, cfg)
			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			child, _ := strconv.Atoi(string(data))
			if gone(child) {
				t.Fatal("child not running")
			}
			var wg sync.WaitGroup
			for range 3 {
				wg.Add(1)
				go func() { defer wg.Done(); _ = c.Close() }()
			}
			wg.Wait()
			waitGone(t, c.proc.Pid)
			waitGone(t, child)
			if _, err := c.CallTool(testCtx(t), "echo", nil); !errors.Is(err, errClosed) {
				t.Fatalf("after close: %v", err)
			}
		})
	}
}

func TestConcurrentCalls(t *testing.T) {
	c := startFake(t, fakeConfig("modern"))
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			args := fmt.Sprintf(`{"i":%d,"pad":%q}`, i, strings.Repeat("p", i*1000))
			res, err := c.CallTool(testCtx(t), "echo", json.RawMessage(args))
			if err != nil || res.Text != args {
				t.Errorf("call %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
}
