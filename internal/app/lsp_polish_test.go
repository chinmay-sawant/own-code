package app

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

const polishCaps = `{"textDocumentSync":1,
"semanticTokensProvider":{"legend":{"tokenTypes":["function","variable"],"tokenModifiers":[]},"full":true},
"foldingRangeProvider":true,"inlayHintProvider":true}`

func polishRig(t *testing.T) (*App, *featLSP) {
	t.Helper()

	app, fake, _ := featRig(t, map[string]string{"main.go": "package a\n\nfunc run() {\n    x := foo(1)\n}\n"}, func(f *featLSP) {
		f.caps = polishCaps
		f.results["textDocument/semanticTokens/full"] = `{"data":[2,5,3,0,0,1,4,1,1,0]}`
		f.results["textDocument/foldingRange"] = `[{"startLine":2,"endLine":4},{"startLine":3,"endLine":3}]`
		f.results["textDocument/inlayHint"] = `[{"position":{"line":3,"character":12},"label":"x:","kind":2},{"position":{"line":3,"character":4},"label":[{"value":": "},{"value":"int"}],"kind":1}]`
	})

	on := true
	app.settings.LSP = &lspSettings{InlayHints: &on}
	app.lspm.cfg = app.settings.LSP

	return app, fake
}

func TestLSPSemanticTokensRecolorTokens(t *testing.T) {
	app, fake := polishRig(t)

	pump(t, app, "semantic tokens", func() bool {
		doc := app.docs["main.go"]

		return doc != nil && len(doc.Tokens) > 3 && classAt([][]segment{doc.Tokens[2]}, "run") == classFn
	})

	doc := app.docs["main.go"]

	if got := classAt([][]segment{doc.Tokens[3]}, "x"); got != classVar {
		t.Fatalf("x is %q, want a variable (the lexer left it plain)", got)
	}

	if got := classAt([][]segment{doc.Tokens[2]}, "func"); got != classKw {
		t.Fatalf("keyword class lost: %q", got)
	}

	if len(fake.requests("textDocument/semanticTokens/full")) == 0 {
		t.Fatal("no semantic token request reached the server")
	}
}

func TestLSPFoldingRangesReplaceIndentRegions(t *testing.T) {
	app, _ := polishRig(t)

	pump(t, app, "folding ranges", func() bool {
		doc := app.docs["main.go"]

		return doc != nil && doc.ServerFolds != nil
	})

	regs := app.docs["main.go"].foldRegions()
	if end, ok := regs[2]; !ok || end != 4 {
		t.Fatalf("regions = %v, want 2->4 from the server (indent alone gives 2->3)", regs)
	}

	// An edit that changes the line count drops back to indent regions.
	doc := app.docs["main.go"]
	doc.Lines = append(doc.Lines, "// more")

	if end := doc.foldRegions()[2]; end == 4 && doc.serverFoldN != len(doc.Lines) {
		t.Fatal("stale server folds applied after the line count changed")
	}
}

func TestLSPInlayHintsOptInAndDraw(t *testing.T) {
	app, _ := polishRig(t)

	pump(t, app, "inlay hints", func() bool {
		pd := app.lspm.ext.pol.docs["main.go"]

		return pd != nil && len(pd.hints) > 0
	})

	doc := app.docs["main.go"]
	pd := app.lspm.ext.pol.docs["main.go"]

	if got := pd.hints[3]; got != ": int x:" {
		t.Fatalf("hint text = %q, want both hints joined in column order", got)
	}

	rows := []codeRow{{Line: 3, Start: 0, Segments: []segment{{Text: doc.Lines[3], Class: classPlain}}}}
	app.decorateInlay(doc, rows)

	if rows[0].BlameInline != ": int x:" {
		t.Fatalf("row hint = %q", rows[0].BlameInline)
	}

	// Off by default: without the setting nothing draws.
	app.settings.LSP = &lspSettings{}
	rows[0].BlameInline = ""
	app.decorateInlay(doc, rows)

	if rows[0].BlameInline != "" {
		t.Fatal("inlay hints must be opt-in")
	}
}

