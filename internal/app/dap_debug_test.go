package app

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/dap"
)

type fakeDAPAdapter struct {
	mu          sync.Mutex
	calls       []string
	breakpoints map[string][]int
	launch      map[string]any
	seq         int64
	conn        *dap.Conn
	stepLine    int
	frames      []dap.StackFrame
	varsByFrame map[int][]dap.Variable
	stopReason  string
	stoppedCh   chan struct{}
}

func newFakeDAPAdapter() *fakeDAPAdapter {
	return &fakeDAPAdapter{
		breakpoints: map[string][]int{},
		stepLine:    5,
		stopReason:  "breakpoint",
		stoppedCh:   make(chan struct{}, 16),
		varsByFrame: map[int][]dap.Variable{
			1: {
				{Name: "x", Value: "42", Type: "int"},
				{Name: "ok", Value: "true", Type: "bool"},
			},
			2: {
				{Name: "msg", Value: `"hi"`, Type: "string"},
			},
		},
	}
}

func (f *fakeDAPAdapter) dial(ctx context.Context, _ string, _ []string, dir string, opts dap.Options) (*dap.Client, error) {
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	f.mu.Lock()
	f.conn = dap.NewConn(sr, sw)
	f.mu.Unlock()

	if len(f.frames) == 0 {
		f.frames = []dap.StackFrame{
			{ID: 1, Name: "main.run", Source: &dap.Source{Name: "main.go", Path: filepath.Join(dir, "main.go")}, Line: f.stepLine, Column: 1},
			{ID: 2, Name: "main.helper", Source: &dap.Source{Name: "helper.go", Path: filepath.Join(dir, "helper.go")}, Line: 3, Column: 1},
		}
	}

	go f.serve(ctx, sw)
	return dap.NewClient(cr, cw, opts), nil
}

func (f *fakeDAPAdapter) nextSeq() int64 {
	f.seq++
	return f.seq
}

func (f *fakeDAPAdapter) writeResponse(req dap.Request, ok bool, msg string, body any) {
	var raw json.RawMessage
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	f.mu.Lock()
	seq := f.nextSeq()
	conn := f.conn
	f.mu.Unlock()
	if conn == nil {
		return
	}
	_ = conn.Write(&dap.Response{
		ProtocolMessage: dap.ProtocolMessage{Seq: seq, Type: dap.MessageTypeResponse},
		RequestSeq:      req.Seq,
		Success:         ok,
		Command:         req.Command,
		Message:         msg,
		Body:            raw,
	})
}

func (f *fakeDAPAdapter) writeEvent(name string, body any) {
	var raw json.RawMessage
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	f.mu.Lock()
	seq := f.nextSeq()
	conn := f.conn
	f.mu.Unlock()
	if conn == nil {
		return
	}
	_ = conn.Write(&dap.Event{
		ProtocolMessage: dap.ProtocolMessage{Seq: seq, Type: dap.MessageTypeEvent},
		Event:           name,
		Body:            raw,
	})
}

