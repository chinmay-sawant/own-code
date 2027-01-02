package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	pathpkg "path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chinmay-sawant/own-code/internal/dap"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

const (
	debugMaxOutputLines = 200
	debugCallTimeout    = 5 * time.Second
	debugLaunchTimeout  = 30 * time.Second
	debugStopTimeout    = 350 * time.Millisecond
)

type debugDialFunc func(ctx context.Context, adapterCmd string, adapterArgs []string, dir string, opts dap.Options) (*dap.Client, error)

type debugQueuedEvent struct {
	kind   string
	reason string
	thread int
	path   string
	line   int
	frames []dap.StackFrame
	scopes []dap.Scope
	vars   []dap.Variable
	output string
	exit   int
}

// debugState holds the active DAP session state, persisted per-file
// breakpoints, call stack, variables, output log, and evaluation state.
type debugState struct {
	mu sync.Mutex

	breakpoints map[string]map[int]bool
	client      *dap.Client
	cancel      context.CancelFunc
	sessionSeq  uint64

	active          bool
	running         bool
	paused          bool
	status          string
	stopReason      string
	threadID        int
	path            string
	line            int
	program         string
	adapterCmd      string
	adapterArgs     []string
	selectedFrameID int

	frames    []dap.StackFrame
	scopes    []dap.Scope
	variables []dap.Variable
	output    []string

	evalExpr   string
	evalResult string
	evalError  string
	lastError  string

	pending          []debugQueuedEvent
	debugAdapterDial debugDialFunc
}

func (a *App) ensureDebug() *debugState {
	if a.debug == nil {
		a.debug = &debugState{
			breakpoints: map[string]map[int]bool{},
			status:      "idle",
		}
	}
	return a.debug
}

func (a *App) debugWorkDir() string {
	if a != nil && a.ws != nil && !a.ws.Sample && a.ws.Root != "" {
		return a.ws.Root
	}
	return "."
}

func (a *App) debugWorkspacePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if a != nil && a.ws != nil && a.ws.composite() {
		// Adapter paths are absolute; breakpoints are keyed by workspace path.
		if rel, ok := a.ws.PathFor(p); ok {
			return rel
		}
		return filepath.ToSlash(p)
	}
	if a != nil && a.ws != nil && !a.ws.Sample && a.ws.Root != "" {
		cleanRoot := filepath.Clean(a.ws.Root)
		cleanP := filepath.Clean(p)
		if rel, err := filepath.Rel(cleanRoot, cleanP); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(p)
}

func (a *App) debugAdapterPath(relPath string) string {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return ""
	}
	if filepath.IsAbs(relPath) {
		return relPath
	}
	if a != nil && a.ws != nil && !a.ws.Sample && a.ws.Root != "" {
		if disk, err := a.ws.diskPath(relPath); err == nil && disk != "" {
			return disk
		}
		if a.ws.composite() {
			return ""
		}
		return filepath.Join(a.ws.Root, filepath.FromSlash(relPath))
	}
	return relPath
}

func (a *App) activeDebugPath() string {
	if p := a.activeDocPath(); p != "" {
		return p
	}
	ds := a.ensureDebug()
	ds.mu.Lock()
	defer ds.mu.Unlock()
	return ds.path
}

func (a *App) currentDebugTarget() (string, int) {
	doc := a.activeDoc()
	if doc == nil || len(doc.Lines) == 0 {
		return "", 0
	}
	if a.editing && a.edit != nil && a.edit.Path == doc.Path {
		line, _ := offsetLineCol(a.edit.Text(), a.editCaret)
		return doc.Path, min(max(line+1, 1), len(doc.Lines))
	}
	if group := a.activeGroup(); true {
		if docG := a.groupDoc(group); docG != nil && docG.Path == doc.Path {
			if a.viewPointerHook != nil {
				if line, _, ok := a.viewPointerHook(); ok && line >= 0 && line < len(doc.Lines) {
					return doc.Path, line + 1
				}
			} else if line, ok := a.pointerSourceLine(group); ok {
				return doc.Path, line
			}
		}
	}
	if doc0 := a.groupDoc(0); doc0 != nil && doc0.Path == doc.Path {
		return doc.Path, a.currentSourceLine()
	}
	return doc.Path, 1
}