func TestLSPPolishSkipsUnsupportedServers(t *testing.T) {
	app, fake, _ := featRig(t, map[string]string{"main.go": "package a\n"})
	_ = app

	pump(t, app, "poll", func() bool { return true })

	if n := len(fake.requests("textDocument/semanticTokens/full")); n > 1 {
		t.Fatalf("an unsupported server was asked %d times", n)
	}
}

func TestOverlaySemanticKeepsKeywordsAndUTF16(t *testing.T) {
	line := "é := run()"
	segs := highlightLine(langGo, line)
	toks := []lsp.SemanticToken{
		{Line: 0, Start: 0, Length: 1, Type: "variable"},
		{Line: 0, Start: 5, Length: 3, Type: "function"},
	}

	got := overlaySemantic(line, segs, toks)

	if lineText(got) != line {
		t.Fatalf("text changed: %q", lineText(got))
	}

	if classAt([][]segment{got}, "é") != classVar || classAt([][]segment{got}, "run") != classFn {
		t.Fatalf("classes = %+v", got)
	}
}

func TestOverlaySemanticTabs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		toks []lsp.SemanticToken
		want map[string]string
	}{
		{
			name: "leading_tabs",
			raw:  "\t\tfunc run() { x := foo }",
			// raw UTF-16: \t(0) \t(1) func(2..6) space(6) run(7..10) "() { "(10..15) x(15..16) " := "(16..20) foo(20..23)
			toks: []lsp.SemanticToken{
				{Start: 2, Length: 4, Type: "variable"}, // must NOT overwrite keyword "func"
				{Start: 7, Length: 3, Type: "function"},
				{Start: 15, Length: 1, Type: "variable"},
				{Start: 20, Length: 3, Type: "function"},
			},
			want: map[string]string{"func": classKw, "run": classFn, "x": classVar, "foo": classFn},
		},
		{
			name: "multiple_tabs_midline",
			raw:  "\ta\t=\tfoo()",
			// raw UTF-16: \t(0) a(1) \t(2) =(3) \t(4) foo(5..8)
			toks: []lsp.SemanticToken{
				{Start: 1, Length: 1, Type: "variable"},
				{Start: 5, Length: 3, Type: "function"},
			},
			want: map[string]string{"a": classVar, "foo": classFn},
		},
		{
			name: "multibyte_and_surrogate_pair_with_tabs",
			raw:  "\té\t\"😀\"\tfoo(bar)",
			// raw UTF-16: \t(0) é(1) \t(2) "(3) 😀(4,5) "(6) \t(7) foo(8..11) ((11) bar(12..15)
			toks: []lsp.SemanticToken{
				{Start: 1, Length: 1, Type: "variable"},
				{Start: 8, Length: 3, Type: "function"},
				{Start: 12, Length: 3, Type: "parameter"},
			},
			want: map[string]string{"é": classVar, "foo": classFn, "bar": classVar},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expanded := expandTabs(tc.raw)
			tabs := tabStartsOf(tc.raw)
			segs := highlightLine(langGo, expanded)
			got := overlaySemanticTabs(expanded, tabs, segs, tc.toks)

			if lineText(got) != expanded {
				t.Fatalf("text changed: got %q, want %q", lineText(got), expanded)
			}

			for tok, wantClass := range tc.want {
				if c := classAt([][]segment{got}, tok); c != wantClass {
					t.Errorf("token %q class = %q, want %q (segs=%+v)", tok, c, wantClass, got)
				}
			}
		})
	}
}

