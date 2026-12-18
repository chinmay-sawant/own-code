package dap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type oneByteReader struct{ r io.Reader }

func (o oneByteReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return o.r.Read(p[:1])
}

func TestFramingErrorsAndCleanEOF(t *testing.T) {
	cases := map[string]struct {
		in      string
		wantErr error
	}{
		"missing length":   {in: "X-Custom: 1\r\n\r\n{}"},
		"malformed header": {in: "NotAHeader\r\n\r\n{}"},
		"bad length":       {in: "Content-Length: abc\r\n\r\n"},
		"negative length":  {in: "Content-Length: -5\r\n\r\n"},
		"huge length":      {in: fmt.Sprintf("Content-Length: %d\r\n\r\n", maxMessageSize+1)},
		"truncated header": {in: "Content-Length: 2\r\n", wantErr: io.ErrUnexpectedEOF},
		"truncated body":   {in: "Content-Length: 10\r\n\r\n{}", wantErr: io.ErrUnexpectedEOF},
		"bad json":         {in: "Content-Length: 3\r\n\r\nxyz"},
		"clean eof":        {in: "", wantErr: io.EOF},
	}
	for name, tc := range cases {
		_, err := NewConn(strings.NewReader(tc.in), io.Discard).Read()
		if err == nil {
			t.Fatalf("%s: expected error, got nil", name)
		}
		if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s: got err %v, want %v", name, err, tc.wantErr)
		}
	}
}