// toggleBreakpointAt toggles a 1-based line breakpoint on path and syncs
// breakpoints to any live DAP session for that file.
func (a *App) toggleBreakpointAt(path string, line int) {
	rel := a.debugWorkspacePath(path)
	if rel == "" || line <= 0 {
		return
	}

	ds := a.ensureDebug()
	ds.mu.Lock()
	lines := ds.breakpoints[rel]
	if lines != nil && lines[line] {
		delete(lines, line)
		if len(lines) == 0 {
			delete(ds.breakpoints, rel)
		}
	} else {
		if lines == nil {
			lines = map[int]bool{}
			ds.breakpoints[rel] = lines
		}
		lines[line] = true
	}
	client := ds.client
	active := ds.active
	ds.mu.Unlock()

	if client != nil && active {
		_ = a.syncBreakpointsForFile(context.Background(), rel)
	}
	a.refresh()
}

// decorateBreakpoints marks visible source rows in doc that have an active
// debugger breakpoint. Only the first visual row of a wrapped line (No > 0) is marked.
func (a *App) decorateBreakpoints(doc *fileDoc, rows []codeRow) {
	if a == nil || doc == nil || len(rows) == 0 {
		return
	}
	rel := a.debugWorkspacePath(doc.Path)
	if rel == "" {
		return
	}
	ds := a.ensureDebug()
	ds.mu.Lock()
	lines := ds.breakpoints[rel]
	if len(lines) == 0 {
		ds.mu.Unlock()
		return
	}
	for i := range rows {
		if rows[i].No > 0 && lines[rows[i].No] {
			rows[i].Breakpoint = true
		}
	}
	ds.mu.Unlock()
}

func (a *App) breakpointLinesForFile(relPath string) []int {
	ds := a.ensureDebug()
	ds.mu.Lock()
	defer ds.mu.Unlock()

	lines := ds.breakpoints[relPath]
	if len(lines) == 0 {
		return nil
	}
	out := make([]int, 0, len(lines))
	for ln, on := range lines {
		if on && ln > 0 {
			out = append(out, ln)
		}
	}
	slices.Sort(out)
	return out
}

func (a *App) breakpointFiles() []string {
	ds := a.ensureDebug()
	ds.mu.Lock()
	defer ds.mu.Unlock()

	files := make([]string, 0, len(ds.breakpoints))
	for p, lines := range ds.breakpoints {
		if len(lines) > 0 {
			files = append(files, p)
		}
	}
	slices.Sort(files)
	return files
}

func (a *App) syncBreakpointsForFile(ctx context.Context, relPath string) error {
	ds := a.ensureDebug()
	ds.mu.Lock()
	client := ds.client
	ds.mu.Unlock()
	if client == nil {
		return nil
	}

	lines := a.breakpointLinesForFile(relPath)
	bps := make([]dap.SourceBreakpoint, 0, len(lines))
	for _, ln := range lines {
		bps = append(bps, dap.SourceBreakpoint{Line: ln})
	}

	callCtx, cancel := context.WithTimeout(ctx, debugLaunchTimeout)
	defer cancel()

	_, err := client.SetBreakpoints(callCtx, dap.SetBreakpointsArguments{
		Source: dap.Source{
			Name: baseName(relPath),
			Path: a.debugAdapterPath(relPath),
		},
		Breakpoints: bps,
	})
	return err
}

// startDebugSession launches a DAP debug adapter, runs initialize + launch +
// initial breakpoint sync + configurationDone, and begins tracking events.
func (a *App) startDebugSession(ctx context.Context, adapterCmd string, adapterArgs []string, programPath string) error {
	return a.launchDebug(ctx, adapterCmd, adapterArgs, programPath, "", nil)
}

