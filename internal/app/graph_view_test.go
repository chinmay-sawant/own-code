package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

func graphLabels(a *App) string {
	var out []string
	for _, n := range a.view.Graph.Nodes {
		out = append(out, n.Label)
	}

	return strings.Join(out, " ")
}

func TestCodeGraphDrawsExpandsAndJumps(t *testing.T) {
	app, fake, dir := navTestApp(t, navAllCaps)
	lib := lsp.URIFromPath(filepath.Join(dir, "lib.go"))
	main := lsp.URIFromPath(filepath.Join(dir, "main.go"))
	item := func(name, uri string, line int) lsp.CallHierarchyItem {
		r := navRange(line, 5, len(name))

		return lsp.CallHierarchyItem{Name: name, Kind: 12, URI: uri, Range: r, SelectionRange: r, Data: json.RawMessage(`"` + name + `"`)}
	}
	target, run, leaf := item("Target", lib, 3), item("run", main, 2), item("leaf", lib, 7)
	asked := func(params json.RawMessage) string {
		var p struct{ Item lsp.CallHierarchyItem }
		_ = json.Unmarshal(params, &p)

		return strings.Trim(string(p.Item.Data), `"`)
	}
	fake.results["textDocument/prepareCallHierarchy"] = func(json.RawMessage) string {
		return navJSON([]lsp.CallHierarchyItem{target})
	}
	fake.results["callHierarchy/incomingCalls"] = func(p json.RawMessage) string {
		if asked(p) != "Target" {
			return "[]"
		}

		return navJSON([]lsp.CallHierarchyIncomingCall{{From: run}})
	}
	fake.results["callHierarchy/outgoingCalls"] = func(p json.RawMessage) string {
		switch asked(p) {
		case "Target":
			return navJSON([]lsp.CallHierarchyOutgoingCall{{To: leaf}})
		case "leaf": // back to the root
			return navJSON([]lsp.CallHierarchyOutgoingCall{{To: target}})
		}

		return "[]"
	}

	ctx := context.Background()
	if handled, err := app.runLSPPaletteCommand(ctx, paletteCmdCodeGraph); !handled || err != nil {
		t.Fatalf("command: %v %v", handled, err)
	}

	pump(t, app, "graph", func() bool { return len(app.view.Graph.Nodes) == 3 })

	y := map[string]int{}
	for _, n := range app.view.Graph.Nodes {
		y[n.Label] = n.Y
	}

	if !(y["run"] < y["Target"] && y["Target"] < y["leaf"]) || len(app.view.Graph.Lines) == 0 {
		t.Fatalf("layout: %v, %d lines", y, len(app.view.Graph.Lines))
	}

	// Expanding the callee finds the recursion and names it on the box.
	navPress(t, app, "graph-more:1:lib.go:8:6")
	pump(t, app, "expanded", func() bool {
		for _, n := range app.view.Graph.Nodes {
			if n.Label == "leaf" && strings.Contains(n.Sub, "↻ Target") {
				return true
			}
		}

		return false
	})

	// Typing is swallowed, Escape closes the graph but keeps the panel.
	before := app.editCaret
	if err := app.onKeyDown(ctx, "down"); err != nil || app.editCaret != before {
		t.Fatalf("key reached the editor: %v", err)
	}

	if err := app.onKeyDown(ctx, "escape"); err != nil {
		t.Fatal(err)
	}

	if app.view.Graph.Show || !app.view.Nav.Show {
		t.Fatalf("escape: graph=%v panel=%v", app.view.Graph.Show, app.view.Nav.Show)
	}

	// With a side panel open, clicks must still reach the floating panels.
	if err := app.openOpenCodePanel(ctx); err != nil {
		t.Fatal(err)
	}

	navClickAt(t, app, "nav-graph")

	if !app.view.Graph.Show {
		t.Fatal("panel button did not open the graph")
	}

	if right := app.view.Graph.Left + app.view.Graph.Width; right > app.windowControlLeftPx()+app.editorWidth() {
		t.Fatalf("graph reaches under the side panel: right edge %d", right)
	}

	navClickAt(t, app, "graph-close")

	if app.view.Graph.Show {
		t.Fatal("close button did not close the graph")
	}

	navPress(t, app, "nav-graph")
	navPress(t, app, "graph-open:0:main.go:3:6")

	if line, _ := app.editCaretLineCol(); app.activeDocPath() != "main.go" || line != 2 || app.view.Graph.Show {
		t.Fatalf("jump: %s line %d", app.activeDocPath(), line)
	}
}

func TestPackageGraph(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":                 "module example.com/m\n",
		"cmd/tool/main.go":       "package main\n\nimport (\n\t\"fmt\"\n\t\"example.com/m/internal/app\"\n)\n",
		"internal/app/a.go":      "package app\n",
		"internal/app/app.go":    "// App.\npackage app\n\nimport \"example.com/m/internal/store\"\n",
		"internal/app/a_test.go": "package app\n\nimport \"example.com/m/cmd/tool\"\n",
		"internal/store/s.go":    "package store\n",
		"testdata/x.go":          "package x\n",
		"nested/go.mod":          "module other\n",
		"nested/n.go":            "package n\n",
	} {
		writeFile(t, dir, name, text)
	}

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(app.Close)

	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if handled, err := app.runLSPPaletteCommand(ctx, paletteCmdPackageGraph); !handled || err != nil {
		t.Fatalf("command: %v %v", handled, err)
	}

	pump(t, app, "packages", func() bool { return app.graph.pkg != nil })

	if got := graphLabels(app); got != "cmd/tool internal/app internal/store" {
		t.Fatalf("packages = %q (%s)", got, app.view.Graph.Note)
	}

	n := app.view.Graph.Nodes
	if !(n[0].Y < n[1].Y && n[1].Y < n[2].Y) || app.view.Graph.Note != "3 packages, 2 imports." {
		t.Fatalf("layout %d %d %d, note %q", n[0].Y, n[1].Y, n[2].Y, app.view.Graph.Note)
	}

	navClickAt(t, app, "graph-more-1")

	on := 0
	for _, l := range app.view.Graph.Lines {
		if l.On {
			on++
		}
	}

	if on == 0 {
		t.Fatal("selecting highlighted nothing")
	}

	navClickAt(t, app, "graph-open-1")

	if line, _ := app.editCaretLineCol(); app.activeDocPath() != "internal/app/app.go" || line != 1 || app.view.Graph.Show {
		t.Fatalf("open: %s line %d", app.activeDocPath(), line)
	}
}

func TestPackageGraphTruncatesAndNeedsModule(t *testing.T) {
	g := &pkgGraph{module: "m"}
	for i := range graphMaxNodes + 5 {
		g.pkgs = append(g.pkgs, &pkgNode{path: "m/p" + strconv.Itoa(i), rel: "p" + strconv.Itoa(i)})
	}

	app := newRunTestApp(t)
	app.graph.pkg = g

	if nodes, _, total := app.packageNodes(); len(nodes) != graphMaxNodes || total != graphMaxNodes+5 {
		t.Fatalf("nodes %d of %d", len(nodes), total)
	}

	if got := loadPackageGraph([]string{t.TempDir()}); !strings.Contains(got.note, "go.mod") {
		t.Fatalf("note = %q", got.note)
	}
}