func TestFramingRoundTripMultibyteAndSplit(t *testing.T) {
	var buf bytes.Buffer
	w := NewConn(strings.NewReader(""), &buf)

	reqArgs, _ := json.Marshal(EvaluateArguments{Expression: `"😀é"`, FrameID: 1})
	if err := w.Write(&Request{
		ProtocolMessage: ProtocolMessage{Seq: 1, Type: MessageTypeRequest},
		Command:         "evaluate",
		Arguments:       reqArgs,
	}); err != nil {
		t.Fatal(err)
	}
	respBody, _ := json.Marshal(EvaluateResponseBody{Result: `"😀é"`})
	if err := w.Write(&Response{
		ProtocolMessage: ProtocolMessage{Seq: 1, Type: MessageTypeResponse},
		RequestSeq:      1,
		Success:         true,
		Command:         "evaluate",
		Body:            respBody,
	}); err != nil {
		t.Fatal(err)
	}
	evBody, _ := json.Marshal(OutputEventBody{Category: "stdout", Output: "hello 😀\n"})
	if err := w.Write(&Event{
		ProtocolMessage: ProtocolMessage{Seq: 2, Type: MessageTypeEvent},
		Event:           "output",
		Body:            evBody,
	}); err != nil {
		t.Fatal(err)
	}

	r := NewConn(oneByteReader{bytes.NewReader(buf.Bytes())}, io.Discard)
	m1, err := r.Read()
	if err != nil || !m1.IsRequest() || m1.Command != "evaluate" || !strings.Contains(string(m1.Arguments), "😀é") {
		t.Fatalf("req: %v %+v", err, m1)
	}
	m2, err := r.Read()
	if err != nil || !m2.IsResponse() || !m2.Success || m2.RequestSeq != 1 {
		t.Fatalf("resp: %v %+v", err, m2)
	}
	m3, err := r.Read()
	if err != nil || !m3.IsEvent() || m3.Event != "output" || !strings.Contains(string(m3.Body), "😀") {
		t.Fatalf("ev: %v %+v", err, m3)
	}
	if _, err := r.Read(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestLaunchAndAttachExtraJSON(t *testing.T) {
	rawLaunch, err := json.Marshal(LaunchRequestArguments{
		Program: "main.go",
		Mode:    "debug",
		Extra:   map[string]any{"showGlobalVariables": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotLaunch map[string]any
	if err := json.Unmarshal(rawLaunch, &gotLaunch); err != nil {
		t.Fatal(err)
	}
	if gotLaunch["program"] != "main.go" || gotLaunch["mode"] != "debug" || gotLaunch["showGlobalVariables"] != true {
		t.Fatalf("unexpected launch JSON: %s", rawLaunch)
	}

	rawAttach, err := json.Marshal(AttachRequestArguments{
		Mode:      "local",
		ProcessID: 4242,
		Extra:     map[string]any{"waitFor": "app"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotAttach map[string]any
	if err := json.Unmarshal(rawAttach, &gotAttach); err != nil {
		t.Fatal(err)
	}
	if gotAttach["mode"] != "local" || gotAttach["processId"] != float64(4242) || gotAttach["waitFor"] != "app" {
		t.Fatalf("unexpected attach JSON: %s", rawAttach)
	}
}

type fakeAdapter struct {
	conn *Conn
	sw   io.WriteCloser

	mu       sync.Mutex
	seq      int64
	commands []string
	reverse  []Response
}

func (f *fakeAdapter) nextSeq() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	return f.seq
}

func (f *fakeAdapter) recordCommand(cmd string) {
	f.mu.Lock()
	f.commands = append(f.commands, cmd)
	f.mu.Unlock()
}

func (f *fakeAdapter) recordedCommands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commands...)
}

func (f *fakeAdapter) sendResponse(req Request, ok bool, msg string, body any) error {
	var rawBody json.RawMessage
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rawBody = b
	}
	return f.conn.Write(&Response{
		ProtocolMessage: ProtocolMessage{Seq: f.nextSeq(), Type: MessageTypeResponse},
		RequestSeq:      req.Seq,
		Success:         ok,
		Command:         req.Command,
		Message:         msg,
		Body:            rawBody,
	})
}

func (f *fakeAdapter) sendEvent(name string, body any) error {
	var rawBody json.RawMessage
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rawBody = b
	}
	return f.conn.Write(&Event{
		ProtocolMessage: ProtocolMessage{Seq: f.nextSeq(), Type: MessageTypeEvent},
		Event:           name,
		Body:            rawBody,
	})
}

func newFakePair(t *testing.T, opt Options) (*Client, *fakeAdapter) {
	t.Helper()
	cr, sw := io.Pipe() // adapter -> client
	sr, cw := io.Pipe() // client -> adapter
	fa := &fakeAdapter{
		conn: NewConn(sr, sw),
		sw:   sw,
	}

	go func() {
		defer func() { _ = sw.Close() }()
		for {
			m, err := fa.conn.Read()
			if err != nil {
				return
			}
			if m.IsResponse() {
				fa.mu.Lock()
				fa.reverse = append(fa.reverse, m.AsResponse())
				fa.mu.Unlock()
				continue
			}
			if !m.IsRequest() {
				continue
			}
			req := m.AsRequest()
			fa.recordCommand(req.Command)

			switch req.Command {
			case "initialize":
				_ = fa.sendResponse(req, true, "", Capabilities{
					SupportsConfigurationDoneRequest: true,
					SupportsTerminateRequest:         true,
					SupportsCancelRequest:            true,
					SupportsEvaluateForHovers:        true,
				})
				_ = fa.sendEvent("initialized", nil)
			case "setBreakpoints":
				var args SetBreakpointsArguments
				_ = json.Unmarshal(req.Arguments, &args)
				bps := make([]Breakpoint, len(args.Breakpoints))
				for i, sb := range args.Breakpoints {
					bps[i] = Breakpoint{
						ID:       i + 1,
						Verified: true,
						Source:   &args.Source,
						Line:     sb.Line,
					}
				}
				_ = fa.sendResponse(req, true, "", SetBreakpointsResponseBody{Breakpoints: bps})
			case "launch", "attach":
				_ = fa.sendResponse(req, true, "", nil)
			case "configurationDone":
				_ = fa.sendResponse(req, true, "", nil)
				_ = fa.sendEvent("stopped", StoppedEventBody{
					Reason:            "breakpoint",
					ThreadID:          1,
					AllThreadsStopped: true,
					HitBreakpointIDs:  []int{1},
				})
			case "threads":
				_ = fa.sendResponse(req, true, "", ThreadsResponseBody{
					Threads: []Thread{{ID: 1, Name: "main"}},
				})
			case "stackTrace":
				_ = fa.sendResponse(req, true, "", StackTraceResponseBody{
					StackFrames: []StackFrame{{
						ID:     10,
						Name:   "main.main",
						Source: &Source{Name: "main.go", Path: "/tmp/proj/main.go"},
						Line:   12,
						Column: 1,
					}},
					TotalFrames: 1,
				})
			case "scopes":
				_ = fa.sendResponse(req, true, "", ScopesResponseBody{
					Scopes: []Scope{{Name: "Locals", VariablesReference: 100}},
				})
			case "variables":
				_ = fa.sendResponse(req, true, "", VariablesResponseBody{
					Variables: []Variable{{Name: "x", Value: "42", Type: "int"}},
				})
			case "evaluate":
				var args EvaluateArguments
				_ = json.Unmarshal(req.Arguments, &args)
				if args.Expression == "bad_expr" {
					_ = fa.sendResponse(req, false, "unknown identifier", nil)
					continue
				}
				_ = fa.sendResponse(req, true, "", EvaluateResponseBody{Result: "43", Type: "int"})
			case "continue":
				_ = fa.sendResponse(req, true, "", ContinueResponseBody{AllThreadsContinued: true})
				_ = fa.sendEvent("output", OutputEventBody{Category: "stdout", Output: "done\n"})
			case "next", "stepIn", "stepOut":
				_ = fa.sendResponse(req, true, "", nil)
				_ = fa.sendEvent("stopped", StoppedEventBody{Reason: "step", ThreadID: 1})
			case "pause":
				_ = fa.sendResponse(req, true, "", nil)
				_ = fa.sendEvent("stopped", StoppedEventBody{Reason: "pause", ThreadID: 1})
			case "terminate":
				_ = fa.sendResponse(req, true, "", nil)
				_ = fa.sendEvent("exited", ExitedEventBody{ExitCode: 0})
				_ = fa.sendEvent("terminated", TerminatedEventBody{})
			case "disconnect":
				_ = fa.sendResponse(req, true, "", nil)
				return
			case "slow":
				// Intentionally never answers to test context cancellation / close.
			case "reverseTest":
				_ = fa.conn.Write(&Request{
					ProtocolMessage: ProtocolMessage{Seq: fa.nextSeq(), Type: MessageTypeRequest},
					Command:         "runInTerminal",
				})
				_ = fa.sendResponse(req, true, "", nil)
			case "cancel":
				// Best-effort cancellation notification; no response required here.
			default:
				_ = fa.sendResponse(req, false, "unknown command", nil)
			}
		}
	}()

	c := NewClient(cr, cw, opt)
	t.Cleanup(c.Close)
	return c, fa
}

func waitForEvent(t *testing.T, ctx context.Context, ch <-chan Event, name string) Event {
	t.Helper()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("events channel closed before %q arrived", name)
			}
			if ev.Event == name {
				return ev
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %q event: %v", name, ctx.Err())
		}
	}
}

func TestFullFakeDAPSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var cbMu sync.Mutex
	var cbEvents []string
	var callbackThreads []Thread

	var client *Client
	client, fa := newFakePair(t, Options{
		OnEvent: func(ev Event) {
			cbMu.Lock()
			cbEvents = append(cbEvents, ev.Event)
			cbMu.Unlock()
			// Verify OnEvent can issue synchronous Client calls without deadlocking readLoop.
			if ev.Event == "stopped" && len(callbackThreads) == 0 {
				th, err := client.Threads(ctx)
				if err == nil {
					cbMu.Lock()
					callbackThreads = th
					cbMu.Unlock()
				}
			}
		},
	})

	caps, err := client.Initialize(ctx, InitializeRequestArguments{
		ClientID:      "own-code",
		AdapterID:     "go",
		LinesStartAt1: true,
	})
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if !caps.SupportsConfigurationDoneRequest || !client.Capabilities().SupportsTerminateRequest {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	waitForEvent(t, ctx, client.Events(), "initialized")

	bps, err := client.SetBreakpoints(ctx, SetBreakpointsArguments{
		Source:      Source{Name: "main.go", Path: "/tmp/proj/main.go"},
		Breakpoints: []SourceBreakpoint{{Line: 12}},
	})
	if err != nil || len(bps) != 1 || !bps[0].Verified || bps[0].Line != 12 {
		t.Fatalf("SetBreakpoints: %v %+v", err, bps)
	}

	if err := client.Launch(ctx, LaunchRequestArguments{Program: "/tmp/proj", Mode: "debug"}); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := client.ConfigurationDone(ctx); err != nil {
		t.Fatalf("ConfigurationDone: %v", err)
	}

	stoppedEv := waitForEvent(t, ctx, client.Events(), "stopped")
	var stopped StoppedEventBody
	if err := json.Unmarshal(stoppedEv.Body, &stopped); err != nil {
		t.Fatalf("decode stopped: %v", err)
	}
	if stopped.Reason != "breakpoint" || stopped.ThreadID != 1 {
		t.Fatalf("unexpected stopped body: %+v", stopped)
	}

	threads, err := client.Threads(ctx)
	if err != nil || len(threads) != 1 || threads[0].Name != "main" {
		t.Fatalf("Threads: %v %+v", err, threads)
	}

	st, err := client.StackTrace(ctx, StackTraceArguments{ThreadID: 1})
	if err != nil || len(st.StackFrames) != 1 || st.StackFrames[0].Name != "main.main" {
		t.Fatalf("StackTrace: %v %+v", err, st)
	}

	scopes, err := client.Scopes(ctx, ScopesArguments{FrameID: st.StackFrames[0].ID})
	if err != nil || len(scopes) != 1 || scopes[0].VariablesReference != 100 {
		t.Fatalf("Scopes: %v %+v", err, scopes)
	}

	vars, err := client.Variables(ctx, VariablesArguments{VariablesReference: scopes[0].VariablesReference})
	if err != nil || len(vars) != 1 || vars[0].Name != "x" || vars[0].Value != "42" {
		t.Fatalf("Variables: %v %+v", err, vars)
	}

	evalBody, err := client.Evaluate(ctx, EvaluateArguments{Expression: "x + 1", FrameID: 10, Context: "repl"})
	if err != nil || evalBody.Result != "43" {
		t.Fatalf("Evaluate: %v %+v", err, evalBody)
	}

	_, err = client.Evaluate(ctx, EvaluateArguments{Expression: "bad_expr", FrameID: 10})
	var respErr *ResponseError
	if !errors.As(err, &respErr) || respErr.Command != "evaluate" || respErr.Message != "unknown identifier" {
		t.Fatalf("expected ResponseError, got %v", err)
	}

	cont, err := client.Continue(ctx, ContinueArguments{ThreadID: 1})
	if err != nil || !cont.AllThreadsContinued {
		t.Fatalf("Continue: %v %+v", err, cont)
	}
	outEv := waitForEvent(t, ctx, client.Events(), "output")
	var outBody OutputEventBody
	if err := json.Unmarshal(outEv.Body, &outBody); err != nil || outBody.Output != "done\n" {
		t.Fatalf("OutputEventBody: %v %+v", err, outBody)
	}

	if err := client.Next(ctx, NextArguments{ThreadID: 1}); err != nil {
		t.Fatalf("Next: %v", err)
	}
	waitForEvent(t, ctx, client.Events(), "stopped")

	if err := client.StepIn(ctx, StepInArguments{ThreadID: 1}); err != nil {
		t.Fatalf("StepIn: %v", err)
	}
	waitForEvent(t, ctx, client.Events(), "stopped")

	if err := client.StepOut(ctx, StepOutArguments{ThreadID: 1}); err != nil {
		t.Fatalf("StepOut: %v", err)
	}
	waitForEvent(t, ctx, client.Events(), "stopped")

	if err := client.Pause(ctx, PauseArguments{ThreadID: 1}); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	waitForEvent(t, ctx, client.Events(), "stopped")

	if err := client.Call(ctx, "reverseTest", nil, nil); err != nil {
		t.Fatalf("reverseTest: %v", err)
	}

	if err := client.Terminate(ctx, TerminateArguments{}); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	exEv := waitForEvent(t, ctx, client.Events(), "exited")
	var exBody ExitedEventBody
	if err := json.Unmarshal(exEv.Body, &exBody); err != nil || exBody.ExitCode != 0 {
		t.Fatalf("ExitedEventBody: %v %+v", err, exBody)
	}
	waitForEvent(t, ctx, client.Events(), "terminated")

	if err := client.Disconnect(ctx, DisconnectArguments{TerminateDebuggee: true}); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	<-client.Done()
	client.Close()

	cbMu.Lock()
	gotCB := append([]string(nil), cbEvents...)
	gotCBThreads := append([]Thread(nil), callbackThreads...)
	cbMu.Unlock()
	if len(gotCB) == 0 || len(gotCBThreads) != 1 || gotCBThreads[0].Name != "main" {
		t.Fatalf("OnEvent callback check failed: events=%v threads=%v", gotCB, gotCBThreads)
	}

	fa.mu.Lock()
	revCount := len(fa.reverse)
	fa.mu.Unlock()
	if revCount != 1 || fa.reverse[0].Success {
		t.Fatalf("expected 1 failed reverse-request response, got %+v", fa.reverse)
	}

	if _, err := client.Threads(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed after adapter exit, got %v", err)
	}
}

func TestCancelAndClosedStream(t *testing.T) {
	c, fa := newFakePair(t, Options{})
	ctx := context.Background()
	if _, err := c.Initialize(ctx, InitializeRequestArguments{AdapterID: "go"}); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	cancelCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	if err := c.Call(cancelCtx, "slow", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	// Verify best-effort cancel request was emitted because fakeAdapter sets SupportsCancelRequest.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(fa.recordedCommands(), ","), "cancel") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(strings.Join(fa.recordedCommands(), ","), "cancel") {
		t.Fatalf("expected cancel request in %v", fa.recordedCommands())
	}

	// Closing adapter stream unblocks pending calls with ErrClosed.
	errc := make(chan error, 1)
	go func() {
		errc <- c.Call(context.Background(), "slow", nil, nil)
	}()
	time.Sleep(30 * time.Millisecond)
	_ = fa.sw.Close()

	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("expected ErrClosed, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending call was not unblocked on stream close")
	}
}

