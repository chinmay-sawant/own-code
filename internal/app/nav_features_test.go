package app

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chinmay-sawant/ownframe"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

// navFake is a language server that answers by method from a table.
type navFake struct {
	mu      sync.Mutex
	caps    string
	results map[string]func(params json.RawMessage) string
	calls   map[string]int
}

func (f *navFake) connect(_ lsp.ServerConfig, _ string, opt lsp.Options) (*lsp.Client, error) {
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	conn := lsp.NewConn(sr, sw)

	go func() {
		for {
			m, err := conn.Read()
			if err != nil || m.Method == "exit" {
				_ = sw.Close()

				return
			}

			if m.ID == nil {
				continue
			}

			res := "null"

			f.mu.Lock()
			f.calls[m.Method]++
			if m.Method == "initialize" {
				res = `{"capabilities":{"textDocumentSync":1` + f.caps + `}}`
			} else if fn := f.results[m.Method]; fn != nil {
				res = fn(m.Params)
			}
			f.mu.Unlock()

			_ = conn.Write(&lsp.Message{ID: m.ID, Result: json.RawMessage(res)})
		}
	}()

	return lsp.NewClient(cr, cw, opt), nil
}

const (
	navAllCaps = `,"definitionProvider":true,"implementationProvider":true,"callHierarchyProvider":true`
	navMainSrc = "package a\n\nfunc run() {\n\tTarget()\n}\n"
	navLibSrc  = "package a\n\n// Target does it.\nfunc Target() {\n\tleaf()\n}\n\nfunc leaf() {}\n"
)

// navTestApp opens main.go with the caret on "Target".
func navTestApp(t *testing.T, caps string) (*App, *navFake, string) {
	t.Helper()

	app, _, dir := lspTestApp(t, map[string]string{"main.go": navMainSrc, "lib.go": navLibSrc})
	fake := &navFake{caps: caps, calls: map[string]int{}, results: map[string]func(json.RawMessage) string{}}
	m := app.lspManager()
	m.connect = fake.connect

	app.openFile("main.go")
	placeCaretOn(t, app, "Target")
	pump(t, app, "server ready", func() bool {
		ld := m.docs["main.go"]
		if ld == nil || ld.server == nil {
			return false
		}

		ld.server.smu.Lock()
		defer ld.server.smu.Unlock()

		return ld.server.client != nil
	})

	return app, fake, dir
}

