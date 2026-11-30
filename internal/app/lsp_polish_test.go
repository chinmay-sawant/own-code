package app

import (
	"testing"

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