func goMinorVersion() int {
	v := strings.TrimPrefix(runtime.Version(), "go1.")
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			v = v[:i]
			break
		}
	}
	n, _ := strconv.Atoi(v)
	return n
}

func TestDelveDAPIntegration(t *testing.T) {
	dlvPath, err := exec.LookPath("dlv")
	if err != nil {
		t.Skip("dlv not installed")
	}

	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte("module example.com/daptest\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(tmpDir, "main.go")
	src := `package main

import "fmt"

func add(a, b int) int {
	return a + b
}

func main() {
	x := add(20, 22)
	fmt.Println(x)
}
`
	if err := os.WriteFile(mainPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, dlvPath, "dap", "--check-go-version=false", "--client-addr="+ln.Addr().String())
	cmd.Dir = tmpDir
	if goMinorVersion() >= 25 {
		// Go 1.25+ defaults to DWARF 5; older Delve builds need nodwarf5 to read locals.
		cmd.Env = append(os.Environ(), "GOEXPERIMENT=nodwarf5")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dlv dap: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	type acceptRes struct {
		conn net.Conn
		err  error
	}
	accCh := make(chan acceptRes, 1)
	go func() {
		c, aerr := ln.Accept()
		accCh <- acceptRes{conn: c, err: aerr}
	}()

	var conn net.Conn
	select {
	case res := <-accCh:
		if res.err != nil {
			t.Fatalf("accept dlv connection: %v (stderr: %s)", res.err, stderr.String())
		}
		conn = res.conn
	case <-ctx.Done():
		t.Fatalf("timed out waiting for dlv connection (stderr: %s)", stderr.String())
	}

	client := NewClient(conn, conn, Options{
		Log: func(format string, args ...any) {
			t.Logf(format, args...)
		},
	})
	defer client.Close()

	if _, err := client.Initialize(ctx, InitializeRequestArguments{
		ClientID:        "own-code-test",
		AdapterID:       "go",
		LinesStartAt1:   true,
		ColumnsStartAt1: true,
		PathFormat:      "path",
	}); err != nil {
		t.Fatalf("dlv Initialize: %v", err)
	}

	launchErr := make(chan error, 1)
	go func() {
		launchErr <- client.Launch(ctx, LaunchRequestArguments{
			Mode:    "debug",
			Program: tmpDir,
		})
	}()

	launchDone := false
	initialized := false
	for !initialized {
		select {
		case err := <-launchErr:
			launchDone = true
			if err != nil {
				var re *ResponseError
				if errors.As(err, &re) {
					t.Fatalf("dlv Launch: %v body=%s (stderr: %s)", err, string(re.Body), stderr.String())
				}
				t.Fatalf("dlv Launch: %v (stderr: %s)", err, stderr.String())
			}
		case ev, ok := <-client.Events():
			if !ok {
				t.Fatalf("events closed before initialized (stderr: %s)", stderr.String())
			}
			if ev.Event == "initialized" {
				initialized = true
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for initialized: %v (stderr: %s)", ctx.Err(), stderr.String())
		}
	}

	// Break on line 11 (`fmt.Println(x)`), after `x := add(20, 22)`.
	bps, err := client.SetBreakpoints(ctx, SetBreakpointsArguments{
		Source:      Source{Path: mainPath},
		Breakpoints: []SourceBreakpoint{{Line: 11}},
	})
	if err != nil {
		t.Fatalf("dlv SetBreakpoints: %v", err)
	}
	if len(bps) != 1 || !bps[0].Verified {
		t.Fatalf("expected verified breakpoint, got %+v", bps)
	}

	if err := client.ConfigurationDone(ctx); err != nil {
		t.Fatalf("dlv ConfigurationDone: %v", err)
	}
	if !launchDone {
		if err := <-launchErr; err != nil {
			t.Fatalf("dlv Launch: %v", err)
		}
	}

	ev := waitForEvent(t, ctx, client.Events(), "stopped")
	var stopped StoppedEventBody
	if err := json.Unmarshal(ev.Body, &stopped); err != nil {
		t.Fatalf("decode stopped: %v", err)
	}

	threads, err := client.Threads(ctx)
	if err != nil || len(threads) == 0 {
		t.Fatalf("dlv Threads: %v %+v", err, threads)
	}
	tid := stopped.ThreadID
	if tid == 0 {
		tid = threads[0].ID
	}

	st, err := client.StackTrace(ctx, StackTraceArguments{ThreadID: tid, Levels: 5})
	if err != nil || len(st.StackFrames) == 0 {
		t.Fatalf("dlv StackTrace: %v %+v", err, st)
	}

	scopes, err := client.Scopes(ctx, ScopesArguments{FrameID: st.StackFrames[0].ID})
	if err != nil || len(scopes) == 0 {
		t.Fatalf("dlv Scopes: %v %+v", err, scopes)
	}

	vars, err := client.Variables(ctx, VariablesArguments{VariablesReference: scopes[0].VariablesReference})
	if err != nil {
		t.Fatalf("dlv Variables: %v", err)
	}
	foundX := false
	for _, v := range vars {
		if v.Name == "x" && v.Value == "42" {
			foundX = true
			break
		}
	}
	if !foundX {
		t.Fatalf("expected variable x=42, got %+v", vars)
	}

	evalBody, err := client.Evaluate(ctx, EvaluateArguments{
		Expression: "x + 1",
		FrameID:    st.StackFrames[0].ID,
		Context:    "repl",
	})
	if err != nil || evalBody.Result != "43" {
		t.Fatalf("dlv Evaluate: %v %+v", err, evalBody)
	}

	if _, err := client.Continue(ctx, ContinueArguments{ThreadID: tid}); err != nil {
		t.Fatalf("dlv Continue: %v", err)
	}
	waitForEvent(t, ctx, client.Events(), "terminated")

	if err := client.Disconnect(ctx, DisconnectArguments{TerminateDebuggee: true}); err != nil {
		t.Fatalf("dlv Disconnect: %v", err)
	}
}

func TestStartAdapterHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_DAP_HELPER") == "1" {
		c := NewConn(os.Stdin, os.Stdout)
		for {
			m, err := c.Read()
			if err != nil {
				os.Exit(0)
			}
			if !m.IsRequest() {
				continue
			}
			req := m.AsRequest()
			switch req.Command {
			case "initialize":
				body, _ := json.Marshal(Capabilities{SupportsConfigurationDoneRequest: true})
				_ = c.Write(&Response{
					ProtocolMessage: ProtocolMessage{Seq: 1, Type: MessageTypeResponse},
					RequestSeq:      req.Seq,
					Success:         true,
					Command:         req.Command,
					Body:            body,
				})
			case "disconnect":
				_ = c.Write(&Response{
					ProtocolMessage: ProtocolMessage{Seq: 2, Type: MessageTypeResponse},
					RequestSeq:      req.Seq,
					Success:         true,
					Command:         req.Command,
				})
				os.Exit(0)
			}
		}
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := StartAdapter(
		ctx,
		exe,
		[]string{"-test.run=^TestStartAdapterHelperProcess$"},
		t.TempDir(),
		[]string{"GO_WANT_DAP_HELPER=1"},
	)
	if err != nil {
		t.Fatalf("StartAdapter: %v", err)
	}
	defer client.Close()

	caps, err := client.Initialize(ctx, InitializeRequestArguments{AdapterID: "helper"})
	if err != nil || !caps.SupportsConfigurationDoneRequest {
		t.Fatalf("Initialize via StartAdapter: %v %+v", err, caps)
	}
	if err := client.Disconnect(ctx, DisconnectArguments{}); err != nil {
		t.Fatalf("Disconnect via StartAdapter: %v", err)
	}
	client.Close()
}
