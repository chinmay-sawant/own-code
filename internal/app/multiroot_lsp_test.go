package app

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

// multiRootServers is a set of in-process servers, one per connect.
type multiRootServers struct {
	mu      sync.Mutex
	shares  bool
	started []string // root of each server
	opens   map[string]string
	folders []string // "+dir" and "-dir" notifications
}

func (f *multiRootServers) connect(_ lsp.ServerConfig, root string, opt lsp.Options) (*lsp.Client, error) {
	f.mu.Lock()
	f.started = append(f.started, root)
	f.mu.Unlock()

	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	conn := lsp.NewConn(sr, sw)

	go func() {
		defer func() { _ = sw.Close() }()

		for {
			m, err := conn.Read()
			if err != nil {
				return
			}

			reply := func(v any) {
				raw, _ := json.Marshal(v)
				_ = conn.Write(&lsp.Message{ID: m.ID, Result: raw})
			}

			switch m.Method {
			case "initialize":
				caps := map[string]any{"textDocumentSync": 1, "workspaceSymbolProvider": true}
				if f.shares {
					caps["workspace"] = map[string]any{"workspaceFolders": map[string]any{"supported": true, "changeNotifications": true}}
				}
				reply(map[string]any{"capabilities": caps})
			case "textDocument/didOpen":
				var p lsp.DidOpenParams
				_ = json.Unmarshal(m.Params, &p)
				f.mu.Lock()
				f.opens[p.TextDocument.URI] = root
				f.mu.Unlock()
				params, _ := json.Marshal(lsp.PublishDiagnosticsParams{URI: p.TextDocument.URI, Diagnostics: []lsp.Diagnostic{
					{Severity: lsp.SeverityError, Message: "boom " + filepath.Base(root)},
				}})
				_ = conn.Write(&lsp.Message{Method: "textDocument/publishDiagnostics", Params: params})
			case "workspace/didChangeWorkspaceFolders":
				var p struct {
					Event struct{ Added, Removed []lsp.WorkspaceFolder }
				}
				_ = json.Unmarshal(m.Params, &p)
				f.mu.Lock()
				for _, w := range p.Event.Added {
					f.folders = append(f.folders, "+"+w.Name)
				}
				for _, w := range p.Event.Removed {
					f.folders = append(f.folders, "-"+w.Name)
				}
				f.mu.Unlock()
			case "workspace/symbol":
				reply([]map[string]any{{"name": "Sym", "kind": 12, "location": lsp.Location{URI: lsp.URIFromPath(filepath.Join(root, "main.go"))}}})
			case "shutdown":
				reply(nil)
			case "exit":
				return
			}
		}
	}()

	return lsp.NewClient(cr, cw, opt), nil
}

func multiRootLSPApp(t *testing.T, shares bool) (*App, *multiRootServers, string) {
	t.Helper()
	t.Setenv(lspEnvOff, "on")
	a, base := multiRootSearchApp(t, map[string]string{
		"own-code/main.go":  "package main\n",
		"ownframe/main.go":  "package main\n",
		"blinkless/main.go": "package main\n",
	})
	f := &multiRootServers{shares: shares, opens: map[string]string{}}
	m := a.lspManager()
	m.connect = f.connect

	for _, path := range []string{"own-code/main.go", "ownframe/main.go", "blinkless/main.go"} {
		a.openFileAt(0, path, true)
	}

	return a, f, base
}

func pumpMultiRoot(t *testing.T, a *App, what string, done func() bool) {
	t.Helper()
	waitMultiRoot(t, what, func() bool {
		if err := a.pollLSP(context.Background()); err != nil {
			t.Fatal(err)
		}

		return done()
	})
}

func problemPaths(a *App) string {
	m := a.lspm
	m.rebuildProblems()

	var out []string
	for _, p := range m.shown {
		out = append(out, p.Path)
	}

	return strings.Join(out, ",")
}

func TestMultiRootLSPIndependentServers(t *testing.T) {
	a, f, base := multiRootLSPApp(t, false)
	m := a.lspm
	all := "own-code/main.go,ownframe/main.go,blinkless/main.go"

	pumpMultiRoot(t, a, "diagnostics", func() bool { return problemPaths(a) == all })

	f.mu.Lock()
	for _, repo := range []string{"own-code", "ownframe", "blinkless"} {
		uri := lsp.URIFromPath(filepath.Join(base, repo, "main.go"))
		if got := f.opens[uri]; got != filepath.Join(base, repo) {
			t.Errorf("%s opened on server %q", repo, got)
		}
	}
	if len(f.started) != 3 || len(f.folders) != 0 {
		t.Errorf("started %v folders %v", f.started, f.folders)
	}
	f.mu.Unlock()

	// A definition in another folder maps to that folder's path.
	targets := m.resolveDefinitionTargets([]lsp.Location{{URI: lsp.URIFromPath(filepath.Join(base, "blinkless", "main.go"))}})
	if len(targets) != 1 || targets[0].path != "blinkless/main.go" {
		t.Fatalf("targets = %+v", targets)
	}

	// Problems narrow to one folder; the status totals stay whole.
	a.showProblems()
	for a.multiSearch.problems != "ownframe" {
		a.cycleProblemRoot()
	}
	view := a.lspViewData()
	if problemPaths(a) != "ownframe/main.go" || view.Shown.Total != 1 || view.Total != 3 || !view.Root.Show {
		t.Fatalf("filtered = %q view %+v", problemPaths(a), view)
	}
	for a.multiSearch.problems != "gone" {
		a.cycleProblemRoot()
	}
	if note := a.lspViewData().Root.Note; note != "Partial results: gone unavailable." {
		t.Fatalf("note = %q", note)
	}
	for a.multiSearch.problems != "" {
		a.cycleProblemRoot()
	}

	// Ctrl+T merges the servers' answers.
	m.requestRootSymbols("Sym")
	pumpMultiRoot(t, a, "symbols", func() bool { return len(m.ext.sym.wsRows) == 3 })
	a.paletteQuery = "Sym"
	var syms []string
	for _, s := range a.workspaceSymbolRows() {
		syms = append(syms, s.Path)
	}
	if strings.Join(syms, ",") != all {
		t.Fatalf("symbols = %v", syms)
	}

	// A folder that goes away takes its server and diagnostics with it.
	a.ws.markRootUnavailable(a.ws.rootNode("ownframe"), "lost")
	pumpMultiRoot(t, a, "removal", func() bool { return problemPaths(a) == "own-code/main.go,blinkless/main.go" })
	if len(m.servers) != 2 {
		t.Fatalf("servers = %d", len(m.servers))
	}
}

func TestMultiRootLSPSharedServerFolders(t *testing.T) {
	a, f, _ := multiRootLSPApp(t, true)
	m := a.lspm

	pumpMultiRoot(t, a, "diagnostics", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()

		return len(f.opens) == 3 && len(f.folders) == 2 && strings.Count(problemPaths(a), ",") == 2
	})
	if len(f.started) != 1 || len(m.servers) != 1 {
		t.Fatalf("started %v", f.started)
	}

	f.mu.Lock()
	first := filepath.Base(f.started[0])
	f.mu.Unlock()
	gone := "ownframe"
	if first == gone {
		gone = "blinkless"
	}
	a.ws.markRootUnavailable(a.ws.rootNode(gone), "lost")
	pumpMultiRoot(t, a, "folder removal", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()

		return slices.Contains(f.folders, "-"+gone)
	})
	if len(m.servers) != 1 || strings.Contains(problemPaths(a), gone) {
		t.Fatalf("servers %d problems %s", len(m.servers), problemPaths(a))
	}
}