func navJSON(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

func navRange(line, col, n int) lsp.Range {
	return lsp.Range{Start: lsp.Position{Line: line, Character: col}, End: lsp.Position{Line: line, Character: col + n}}
}

func navText(a *App) string {
	var b strings.Builder

	for _, item := range a.navItems() {
		v := item.view
		b.WriteString(v.Toggle + v.Label + " " + v.Loc)

		for _, s := range v.Segments {
			b.WriteString(strings.ReplaceAll(s.Text, "\u00a0", " "))
		}

		b.WriteString("\n")
	}

	return b.String()
}

func navPress(t *testing.T, a *App, action string) {
	t.Helper()

	if err := a.onClick(context.Background(), ownframe.Box{ID: strings.ReplaceAll(action, ":", "-"), Action: action}); err != nil {
		t.Fatalf("click %s: %v", action, err)
	}
}

func navClickAt(t *testing.T, a *App, id string) {
	t.Helper()

	box, ok := a.Page().BoxByID(id)
	if !ok {
		t.Fatalf("no box %q", id)
	}

	if err := a.Page().Click(context.Background(), box.X+box.W/2, box.Y+box.H/2); err != nil {
		t.Fatalf("click %s: %v", id, err)
	}
}

func navIndexOf(t *testing.T, a *App, label string) int {
	t.Helper()

	for i, item := range a.navItems() {
		if strings.HasPrefix(item.view.Label, label) {
			return i
		}
	}

	t.Fatalf("no row %q in:\n%s", label, navText(a))

	return -1
}

func TestPeekDefinitionShowsTargetAndCloses(t *testing.T) {
	app, fake, dir := navTestApp(t, navAllCaps)
	uri := lsp.URIFromPath(filepath.Join(dir, "lib.go"))
	fake.results["textDocument/definition"] = func(json.RawMessage) string {
		return navJSON([]lsp.Location{{URI: uri, Range: navRange(3, 5, 6)}})
	}

	if err := app.peekDefinition(context.Background()); err != nil {
		t.Fatal(err)
	}

	pump(t, app, "peek", func() bool { return len(app.peek.lines) > 0 })

	if app.activeDocPath() != "main.go" {
		t.Fatalf("peek left the file: %s", app.activeDocPath())
	}

	v := app.view.Nav
	if !v.Show || !v.Peek || v.Sub != "lib.go:4" || v.Note != "" {
		t.Fatalf("view = %+v", v)
	}

	if text := navText(app); !strings.Contains(text, "func Target() {") || !strings.Contains(text, "    leaf()") {
		t.Fatalf("peek lines:\n%s", text)
	}

	// Escape dismisses; the close button does too.
	if err := app.onKeyDown(context.Background(), "escape"); err != nil {
		t.Fatal(err)
	}

	if app.peek.kind != navNone || app.view.Nav.Show {
		t.Fatal("Escape did not close the peek")
	}

	if err := app.peekDefinition(context.Background()); err != nil {
		t.Fatal(err)
	}

	pump(t, app, "peek again", func() bool { return len(app.peek.lines) > 0 })
	// Real pointer presses: one on the peeked code must not reach the editor
	// underneath, one on the close button closes.
	caret := app.editCaret
	navClickAt(t, app, "nav-line-5")

	if app.editCaret != caret || !app.view.Nav.Show {
		t.Fatalf("press on the panel: caret %d -> %d, show=%v", caret, app.editCaret, app.view.Nav.Show)
	}

	navClickAt(t, app, "nav-close")

	if app.view.Nav.Show {
		t.Fatal("close button did not close the peek")
	}
}

func TestPeekDefinitionFallsBackToIndexAndOpens(t *testing.T) {
	app, _, _ := navTestApp(t, navAllCaps) // definition answers null

	if err := app.peekDefinition(context.Background()); err != nil {
		t.Fatal(err)
	}

	pump(t, app, "fallback", func() bool { return len(app.peek.lines) > 0 })

	if v := app.view.Nav; !strings.Contains(v.Note, "local index") || v.Sub != "lib.go:4" {
		t.Fatalf("view = %+v", v)
	}

	navPress(t, app, "nav-jump")

	if app.activeDocPath() != "lib.go" || app.view.Nav.Show {
		t.Fatalf("Open: path=%s show=%v", app.activeDocPath(), app.view.Nav.Show)
	}
}

func TestCallHierarchyExpandsAndJumps(t *testing.T) {
	app, fake, dir := navTestApp(t, navAllCaps)
	lib := lsp.URIFromPath(filepath.Join(dir, "lib.go"))
	main := lsp.URIFromPath(filepath.Join(dir, "main.go"))
	item := func(name, uri string, line, col int) lsp.CallHierarchyItem {
		r := navRange(line, col, len(name))

		return lsp.CallHierarchyItem{Name: name, Kind: 12, URI: uri, Range: r, SelectionRange: r, Data: json.RawMessage(`"` + name + `"`)}
	}
	target, run, leaf := item("Target", lib, 3, 5), item("run", main, 2, 5), item("leaf", lib, 7, 5)
	asked := func(params json.RawMessage) string {
		var p struct{ Item lsp.CallHierarchyItem }
		_ = json.Unmarshal(params, &p)

		return strings.Trim(string(p.Item.Data), `"`) // Data must come back
	}

	fake.results["textDocument/prepareCallHierarchy"] = func(json.RawMessage) string {
		return navJSON([]lsp.CallHierarchyItem{target})
	}
	fake.results["callHierarchy/incomingCalls"] = func(p json.RawMessage) string {
		if asked(p) != "Target" {
			return "[]"
		}

		// "\tTarget()" in main.go: one call.
		return navJSON([]lsp.CallHierarchyIncomingCall{{From: run, FromRanges: []lsp.Range{navRange(3, 1, 6)}}})
	}
	fake.results["callHierarchy/outgoingCalls"] = func(p json.RawMessage) string {
		switch asked(p) {
		case "Target":
			return navJSON([]lsp.CallHierarchyOutgoingCall{{To: leaf, FromRanges: []lsp.Range{navRange(4, 1, 4)}}})
		case "leaf": // recursion back to the root
			return navJSON([]lsp.CallHierarchyOutgoingCall{{To: target}})
		}

		return "[]"
	}

	if err := app.showCallHierarchy(context.Background()); err != nil {
		t.Fatal(err)
	}

	loaded := func(id string, dir CallDirection) bool {
		g := app.CallGraph()
		if g == nil {
			return false
		}

		s, _ := g.State(id, dir)

		return s == CallLoaded
	}
	pump(t, app, "root calls", func() bool {
		g := app.CallGraph()

		return g != nil && loaded(g.Root, CallIncoming) && loaded(g.Root, CallOutgoing)
	})

	g := app.CallGraph()
	text := navText(app)
	for _, want := range []string{"Called By", "▸run main.go:4", "Calls", "▸leaf lib.go:8"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}

	leafID := "lib.go:8:6"
	navPress(t, app, "nav-toggle:"+navJSON(navIndexOf(t, app, "leaf")))
	pump(t, app, "leaf calls", func() bool { return loaded(leafID, CallOutgoing) })

	if text := navText(app); !strings.Contains(text, "Target (recursive) lib.go:4") {
		t.Fatalf("cycle not marked:\n%s", text)
	}

	if len(g.Symbols()) != 3 || len(g.Edges()) != 3 {
		t.Fatalf("graph: %d symbols %+v", len(g.Symbols()), g.Edges())
	}

	in := g.Neighbors(g.Root, CallIncoming)
	if len(in) != 2 { // run, and leaf through the recursion
		t.Fatalf("incoming = %+v", in)
	}

	// A caller opens at the call site; the panel stays.
	navPress(t, app, "nav-open:"+navJSON(navIndexOf(t, app, "run")))

	if line, col := app.editCaretLineCol(); app.activeDocPath() != "main.go" || line != 3 || col != 1 {
		t.Fatalf("jump: %s %d:%d", app.activeDocPath(), line, col)
	}

	if !app.view.Nav.Show {
		t.Fatal("panel closed after a jump")
	}
}

func TestImplementationsListEmptyAndUnsupported(t *testing.T) {
	ask := func(t *testing.T, app *App) {
		t.Helper()

		if err := app.findImplementations(context.Background()); err != nil {
			t.Fatal(err)
		}

		pump(t, app, "implementations", func() bool { return !app.peek.busy })
	}

	app, fake, dir := navTestApp(t, navAllCaps)
	ask(t, app)

	if !strings.Contains(app.view.Nav.Note, "No implementations") {
		t.Fatalf("empty note = %q", app.view.Nav.Note)
	}

	uri := lsp.URIFromPath(filepath.Join(dir, "lib.go"))
	fake.mu.Lock()
	fake.results["textDocument/implementation"] = func(json.RawMessage) string {
		return navJSON([]lsp.Location{{URI: uri, Range: navRange(7, 5, 4)}})
	}
	fake.mu.Unlock()
	ask(t, app)

	if text := navText(app); !strings.Contains(text, "func leaf() {} lib.go:8") {
		t.Fatalf("rows:\n%s", text)
	}

	navPress(t, app, "nav-open:0")

	if line, col := app.editCaretLineCol(); app.activeDocPath() != "lib.go" || line != 7 || col != 5 {
		t.Fatalf("jump: %s %d:%d", app.activeDocPath(), line, col)
	}

	app, fake, _ = navTestApp(t, "")
	ask(t, app)

	if !strings.Contains(app.view.Nav.Note, "does not support") {
		t.Fatalf("note = %q", app.view.Nav.Note)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()

	if fake.calls["textDocument/implementation"] != 0 {
		t.Fatal("asked a server without the capability")
	}
}

func TestNavPanelDropsStaleReplyAndReportsNoServer(t *testing.T) {
	app, fake, _ := navTestApp(t, navAllCaps)
	fake.results["textDocument/implementation"] = func(json.RawMessage) string {
		time.Sleep(50 * time.Millisecond)

		return "null"
	}

	if err := app.findImplementations(context.Background()); err != nil {
		t.Fatal(err)
	}

	app.closeNav()

	deadline := time.Now().Add(300 * time.Millisecond)
	pump(t, app, "stale reply", func() bool { return time.Now().After(deadline) })

	if app.view.Nav.Show {
		t.Fatal("a late reply reopened the panel")
	}

	app.lspm.enabled = false

	if err := app.showCallHierarchy(context.Background()); err != nil {
		t.Fatal(err)
	}

	if v := app.view.Nav; !v.Show || v.Note != navNoServer || app.CallGraph() != nil {
		t.Fatalf("view = %+v", v)
	}
}

func TestNavPaletteCommands(t *testing.T) {
	app, _, _ := navTestApp(t, navAllCaps)

	for _, id := range []string{paletteCmdLSPPeek, paletteCmdLSPCalls, paletteCmdLSPImpls} {
		app.closeNav()

		if handled, err := app.runLSPPaletteCommand(context.Background(), id); !handled || err != nil {
			t.Fatalf("%s: handled=%v err=%v", id, handled, err)
		}

		if !app.view.Nav.Show {
			t.Fatalf("%s showed nothing", id)
		}
	}
}