// launchDebug is startDebugSession with the launch mode ("" picks "debug" for
// Delve) and the arguments of the debugged program.
func (a *App) launchDebug(ctx context.Context, adapterCmd string, adapterArgs []string, programPath, mode string, progArgs []string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(adapterCmd) == "" {
		return errors.New("debug adapter command is required")
	}

	// The launch folder is resolved once; later focus changes cannot move it.
	dir := a.debugWorkDir()
	if a.ws != nil && a.ws.composite() {
		if programPath == "" {
			r, _ := a.commandRoot()
			programPath = string(r.ID)
		}
		root, _, _, ok := a.ws.Locate(programPath)
		if !ok || a.ws.requireRoot(programPath) != nil {
			err := fmt.Errorf("%s is not in an available workspace folder", programPath)
			a.setDebugError(err)
			return err
		}
		dir = root
	}

	_ = a.debugStop(ctx)

	ds := a.ensureDebug()

	ds.mu.Lock()
	ds.sessionSeq++
	seq := ds.sessionSeq
	dial := ds.debugAdapterDial
	ds.lastError = ""
	ds.evalError = ""
	ds.evalResult = ""
	ds.mu.Unlock()

	sessionCtx, sessionCancel := context.WithCancel(context.Background())
	opts := dap.Options{
		OnEvent: func(ev dap.Event) {
			a.handleDAPEvent(seq, ev)
		},
	}

	var (
		client *dap.Client
		err    error
	)
	if dial != nil {
		client, err = dial(sessionCtx, adapterCmd, adapterArgs, dir, opts)
	} else {
		if _, lookErr := remote.LookPath(dir, adapterCmd); lookErr != nil {
			sessionCancel()
			err = fmt.Errorf("%s not found on PATH", adapterCmd)
			a.setDebugError(err)
			return err
		}
		var env []string
		if baseName(adapterCmd) == "dlv" && os.Getenv("GOEXPERIMENT") == "" && goMinorVersion() >= 25 {
			// Go 1.25+ defaults to DWARF 5; older Delve builds need nodwarf5 to read locals.
			env = []string{"GOEXPERIMENT=nodwarf5"}
		}
		if baseName(adapterCmd) == "dlv" {
			client, err = startDelveDAP(sessionCtx, adapterCmd, adapterArgs, dir, env, opts)
		} else {
			client, err = dap.StartAdapter(sessionCtx, adapterCmd, adapterArgs, dir, env, opts)
		}
	}
	if err != nil {
		sessionCancel()
		a.setDebugError(err)
		return err
	}

	ds.mu.Lock()
	ds.client = client
	ds.cancel = sessionCancel
	ds.adapterCmd = adapterCmd
	ds.adapterArgs = append([]string(nil), adapterArgs...)
	ds.program = programPath
	ds.active = true
	ds.running = false
	ds.paused = false
	ds.status = "starting"
	if a.ws != nil && a.ws.composite() {
		appendDebugOutputLocked(ds, "Debugging in "+shortPath(dir))
	}
	ds.mu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, debugLaunchTimeout)
	defer cancel()

	if _, err := client.Initialize(callCtx, dap.InitializeRequestArguments{
		ClientID:             "own-code",
		ClientName:           "own-code",
		AdapterID:            "go",
		LinesStartAt1:        true,
		ColumnsStartAt1:      true,
		PathFormat:           "path",
		SupportsVariableType: true,
	}); err != nil {
		a.abortDebugSession(seq, err)
		return err
	}

	launchProg := programPath
	if launchProg == "" {
		launchProg = dir
	} else if !filepath.IsAbs(launchProg) && a.ws != nil && !a.ws.Sample && a.ws.Root != "" {
		launchProg = a.debugAdapterPath(launchProg)
	}

	launchMode := mode
	if launchMode == "" && baseName(adapterCmd) == "dlv" {
		launchMode = "debug"
	}
	if err := client.Launch(callCtx, dap.LaunchRequestArguments{
		Program: launchProg,
		Mode:    launchMode,
		Cwd:     dir,
		Args:    progArgs,
	}); err != nil {
		a.abortDebugSession(seq, err)
		return err
	}

	for _, relPath := range a.breakpointFiles() {
		if err := a.syncBreakpointsForFile(callCtx, relPath); err != nil {
			a.abortDebugSession(seq, err)
			return err
		}
	}

	if err := client.ConfigurationDone(callCtx); err != nil {
		a.abortDebugSession(seq, err)
		return err
	}

	ds.mu.Lock()
	if ds.sessionSeq == seq {
		ds.active = true
		ds.running = true
		ds.paused = false
		ds.status = "running"
		ds.lastError = ""
	}
	ds.mu.Unlock()

	a.pollDebugEventsCtx(ctx)
	a.refresh()
	return nil
}

func (a *App) setDebugError(err error) {
	if err == nil {
		return
	}
	ds := a.ensureDebug()
	ds.mu.Lock()
	ds.lastError = err.Error()
	if !ds.active {
		ds.status = "error"
	}
	ds.mu.Unlock()
	a.showToast("error", "Debugger", err.Error())
	a.refresh()
}

func (a *App) abortDebugSession(seq uint64, err error) {
	ds := a.ensureDebug()
	ds.mu.Lock()
	if ds.sessionSeq != seq {
		ds.mu.Unlock()
		return
	}
	client := ds.client
	cancel := ds.cancel
	ds.client = nil
	ds.cancel = nil
	ds.active = false
	ds.running = false
	ds.paused = false
	ds.status = "error"
	if err != nil {
		ds.lastError = err.Error()
	}
	ds.pending = nil
	ds.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if client != nil {
		client.Close()
	}
	if err != nil {
		a.showToast("error", "Debugger", err.Error())
	}
	a.refresh()
}