func (f *fakeDAPAdapter) serve(ctx context.Context, sw *io.PipeWriter) {
	defer func() { _ = sw.Close() }()
	for {
		select {
		case <-ctx.Done():
			return

		default:
		}
		m, err := f.conn.Read()
		if err != nil {
			return
		}
		if !m.IsRequest() {
			continue
		}
		req := m.AsRequest()

		f.mu.Lock()
		f.calls = append(f.calls, req.Command)
		f.mu.Unlock()

		switch req.Command {
		case "initialize":
			f.writeResponse(req, true, "", dap.Capabilities{
				SupportsConfigurationDoneRequest: true,
			})
		case "launch":
			f.mu.Lock()
			_ = json.Unmarshal(req.Arguments, &f.launch)
			f.mu.Unlock()
			f.writeResponse(req, true, "", nil)
		case "setBreakpoints":
			var args dap.SetBreakpointsArguments
			_ = json.Unmarshal(req.Arguments, &args)
			lines := make([]int, 0, len(args.Breakpoints))
			respBPs := make([]dap.Breakpoint, 0, len(args.Breakpoints))
			for i, bp := range args.Breakpoints {
				lines = append(lines, bp.Line)
				respBPs = append(respBPs, dap.Breakpoint{ID: i + 1, Verified: true, Line: bp.Line})
			}
			f.mu.Lock()
			f.breakpoints[filepath.Base(args.Source.Path)] = lines
			f.mu.Unlock()
			f.writeResponse(req, true, "", dap.SetBreakpointsResponseBody{Breakpoints: respBPs})
		case "configurationDone":
			f.writeResponse(req, true, "", nil)
			f.writeEvent("output", dap.OutputEventBody{Category: "stdout", Output: "started debuggee\n"})
			f.writeEvent("stopped", dap.StoppedEventBody{Reason: f.stopReason, ThreadID: 1, AllThreadsStopped: true})
		case "threads":
			f.writeResponse(req, true, "", dap.ThreadsResponseBody{
				Threads: []dap.Thread{{ID: 1, Name: "main"}},
			})
		case "stackTrace":
			f.mu.Lock()
			frames := slices.Clone(f.frames)
			if len(frames) > 0 {
				frames[0].Line = f.stepLine
			}
			f.mu.Unlock()
			f.writeResponse(req, true, "", dap.StackTraceResponseBody{
				StackFrames: frames,
				TotalFrames: len(frames),
			})
		case "scopes":
			var args dap.ScopesArguments
			_ = json.Unmarshal(req.Arguments, &args)
			f.writeResponse(req, true, "", dap.ScopesResponseBody{
				Scopes: []dap.Scope{
					{Name: "Locals", PresentationHint: "locals", VariablesReference: args.FrameID * 100},
				},
			})
		case "variables":
			var args dap.VariablesArguments
			_ = json.Unmarshal(req.Arguments, &args)
			frameID := args.VariablesReference / 100
			f.mu.Lock()
			vars := slices.Clone(f.varsByFrame[frameID])
			f.mu.Unlock()
			f.writeResponse(req, true, "", dap.VariablesResponseBody{Variables: vars})
		case "next":
			f.writeResponse(req, true, "", nil)
			f.mu.Lock()
			f.stepLine++
			f.mu.Unlock()
			f.writeEvent("stopped", dap.StoppedEventBody{Reason: "step", ThreadID: 1, AllThreadsStopped: true})
		case "stepIn":
			f.writeResponse(req, true, "", nil)
			f.writeEvent("stopped", dap.StoppedEventBody{Reason: "step", ThreadID: 1, AllThreadsStopped: true})
		case "stepOut":
			f.writeResponse(req, true, "", nil)
			f.writeEvent("stopped", dap.StoppedEventBody{Reason: "step", ThreadID: 1, AllThreadsStopped: true})
		case "continue":
			f.writeResponse(req, true, "", dap.ContinueResponseBody{AllThreadsContinued: true})
		case "pause":
			f.writeResponse(req, true, "", nil)
			f.writeEvent("stopped", dap.StoppedEventBody{Reason: "pause", ThreadID: 1, AllThreadsStopped: true})
		case "evaluate":
			var args dap.EvaluateArguments
			_ = json.Unmarshal(req.Arguments, &args)
			if args.Expression == "bad" {
				f.writeResponse(req, false, "unknown symbol bad", nil)
			} else {
				res := "42"
				if args.Expression == "msg" {
					res = `"hi"`
				}
				f.writeResponse(req, true, "", dap.EvaluateResponseBody{Result: res, Type: "int"})
			}
		case "disconnect":
			f.writeResponse(req, true, "", nil)
			return
		default:
			f.writeResponse(req, true, "", nil)
		}
	}
}

func (f *fakeDAPAdapter) hasCall(cmd string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, cmd)
}

func newDAPTestApp(t *testing.T) (*App, *fakeDAPAdapter) {
	t.Helper()
	dir := t.TempDir()
	mainSrc := strings.Join([]string{
		"package main",
		"",
		"func run() {",
		"\tx := 42",
		"\tprintln(x)",
		"\thelper()",
		"\tprintln(\"done\")",
		"}",
	}, "\n") + "\n"
	helperSrc := strings.Join([]string{
		"package main",
		"",
		"func helper() {",
		"\tmsg := \"hi\"",
		"\tprintln(msg)",
		"}",
	}, "\n") + "\n"

	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper.go"), []byte(helperSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	app.openFile("main.go")
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatalf("redraw: %v", err)
	}

	fake := newFakeDAPAdapter()
	app.ensureDebug().debugAdapterDial = fake.dial
	t.Cleanup(func() {
		_ = app.debugStop(context.Background())
		app.Close()
	})
	return app, fake
}