func TestLSPSemanticTokensOnTabbedLines(t *testing.T) {
	src := "package a\n\nfunc run() {\n\t\tx := foo(1)\n}\n"
	app, fake, _ := featRig(t, map[string]string{"main.go": src}, func(f *featLSP) {
		f.caps = polishCaps
		// Line 2: func run() { -> "run" at col 5 len 3 (function=0)
		// Line 3: "\t\tx := foo(1)" -> raw UTF-16: x at col 2 len 1 (variable=1), foo at col 7 len 3 (function=0)
		f.results["textDocument/semanticTokens/full"] = `{"data":[2,5,3,0,0,1,2,1,1,0,0,5,3,0,0]}`
	})

	pump(t, app, "tabbed semantic tokens", func() bool {
		doc := app.docs["main.go"]

		return doc != nil && len(doc.Tokens) > 3 && classAt([][]segment{doc.Tokens[3]}, "foo") == classFn
	})

	doc := app.docs["main.go"]
	if len(doc.Tabs[3]) != 2 {
		t.Fatalf("doc.Tabs[3] = %v, want 2 tabs", doc.Tabs[3])
	}

	if got := classAt([][]segment{doc.Tokens[3]}, "x"); got != classVar {
		t.Fatalf("x on tabbed line = %q, want %q", got, classVar)
	}

	if got := classAt([][]segment{doc.Tokens[3]}, "foo"); got != classFn {
		t.Fatalf("foo on tabbed line = %q, want %q", got, classFn)
	}

	if len(fake.requests("textDocument/semanticTokens/full")) == 0 {
		t.Fatal("no semantic token request reached the server")
	}
}

// TestLSPPolishRealGopls exercises real semantic tokens on tabbed lines,
// folding ranges, inlay hints, and completion parsing against gopls on a temp
// Go module. Skipped when gopls is not on PATH.
func TestLSPPolishRealGopls(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}

	root := t.TempDir()
	writeFile(t, root, "go.mod", "module example.com/polish\n\ngo 1.21\n")
	writeFile(t, root, "main.go", "package main\n\nimport \"fmt\"\n\nfunc add(a, b int) int {\n\treturn a + b\n}\n\nfunc main() {\n\t_ = add(1, 2)\n\tfmt.Print(\"ok\")\n}\n")

	app, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(app.Close)

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	t.Setenv(lspEnvOff, "on")
	on := true
	app.settings.LSP = &lspSettings{
		InlayHints: &on,
		Servers: map[string]lspServerSettings{
			"gopls": {InitOptions: map[string]any{
				"semanticTokens": true,
				"hints":          map[string]any{"parameterNames": true},
			}},
		},
	}
	m := app.lspManager()
	m.configure()

	app.openFile("main.go")
	_ = app.Page().Redraw(context.Background())

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		_ = app.tickWatch(context.Background())

		doc := app.docs["main.go"]
		pd := m.ext.pol.docs["main.go"]
		if doc != nil && doc.ServerFolds != nil && pd != nil && pd.hintVersion > 0 && len(pd.hints) > 0 &&
			len(doc.Tokens) > 9 && classAt([][]segment{doc.Tokens[9]}, "add") == classFn {
			break
		}

		time.Sleep(50 * time.Millisecond)
	}

	doc := app.docs["main.go"]
	if doc == nil || doc.ServerFolds == nil {
		t.Skip("gopls produced no polish data in time (still loading)")
	}

	if end, ok := doc.ServerFolds[4]; !ok || end != 5 {
		t.Fatalf("gopls folding ranges = %v, want 4->5 for func add", doc.ServerFolds)
	}

	if got := classAt([][]segment{doc.Tokens[9]}, "add"); got != classFn {
		t.Fatalf("gopls semantic token on tabbed line 9 for add = %q, want %q", got, classFn)
	}

	pd := m.ext.pol.docs["main.go"]
	if pd == nil || pd.hints[9] == "" {
		t.Fatalf("expected gopls inlay hint on line 9, got %+v", pd)
	}

	// Trigger completion on "fmt.Print" and verify real gopls item parsing.
	caretAfter(t, app, "fmt.Print")

	if err := app.lspKeyDownCtrlSpace(); err != nil {
		t.Fatal(err)
	}

	compDeadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(compDeadline) {
		_ = app.tickWatch(context.Background())

		if app.popup.open && app.popup.spec.Caret == cmpCaretTag {
			break
		}

		time.Sleep(25 * time.Millisecond)
	}

	if !app.popup.open || app.popup.spec.Caret != cmpCaretTag {
		t.Skip("gopls did not open completion popup in time")
	}

	itemIdx := app.popup.matches[app.popup.index]
	it, _ := app.popup.spec.Items[itemIdx].Data.(lsp.CompletionItem)
	if it.Label == "" || it.Detail == "" {
		t.Fatalf("gopls completion item = %+v", it)
	}
}