// debugStartDefault launches Delve (`dlv dap`) for the active Go package or workspace.
func (a *App) debugStartDefault(ctx context.Context) error {
	program := "."
	if a.ws != nil && a.ws.composite() {
		r, ok := a.commandRoot()
		if !ok {
			err := errors.New("the folder of the focused file is not available")
			a.setDebugError(err)
			return err
		}
		program = string(r.ID)
	}
	if doc := a.activeDoc(); doc != nil && doc.Path != "" {
		if strings.HasSuffix(doc.Path, ".go") {
			if dir := pathpkg.Dir(filepath.ToSlash(doc.Path)); dir != "" {
				program = dir
			}
		}
	}
	return a.startDebugSession(ctx, "dlv", []string{"dap", "--check-go-version=false"}, program)
}

func startDelveDAP(sessionCtx context.Context, adapterCmd string, adapterArgs []string, dir string, env []string, opts dap.Options) (*dap.Client, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("dlv dap listen: %w", err)
	}
	defer func() { _ = ln.Close() }()

	args := append([]string(nil), adapterArgs...)
	hasClientAddr := false
	for _, a := range args {
		if a == "--client-addr" || strings.HasPrefix(a, "--client-addr=") {
			hasClientAddr = true
			break
		}
	}
	if !hasClientAddr {
		args = append(args, "--client-addr="+ln.Addr().String())
	}

	cmd := remote.CommandContext(sessionCtx, adapterCmd, args...) //nolint:gosec // user-selected debug adapter
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", adapterCmd, err)
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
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

	acceptCtx, acceptCancel := context.WithTimeout(sessionCtx, debugLaunchTimeout)
	defer acceptCancel()

	select {
	case res := <-accCh:
		if res.err != nil {
			return nil, fmt.Errorf("accept %s: %w (%s)", adapterCmd, res.err, strings.TrimSpace(stderr.String()))
		}
		return dap.NewClient(res.conn, res.conn, opts), nil
	case werr := <-waitCh:
		return nil, fmt.Errorf("%s exited early (%v): %s", adapterCmd, werr, strings.TrimSpace(stderr.String()))
	case <-acceptCtx.Done():
		return nil, fmt.Errorf("waiting for %s DAP connection: %w (%s)", adapterCmd, acceptCtx.Err(), strings.TrimSpace(stderr.String()))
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

func (a *App) activeDebugClient() (*dap.Client, int, error) {
	ds := a.ensureDebug()
	ds.mu.Lock()
	defer ds.mu.Unlock()

	if !ds.active || ds.client == nil {
		err := errors.New("no active debug session")
		ds.lastError = err.Error()
		return nil, 0, err
	}
	tid := ds.threadID
	if tid == 0 {
		tid = 1
	}
	return ds.client, tid, nil
}

// debugContinue starts a default session when idle, or resumes execution when paused.
func (a *App) debugContinue(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ds := a.ensureDebug()
	ds.mu.Lock()
	active := ds.active && ds.client != nil
	ds.mu.Unlock()
	if !active {
		return a.debugStartDefault(ctx)
	}

	client, tid, err := a.activeDebugClient()
	if err != nil {
		a.refresh()
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, debugLaunchTimeout)
	defer cancel()

	if _, err := client.Continue(callCtx, dap.ContinueArguments{ThreadID: tid}); err != nil {
		a.setDebugError(err)
		return err
	}

	ds.mu.Lock()
	ds.running = true
	ds.paused = false
	ds.status = "running"
	ds.stopReason = ""
	ds.lastError = ""
	ds.mu.Unlock()

	a.pollDebugEventsCtx(ctx)
	a.refresh()
	return nil
}

// debugStepOver executes DAP next (step over) on the stopped thread.
func (a *App) debugStepOver(ctx context.Context) error {
	return a.debugStep(ctx, "next")
}

// debugStepInto executes DAP stepIn on the stopped thread.
func (a *App) debugStepInto(ctx context.Context) error {
	return a.debugStep(ctx, "stepIn")
}

// debugStepOut executes DAP stepOut on the stopped thread.
func (a *App) debugStepOut(ctx context.Context) error {
	return a.debugStep(ctx, "stepOut")
}

func (a *App) debugStep(ctx context.Context, kind string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	client, tid, err := a.activeDebugClient()
	if err != nil {
		a.refresh()
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, debugLaunchTimeout)
	defer cancel()

	switch kind {
	case "next":
		err = client.Next(callCtx, dap.NextArguments{ThreadID: tid})
	case "stepIn":
		err = client.StepIn(callCtx, dap.StepInArguments{ThreadID: tid})
	case "stepOut":
		err = client.StepOut(callCtx, dap.StepOutArguments{ThreadID: tid})
	}
	if err != nil {
		a.setDebugError(err)
		return err
	}

	ds := a.ensureDebug()
	ds.mu.Lock()
	ds.running = true
	ds.paused = false
	ds.status = "running"
	ds.stopReason = ""
	ds.lastError = ""
	ds.mu.Unlock()

	a.pollDebugEventsCtx(ctx)
	a.refresh()
	return nil
}

// debugPause requests suspension of execution on the active thread.
func (a *App) debugPause(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	client, tid, err := a.activeDebugClient()
	if err != nil {
		a.refresh()
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, debugLaunchTimeout)
	defer cancel()

	if err := client.Pause(callCtx, dap.PauseArguments{ThreadID: tid}); err != nil {
		a.setDebugError(err)
		return err
	}

	a.pollDebugEventsCtx(ctx)
	a.refresh()
	return nil
}

// debugStop disconnects and tears down the active debug session while preserving breakpoints.
func (a *App) debugStop(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ds := a.ensureDebug()
	ds.mu.Lock()
	ds.sessionSeq++
	client := ds.client
	cancel := ds.cancel
	ds.client = nil
	ds.cancel = nil
	ds.active = false
	ds.running = false
	ds.paused = false
	ds.status = "idle"
	ds.stopReason = ""
	ds.threadID = 0
	ds.path = ""
	ds.line = 0
	ds.selectedFrameID = 0
	ds.frames = nil
	ds.scopes = nil
	ds.variables = nil
	ds.lastError = ""
	ds.pending = nil
	ds.mu.Unlock()

	if client != nil {
		discCtx, discCancel := context.WithTimeout(ctx, debugStopTimeout)
		_ = client.Disconnect(discCtx, dap.DisconnectArguments{TerminateDebuggee: true})
		discCancel()
		client.Close()
	}
	if cancel != nil {
		cancel()
	}

	a.refresh()
	return nil
}

// debugSelectFrame switches the inspected stack frame, jumps the editor to its
// source and line, and fetches variables for that frame's top local scope.
func (a *App) debugSelectFrame(ctx context.Context, frameID int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	client, _, err := a.activeDebugClient()
	if err != nil {
		a.refresh()
		return err
	}

	ds := a.ensureDebug()
	ds.mu.Lock()
	var target *dap.StackFrame
	for i := range ds.frames {
		if ds.frames[i].ID == frameID {
			f := ds.frames[i]
			target = &f
			break
		}
	}
	ds.mu.Unlock()

	if target == nil {
		return fmt.Errorf("stack frame %d not found", frameID)
	}

	callCtx, cancel := context.WithTimeout(ctx, debugLaunchTimeout)
	defer cancel()

	scopes, vars, fetchErr := fetchFrameVariables(callCtx, client, frameID)

	rel := ""
	if target.Source != nil && target.Source.Path != "" {
		rel = a.debugWorkspacePath(target.Source.Path)
	}

	ds.mu.Lock()
	ds.selectedFrameID = frameID
	if fetchErr == nil {
		ds.scopes = scopes
		ds.variables = vars
		ds.lastError = ""
	} else {
		ds.lastError = fetchErr.Error()
	}
	if rel != "" {
		ds.path = rel
	}
	if target.Line > 0 {
		ds.line = target.Line
	}
	ds.mu.Unlock()

	if rel != "" && target.Line > 0 {
		a.jumpToDebugLocation(ctx, rel, target.Line)
	}
	a.refresh()
	return fetchErr
}

// debugEvaluate evaluates expr in the currently selected stack frame.
func (a *App) debugEvaluate(ctx context.Context, expr string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	expr = strings.TrimSpace(expr)
	if expr == "" && a.page != nil {
		expr = strings.TrimSpace(a.page.Form().FormValue("debug-eval-input"))
	}

	ds := a.ensureDebug()
	ds.mu.Lock()
	ds.evalExpr = expr
	if expr == "" {
		ds.mu.Unlock()
		a.refresh()
		return nil
	}
	client := ds.client
	active := ds.active
	frameID := ds.selectedFrameID
	if frameID == 0 && len(ds.frames) > 0 {
		frameID = ds.frames[0].ID
	}
	ds.mu.Unlock()

	if !active || client == nil {
		err := errors.New("no active debug session")
		ds.mu.Lock()
		ds.evalError = err.Error()
		ds.evalResult = ""
		ds.mu.Unlock()
		a.refresh()
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, debugLaunchTimeout)
	defer cancel()

	res, err := client.Evaluate(callCtx, dap.EvaluateArguments{
		Expression: expr,
		FrameID:    frameID,
		Context:    "repl",
	})

	ds.mu.Lock()
	if err != nil {
		ds.evalError = err.Error()
		ds.evalResult = ""
	} else {
		ds.evalError = ""
		ds.evalResult = res.Result
		appendDebugOutputLocked(ds, "> "+expr)
		if res.Result != "" {
			appendDebugOutputLocked(ds, res.Result)
		}
	}
	ds.mu.Unlock()

	a.refresh()
	return err
}

func (a *App) handleDAPEvent(seq uint64, ev dap.Event) {
	ds := a.ensureDebug()
	ds.mu.Lock()
	if ds.sessionSeq != seq {
		ds.mu.Unlock()
		return
	}
	client := ds.client
	ds.mu.Unlock()

	switch ev.Event {
	case "stopped":
		var body dap.StoppedEventBody
		_ = decodeDAPBody(ev.Body, &body)

		var (
			frames []dap.StackFrame
			scopes []dap.Scope
			vars   []dap.Variable
			path   string
			line   int
		)
		tid := body.ThreadID
		if client != nil {
			callCtx, cancel := context.WithTimeout(context.Background(), debugCallTimeout)
			if tid == 0 {
				if threads, err := client.Threads(callCtx); err == nil && len(threads) > 0 {
					tid = threads[0].ID
				}
			} else {
				_, _ = client.Threads(callCtx)
			}
			if tid == 0 {
				tid = 1
			}
			if st, err := client.StackTrace(callCtx, dap.StackTraceArguments{ThreadID: tid, Levels: 20}); err == nil {
				frames = st.StackFrames
				if len(frames) > 0 {
					f0 := frames[0]
					line = f0.Line
					if f0.Source != nil {
						path = f0.Source.Path
					}
					scopes, vars, _ = fetchFrameVariables(callCtx, client, f0.ID)
				}
			}
			cancel()
		}

		ds.mu.Lock()
		if ds.sessionSeq == seq {
			ds.pending = append(ds.pending, debugQueuedEvent{
				kind:   "stopped",
				reason: body.Reason,
				thread: tid,
				path:   path,
				line:   line,
				frames: frames,
				scopes: scopes,
				vars:   vars,
			})
		}
		ds.mu.Unlock()

	case "continued":
		ds.mu.Lock()
		if ds.sessionSeq == seq {
			ds.pending = append(ds.pending, debugQueuedEvent{kind: "continued"})
		}
		ds.mu.Unlock()

	case "output":
		var body dap.OutputEventBody
		_ = decodeDAPBody(ev.Body, &body)
		if body.Output != "" {
			ds.mu.Lock()
			if ds.sessionSeq == seq {
				ds.pending = append(ds.pending, debugQueuedEvent{kind: "output", output: body.Output})
			}
			ds.mu.Unlock()
		}

	case "exited":
		var body dap.ExitedEventBody
		_ = decodeDAPBody(ev.Body, &body)
		ds.mu.Lock()
		if ds.sessionSeq == seq {
			ds.pending = append(ds.pending, debugQueuedEvent{kind: "exited", exit: body.ExitCode})
		}
		ds.mu.Unlock()

	case "terminated":
		ds.mu.Lock()
		if ds.sessionSeq == seq {
			ds.pending = append(ds.pending, debugQueuedEvent{kind: "terminated"})
		}
		ds.mu.Unlock()
	}

	if a.page != nil {
		a.page.WantFrameIn(0)
	}
}

// pollDebugEvents drains queued DAP adapter events on the App loop and updates UI state.
func (a *App) pollDebugEvents() bool {
	return a.pollDebugEventsCtx(context.Background())
}

func (a *App) pollDebugEventsCtx(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	ds := a.ensureDebug()
	ds.mu.Lock()
	if len(ds.pending) == 0 {
		ds.mu.Unlock()
		return false
	}
	events := ds.pending
	ds.pending = nil
	ds.mu.Unlock()

	var (
		jumpPath    string
		jumpLine    int
		closeClient *dap.Client
		closeCancel context.CancelFunc
	)

	ds.mu.Lock()
	for _, ev := range events {
		switch ev.kind {
		case "stopped":
			ds.active = true
			ds.running = false
			ds.paused = true
			ds.status = "paused"
			ds.stopReason = ev.reason
			ds.threadID = ev.thread
			ds.frames = ev.frames
			ds.scopes = ev.scopes
			ds.variables = ev.vars
			if len(ev.frames) > 0 {
				ds.selectedFrameID = ev.frames[0].ID
			} else {
				ds.selectedFrameID = 0
			}
			rel := a.debugWorkspacePath(ev.path)
			ds.path = rel
			ds.line = ev.line
			if rel != "" && ev.line > 0 {
				jumpPath = rel
				jumpLine = ev.line
			}
		case "continued":
			ds.running = true
			ds.paused = false
			ds.status = "running"
			ds.stopReason = ""
		case "output":
			appendDebugOutputLocked(ds, ev.output)
		case "exited":
			appendDebugOutputLocked(ds, fmt.Sprintf("[exited with code %d]", ev.exit))
			ds.running = false
			ds.paused = false
			ds.active = false
			ds.status = "exited"
		case "terminated":
			ds.running = false
			ds.paused = false
			ds.active = false
			if ds.status != "exited" {
				ds.status = "terminated"
			}
			closeClient = ds.client
			closeCancel = ds.cancel
			ds.client = nil
			ds.cancel = nil
		}
	}
	ds.mu.Unlock()

	if closeCancel != nil {
		closeCancel()
	}
	if closeClient != nil {
		closeClient.Close()
	}

	if jumpPath != "" && jumpLine > 0 {
		a.jumpToDebugLocation(ctx, jumpPath, jumpLine)
	} else {
		a.refresh()
	}
	return true
}

func (a *App) jumpToDebugLocation(ctx context.Context, path string, line int) {
	if path == "" || line <= 0 {
		return
	}
	if a.mode != "explorer" {
		a.setMode(ctx, "explorer")
	}
	if a.activeDocPath() != path {
		a.openFilePreview(path)
	}
	doc := a.activeDoc()
	if doc == nil || doc.Path != path {
		a.refresh()
		return
	}
	if doc.CanEdit() {
		_ = a.gotoLine(ctx, line, 1)
		return
	}
	a.scrollToSourceLine(line - 1)
	a.refresh()
}

func (a *App) handleDebugKey(ctx context.Context, key string) (bool, error) {
	if a.ctrl || a.alt || !a.isDebugKeyAllowed() {
		return false, nil
	}
	switch key {
	case "f5":
		if a.shift {
			_ = a.debugStop(ctx)
		} else {
			_ = a.debugContinue(ctx)
		}
	case "f9":
		if a.shift {
			return false, nil
		}
		path, line := a.currentDebugTarget()
		if path != "" && line > 0 {
			a.toggleBreakpointAt(path, line)
		}
	case "f10":
		if a.shift {
			return false, nil
		}
		_ = a.debugStepOver(ctx)
	case "f11":
		if a.shift {
			_ = a.debugStepOut(ctx)
		} else {
			_ = a.debugStepInto(ctx)
		}
	default:
		return false, nil
	}

	if a.page != nil {
		return true, a.page.Redraw(ctx)
	}
	return true, nil
}

func (a *App) isDebugKeyAllowed() bool {
	if a.settingsOpen || a.confirmOpen || a.commitDialogOpen || a.explorerInput.Open ||
		a.paletteOpen || a.browseOpen || a.fileMenu || a.branchOpen || a.terminalOwnsKeys() {
		return false
	}
	if a.page != nil {
		if a.page.Edit().FocusedField() != "" {
			return false
		}
		if focus := a.page.Form().FocusID(); isOpenCodeTextFocus(focus) || focus == "debug-eval-input" {
			return false
		}
	}
	return true
}

func (a *App) handleDebugAction(ctx context.Context, action string) error {
	switch {
	case action == "debug-eval-focus":
		return nil
	case action == "debug-start":
		_ = a.debugStartDefault(ctx)
	case action == "debug-continue":
		_ = a.debugContinue(ctx)
	case action == "debug-next":
		_ = a.debugStepOver(ctx)
	case action == "debug-step-in":
		_ = a.debugStepInto(ctx)
	case action == "debug-step-out":
		_ = a.debugStepOut(ctx)
	case action == "debug-pause":
		_ = a.debugPause(ctx)
	case action == "debug-stop":
		_ = a.debugStop(ctx)
	case action == "debug-eval":
		_ = a.debugEvaluate(ctx, "")
	case strings.HasPrefix(action, "debug-bp-toggle:"):
		rest := strings.TrimPrefix(action, "debug-bp-toggle:")
		path, line, ok := a.parseDebugLocAction(rest)
		if ok {
			a.toggleBreakpointAt(path, line)
		}
	case strings.HasPrefix(action, "debug-bp-jump:"):
		rest := strings.TrimPrefix(action, "debug-bp-jump:")
		path, line, ok := a.parseDebugLocAction(rest)
		if ok {
			a.jumpToDebugLocation(ctx, path, line)
		}
	case strings.HasPrefix(action, "debug-frame:"):
		if id, err := strconv.Atoi(strings.TrimPrefix(action, "debug-frame:")); err == nil {
			_ = a.debugSelectFrame(ctx, id)
		}
	}

	if a.page != nil {
		return a.page.Form().Focus(ctx, "")
	}
	return nil
}

func (a *App) parseDebugLocAction(rest string) (string, int, bool) {
	if idx := strings.LastIndex(rest, ":"); idx >= 0 {
		path := rest[:idx]
		line, err := strconv.Atoi(rest[idx+1:])
		if err != nil || path == "" || line <= 0 {
			return "", 0, false
		}
		return path, line, true
	}
	line, err := strconv.Atoi(rest)
	if err != nil || line <= 0 {
		return "", 0, false
	}
	path := a.activeDebugPath()
	if path == "" {
		return "", 0, false
	}
	return path, line, true
}

func (a *App) fillDebug(v *View) {
	ds := a.ensureDebug()
	ds.mu.Lock()
	defer ds.mu.Unlock()

	dv := debugView{
		Active:     ds.active,
		Running:    ds.running,
		Paused:     ds.paused,
		Status:     ds.status,
		StopReason: ds.stopReason,
		ThreadID:   ds.threadID,
		Path:       ds.path,
		Line:       ds.line,
		Program:    ds.program,
		EvalExpr:   ds.evalExpr,
		EvalResult: ds.evalResult,
		EvalError:  ds.evalError,
		LastError:  ds.lastError,
		Output:     append([]string(nil), ds.output...),
	}

	if len(ds.breakpoints) > 0 {
		paths := make([]string, 0, len(ds.breakpoints))
		for p, lines := range ds.breakpoints {
			if len(lines) > 0 {
				paths = append(paths, p)
			}
		}
		slices.Sort(paths)
		idx := 0
		for _, p := range paths {
			lineMap := ds.breakpoints[p]
			lines := make([]int, 0, len(lineMap))
			for ln, on := range lineMap {
				if on && ln > 0 {
					lines = append(lines, ln)
				}
			}
			slices.Sort(lines)
			for _, ln := range lines {
				dv.Breakpoints = append(dv.Breakpoints, debugBreakpointRow{
					Index:  idx,
					Path:   p,
					Name:   baseName(p),
					Line:   ln,
					Active: true,
				})
				idx++
			}
		}
	}

	for _, f := range ds.frames {
		srcPath := ""
		srcName := ""
		if f.Source != nil {
			srcPath = a.debugWorkspacePath(f.Source.Path)
			srcName = f.Source.Name
			if srcName == "" {
				srcName = baseName(srcPath)
			}
		}
		dv.Stack = append(dv.Stack, debugStackFrameRow{
			ID:       f.ID,
			Name:     f.Name,
			Path:     srcPath,
			Source:   srcName,
			Line:     f.Line,
			Selected: f.ID == ds.selectedFrameID,
		})
	}

	for _, vr := range ds.variables {
		dv.Variables = append(dv.Variables, debugVariableRow{
			Name:  vr.Name,
			Value: vr.Value,
			Type:  vr.Type,
		})
	}

	v.Debug = dv
}

func fetchFrameVariables(ctx context.Context, client *dap.Client, frameID int) ([]dap.Scope, []dap.Variable, error) {
	scopes, err := client.Scopes(ctx, dap.ScopesArguments{FrameID: frameID})
	if err != nil {
		return nil, nil, err
	}
	scope, ok := pickLocalScope(scopes)
	if !ok {
		return scopes, nil, nil
	}
	vars, err := client.Variables(ctx, dap.VariablesArguments{VariablesReference: scope.VariablesReference})
	if err != nil {
		return scopes, nil, err
	}
	return scopes, vars, nil
}

func pickLocalScope(scopes []dap.Scope) (dap.Scope, bool) {
	for _, s := range scopes {
		if s.VariablesReference > 0 && (s.PresentationHint == "locals" || strings.EqualFold(s.Name, "locals")) {
			return s, true
		}
	}
	for _, s := range scopes {
		if s.VariablesReference > 0 && !s.Expensive {
			return s, true
		}
	}
	for _, s := range scopes {
		if s.VariablesReference > 0 {
			return s, true
		}
	}
	return dap.Scope{}, false
}

func appendDebugOutputLocked(ds *debugState, raw string) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	ds.output = append(ds.output, lines...)
	if len(ds.output) > debugMaxOutputLines {
		ds.output = append([]string(nil), ds.output[len(ds.output)-debugMaxOutputLines:]...)
	}
}

func decodeDAPBody(raw []byte, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}