func waitDebugPoll(t *testing.T, app *App, cond func(debugView) bool) debugView {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.pollDebugEvents()
		dv := app.View().Debug
		if cond(dv) {
			return dv
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for debug state; got %+v", app.View().Debug)
	return debugView{}
}

func TestDAPDebugBreakpointsAndPersistence(t *testing.T) {
	app, fake := newDAPTestApp(t)
	ctx := context.Background()

	clickID(t, app, "act-details")
	if !app.View().Details {
		t.Fatal("details drawer did not open")
	}

	// Jump to line 5 (entering edit mode) and press F9 to toggle breakpoint.
	if err := app.gotoLine(ctx, 5, 1); err != nil {
		t.Fatalf("gotoLine: %v", err)
	}
	if err := app.onKeyDown(ctx, "f9"); err != nil {
		t.Fatalf("f9: %v", err)
	}

	bps := app.View().Debug.Breakpoints
	if len(bps) != 1 || bps[0].Path != "main.go" || bps[0].Line != 5 {
		t.Fatalf("breakpoints = %+v, want main.go:5", bps)
	}
	if _, ok := boxByID(app.Page().Boxes(), "debug-bp-toggle-0"); !ok {
		t.Fatal("missing debug-bp-toggle-0 box in Details Debug panel")
	}

	// Start session with F5 -> persisted breakpoint must be sent via setBreakpoints.
	if err := app.onKeyDown(ctx, "f5"); err != nil {
		t.Fatalf("f5: %v", err)
	}
	waitDebugPoll(t, app, func(dv debugView) bool { return dv.Paused })

	fake.mu.Lock()
	sentBPs := slices.Clone(fake.breakpoints["main.go"])
	fake.mu.Unlock()
	if !slices.Equal(sentBPs, []int{5}) {
		t.Fatalf("adapter breakpoints = %v, want [5]", sentBPs)
	}

	// Click live breakpoint toggle in Details -> syncs removal to live session.
	clickID(t, app, "debug-bp-toggle-0")
	if len(app.View().Debug.Breakpoints) != 0 {
		t.Fatalf("expected breakpoint cleared, got %+v", app.View().Debug.Breakpoints)
	}
	fake.mu.Lock()
	afterToggle := slices.Clone(fake.breakpoints["main.go"])
	fake.mu.Unlock()
	if len(afterToggle) != 0 {
		t.Fatalf("adapter breakpoints after toggle = %v, want empty", afterToggle)
	}

	// Add breakpoint again in normal mode (after finishing edit) and stop session:
	// breakpoint persists across stop/restart.
	app.finishEdit()
	app.toggleBreakpointAt("main.go", 6)
	if err := app.debugStop(ctx); err != nil {
		t.Fatalf("debugStop: %v", err)
	}
	if got := app.View().Debug.Breakpoints; len(got) != 1 || got[0].Line != 6 {
		t.Fatalf("breakpoints after stop = %+v, want line 6 persisted", got)
	}
}

func TestDAPDebugSessionStepFramesEvalAndStop(t *testing.T) {
	app, fake := newDAPTestApp(t)
	ctx := context.Background()

	clickID(t, app, "act-details")
	app.toggleBreakpointAt("main.go", 5)

	// Start debug via F5 -> hit stopped event.
	if err := app.onKeyDown(ctx, "f5"); err != nil {
		t.Fatalf("f5: %v", err)
	}
	dv := waitDebugPoll(t, app, func(d debugView) bool { return d.Paused })
	if !dv.Active || dv.StopReason != "breakpoint" || dv.Path != "main.go" || dv.Line != 5 {
		t.Fatalf("stopped view = %+v", dv)
	}
	if len(dv.Stack) != 2 || dv.Stack[0].Name != "main.run" || dv.Stack[1].Name != "main.helper" {
		t.Fatalf("stack = %+v", dv.Stack)
	}
	if len(dv.Variables) != 2 || dv.Variables[0].Name != "x" || dv.Variables[0].Value != "42" {
		t.Fatalf("variables = %+v", dv.Variables)
	}
	if len(dv.Output) == 0 || dv.Output[0] != "started debuggee" {
		t.Fatalf("output = %+v", dv.Output)
	}
	if line, _ := app.editCaretLineCol(); line+1 != 5 {
		t.Fatalf("editor caret line = %d, want 5", line+1)
	}

	// Switch to frame 2 via Details click -> jumps to helper.go:3 and loads frame 2 variables.
	clickID(t, app, "debug-frame-2")
	dv = app.View().Debug
	if app.activeDocPath() != "helper.go" {
		t.Fatalf("active file after frame click = %q, want helper.go", app.activeDocPath())
	}
	if line, _ := app.editCaretLineCol(); line+1 != 3 {
		t.Fatalf("editor line in helper.go = %d, want 3", line+1)
	}
	if len(dv.Variables) != 1 || dv.Variables[0].Name != "msg" || dv.Variables[0].Value != `"hi"` {
		t.Fatalf("frame 2 variables = %+v", dv.Variables)
	}

	// Evaluate expression via Details input + button.
	app.Page().Form().SetFormValue("debug-eval-input", "x")
	clickID(t, app, "debug-eval-btn")
	if got := app.View().Debug.EvalResult; got != "42" {
		t.Fatalf("eval result = %q, want 42", got)
	}

	// Error evaluation is captured cleanly.
	if err := app.debugEvaluate(ctx, "bad"); err == nil {
		t.Fatal("expected error evaluating bad expression")
	}
	if !strings.Contains(app.View().Debug.EvalError, "unknown symbol bad") {
		t.Fatalf("eval error = %q", app.View().Debug.EvalError)
	}

	// Focus inside debug-eval-input must NOT trigger F5/F9/F10/F11.
	if err := app.Page().Form().Focus(ctx, "debug-eval-input"); err != nil {
		t.Fatalf("focus debug-eval-input: %v", err)
	}
	if err := app.onKeyDown(ctx, "f10"); err != nil {
		t.Fatalf("f10 while input focused: %v", err)
	}
	if fake.hasCall("next") {
		t.Fatal("f10 triggered next while debug-eval-input was focused")
	}
	_ = app.Page().Form().Focus(ctx, "")

	// Step over via F10 -> advances to line 6.
	if err := app.onKeyDown(ctx, "f10"); err != nil {
		t.Fatalf("f10: %v", err)
	}
	dv = waitDebugPoll(t, app, func(d debugView) bool { return d.Paused && d.Line == 6 })
	if dv.StopReason != "step" {
		t.Fatalf("stop reason after F10 = %q, want step", dv.StopReason)
	}
	if !fake.hasCall("next") {
		t.Fatal("expected next DAP call")
	}

	// Step into (F11) and Step out (Shift+F11).
	if err := app.onKeyDown(ctx, "f11"); err != nil {
		t.Fatalf("f11: %v", err)
	}
	waitDebugPoll(t, app, func(d debugView) bool { return d.Paused })
	if !fake.hasCall("stepIn") {
		t.Fatal("expected stepIn DAP call")
	}

	app.shift = true
	err := app.onKeyDown(ctx, "f11")
	app.shift = false
	if err != nil {
		t.Fatalf("shift+f11: %v", err)
	}
	waitDebugPoll(t, app, func(d debugView) bool { return d.Paused })
	if !fake.hasCall("stepOut") {
		t.Fatal("expected stepOut DAP call")
	}

	// Stop via Details Stop button.
	clickID(t, app, "debug-stop")
	if !fake.hasCall("disconnect") {
		t.Fatal("expected disconnect DAP call")
	}
	dv = app.View().Debug
	if dv.Active || dv.Paused || dv.Running || dv.Status != "idle" || len(dv.Stack) != 0 {
		t.Fatalf("debug view after stop = %+v", dv)
	}
}

func TestDAPDebugDetailsBoxLayout(t *testing.T) {
	app, _ := newDAPTestApp(t)
	ctx := context.Background()

	clickID(t, app, "act-details")
	app.toggleBreakpointAt("main.go", 5)
	if err := app.debugStartDefault(ctx); err != nil {
		t.Fatalf("debugStartDefault: %v", err)
	}
	waitDebugPoll(t, app, func(d debugView) bool { return d.Paused })
	if err := app.debugEvaluate(ctx, "x"); err != nil {
		t.Fatalf("debugEvaluate: %v", err)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatalf("redraw: %v", err)
	}

	if app.Page().Probe().Display() == nil {
		t.Fatal("page fell back to bitmap")
	}

	tree, err := app.Page().Access().AccessibilityTree()
	if err != nil {
		t.Fatalf("accessibility tree: %v", err)
	}
	assertFocusableNames(t, tree)

	if shotPath := os.Getenv("OWNFRAME_DAP_DEBUG_SHOT"); shotPath != "" {
		if err := os.WriteFile(shotPath, app.Page().Probe().PNG(), 0o600); err != nil {
			t.Fatalf("write screenshot: %v", err)
		}
	}

	boxes := app.Page().Boxes()
	panel, ok := boxByID(boxes, "details-panel")
	if !ok {
		t.Fatal("missing details-panel box")
	}

	required := []string{
		"det-close",
		"debug-panel",
		"debug-toolbar",
		"debug-breakpoints",
		"debug-stack",
		"debug-variables",
		"debug-eval-input",
		"debug-eval-btn",
		"debug-output",
	}
	for _, id := range required {
		b, ok := boxByID(boxes, id)
		if !ok {
			t.Fatalf("missing box %s", id)
		}
		if b.X < panel.X-1 || b.X+b.W > panel.X+panel.W+1 || b.Y < panel.Y-1 || b.Y+b.H > panel.Y+panel.H+1 {
			t.Errorf("%s box (%.1f,%.1f %.1fx%.1f) escapes details-panel (%.1f,%.1f %.1fx%.1f)",
				id, b.X, b.Y, b.W, b.H, panel.X, panel.Y, panel.W, panel.H)
		}
	}
}

func TestDAPDebugInlineBreakpointGutter(t *testing.T) {
	app, _ := newDAPTestApp(t)

	if _, ok := boxByID(app.Page().Boxes(), "bp-5"); !ok {
		t.Fatal("missing inline gutter breakpoint button bp-5")
	}

	// Click #bp-5 in read-only mode to toggle breakpoint on line 5.
	clickID(t, app, "bp-5")
	if bps := app.View().Debug.Breakpoints; len(bps) != 1 || bps[0].Line != 5 {
		t.Fatalf("breakpoints after bp-5 click = %+v, want line 5", bps)
	}
	foundRow := false
	for _, r := range app.View().Rows {
		if r.No == 5 {
			foundRow = true
			if !r.Breakpoint {
				t.Fatal("codeRow.Breakpoint = false on line 5 after click")
			}
		} else if r.Breakpoint {
			t.Fatalf("unexpected Breakpoint=true on line %d", r.No)
		}
	}
	if !foundRow {
		t.Fatal("line 5 not present in View().Rows")
	}

	// Ensure editTextLeftPx alignment on #ln-0-0 is preserved.
	ln, ok := boxByID(app.Page().Boxes(), "ln-0-0")
	body, bok := boxByID(app.Page().Boxes(), "code-body")
	if !ok || !bok {
		t.Fatal("missing ln-0-0 or code-body")
	}
	if got, want := ln.X+ln.W, body.X+float64(app.editTextLeftPx()); got != want {
		t.Fatalf("ln right edge = %v, want %v (editTextLeftPx)", got, want)
	}

	// Click again removes breakpoint.
	clickID(t, app, "bp-5")
	if len(app.View().Debug.Breakpoints) != 0 {
		t.Fatalf("expected breakpoint cleared on second click, got %+v", app.View().Debug.Breakpoints)
	}
}

func TestDAPDebugLiveDelveUI(t *testing.T) {
	if _, err := exec.LookPath("dlv"); err != nil {
		t.Skip("dlv not installed")
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/liveui\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mainSrc := strings.Join([]string{
		"package main",
		"",
		`import "fmt"`,
		"",
		"func add(a, b int) int {",
		"\treturn a + b",
		"}",
		"",
		"func main() {",
		"\tx := add(20, 22)",
		"\ty := x + 1",
		"\tfmt.Println(y)",
		"}",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		_ = app.debugStop(context.Background())
		app.Close()
	})

	ctx := context.Background()
	app.openFile("main.go")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatalf("redraw: %v", err)
	}
	clickID(t, app, "act-details")

	// Toggle breakpoint at line 11 (`y := x + 1`) via inline gutter button #bp-11.
	clickID(t, app, "bp-11")
	var bpSet bool
	for _, r := range app.View().Rows {
		if r.No == 11 && r.Breakpoint {
			bpSet = true
		}
	}
	if !bpSet {
		t.Fatal("expected codeRow.Breakpoint=true on line 11 after clicking #bp-11")
	}

	// Launch real `dlv dap` via F5.
	if err := app.onKeyDown(ctx, "f5"); err != nil {
		t.Fatalf("f5: %v", err)
	}

	waitLive := func(cond func(debugView) bool) debugView {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			app.pollDebugEvents()
			dv := app.View().Debug
			if dv.LastError != "" && !dv.Active {
				t.Fatalf("debug session failed: %s", dv.LastError)
			}
			if cond(dv) {
				return dv
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for live dlv debug state; got %+v", app.View().Debug)
		return debugView{}
	}

	dv := waitLive(func(d debugView) bool { return d.Paused })
	if dv.Path != "main.go" || dv.Line != 11 {
		t.Fatalf("stopped at %s:%d, want main.go:11 (reason=%q)", dv.Path, dv.Line, dv.StopReason)
	}
	if len(dv.Stack) == 0 || dv.Stack[0].Name != "main.main" {
		t.Fatalf("stack = %+v, want main.main top frame", dv.Stack)
	}
	hasX := false
	for _, vr := range dv.Variables {
		if vr.Name == "x" && vr.Value == "42" {
			hasX = true
			break
		}
	}
	if !hasX {
		t.Fatalf("variables = %+v, want x=42", dv.Variables)
	}

	// Step over via F10 -> advances to line 12 (`fmt.Println(y)`).
	if err := app.onKeyDown(ctx, "f10"); err != nil {
		t.Fatalf("f10: %v", err)
	}
	dv = waitLive(func(d debugView) bool { return d.Paused && d.Line == 12 })

	// Evaluate `y` in the stopped frame -> 43.
	if err := app.debugEvaluate(ctx, "y"); err != nil {
		t.Fatalf("debugEvaluate(y): %v", err)
	}
	if got := app.View().Debug.EvalResult; got != "43" {
		t.Fatalf("eval y = %q, want 43", got)
	}

	// Stop cleanly via Shift+F5.
	app.shift = true
	err = app.onKeyDown(ctx, "f5")
	app.shift = false
	if err != nil {
		t.Fatalf("shift+f5: %v", err)
	}
	dv = app.View().Debug
	if dv.Active || dv.Paused || dv.Running || dv.Status != "idle" || len(dv.Stack) != 0 {
		t.Fatalf("debug view after Shift+F5 = %+v", dv)
	}
}

// waitDebugTick waits for a debug view condition driving only the frame
// tick (tickWatch), never calling pollDebugEvents directly. It proves the
// tick drains queued DAP events autonomously, as in the live window.
func waitDebugTick(t *testing.T, app *App, cond func(debugView) bool) debugView {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := app.Page().Testing().Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
		dv := app.View().Debug
		if cond(dv) {
			return dv
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for debug state via tick; got %+v", app.View().Debug)
	return debugView{}
}

func TestDAPDebugTickDrainsStoppedEvent(t *testing.T) {
	app, _ := newDAPTestApp(t)
	ctx := context.Background()

	clickID(t, app, "act-details")
	app.toggleBreakpointAt("main.go", 5)

	if err := app.onKeyDown(ctx, "f5"); err != nil {
		t.Fatalf("f5: %v", err)
	}
	dv := waitDebugTick(t, app, func(d debugView) bool { return d.Paused })
	if dv.Path != "main.go" || dv.Line != 5 {
		t.Fatalf("stopped view = %+v", dv)
	}
	if len(dv.Stack) != 2 || dv.Stack[0].Name != "main.run" {
		t.Fatalf("stack = %+v", dv.Stack)
	}
	if len(dv.Variables) != 2 || dv.Variables[0].Name != "x" || dv.Variables[0].Value != "42" {
		t.Fatalf("variables = %+v", dv.Variables)
	}

	if err := app.onKeyDown(ctx, "f10"); err != nil {
		t.Fatalf("f10: %v", err)
	}
	dv = waitDebugTick(t, app, func(d debugView) bool { return d.Paused && d.Line == 6 })
	if dv.StopReason != "step" {
		t.Fatalf("stop reason after F10 via tick = %q, want step", dv.StopReason)
	}
}

func TestDAPDebugF9TokenViewUsesPointerLine(t *testing.T) {
	app, _ := newDAPTestApp(t)
	ctx := context.Background()

	if app.editing {
		app.finishEdit()
	}
	if app.editing {
		t.Fatal("expected token view for F9 pointer-line test")
	}

	// Pointer rests on line 5 (0-based 4) in token view, which has no caret.
	app.viewPointerHook = func() (int, int, bool) { return 4, 0, true }

	if err := app.onKeyDown(ctx, "f9"); err != nil {
		t.Fatalf("f9: %v", err)
	}
	bps := app.View().Debug.Breakpoints
	if len(bps) != 1 || bps[0].Path != "main.go" || bps[0].Line != 5 {
		t.Fatalf("breakpoints = %+v, want main.go:5 from pointer line, not line 1", bps)
	}
}
