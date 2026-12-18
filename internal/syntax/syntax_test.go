package syntax

import (
	"strings"
	"testing"
)

func lineText(segs []Segment) string {
	var b strings.Builder

	for _, seg := range segs {
		b.WriteString(seg.Text)
	}

	return b.String()
}

func classesOf(lines [][]Segment) map[string]bool {
	out := map[string]bool{}

	for _, line := range lines {
		for _, seg := range line {
			for _, class := range strings.Fields(seg.Class) {
				out[class] = true
			}
		}
	}

	return out
}

func TestIsImagePath(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"a.png", "b.JPG", "c.jpeg", "d.gif", "e.SVG"} {
		if !IsImagePath(p) {
			t.Errorf("IsImagePath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"a.go", "b.txt", "c.webp", "d.exe"} {
		if IsImagePath(p) {
			t.Errorf("IsImagePath(%q) = true, want false", p)
		}
	}
}

func TestLanguageOf(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"backend/probe.go":     LangGo,
		"tools/report.py":      LangPython,
		"web/app.js":           LangJS,
		"web/app.ts":           LangJS,
		"README.md":            LangMarkdown,
		"web/styles.css":       LangCSS,
		"config/package.json":  LangJSON,
		"web/index.html":       LangHTML,
		"config/services.yaml": LangYAML,
		"scripts/deploy.sh":    LangShell,
		"Makefile":             LangMakefile,
		"assets/logo.png":      LangImage,
		"LICENSE":              LangPlain,
	}

	for path, want := range cases {
		if got := LanguageOf(path); got != want {
			t.Errorf("%s: got %s, want %s", path, got, want)
		}
	}
}

func TestJavaScriptTokens(t *testing.T) {
	t.Parallel()

	src := []string{
		"// fetch the latest round",
		"export async function loadRound(tag = 'all') {",
		"  const response = await fetch(`/api/checks?tag=${tag}`);",
		"  if (response.ok === true) return response.json();",
		"  throw new Error('bad status');",
		"}",
	}
	got := Tokenize(LangJS, src)
	classes := classesOf(got)

	for _, want := range []string{ClassKw, ClassFn, ClassStr, ClassCom, ClassVar, ClassLit} {
		if !classes[want] {
			t.Errorf("missing token class %q", want)
		}
	}

	for i, line := range src {
		if line != "" && lineText(got[i]) != line {
			t.Errorf("line %d text changed", i+1)
		}
	}
}

func TestPythonTripleQuotedString(t *testing.T) {
	t.Parallel()

	src := []string{
		"class Report:",
		"    \"\"\"Summarise one window.",
		"",
		"    The docstring spans lines.",
		"    \"\"\"",
		"    def rows(self, since):",
		"        return self._query(since)  # comment",
	}
	got := Tokenize(LangPython, src)

	if !classesOf(got)[ClassStr] {
		t.Fatal("no string token")
	}

	if !classesOf(got)[ClassCom] {
		t.Fatal("no comment token")
	}

	for i, line := range src {
		if line != "" && lineText(got[i]) != line {
			t.Errorf("line %d text changed", i+1)
		}
	}
}

func TestGoFunctionReceivers(t *testing.T) {
	t.Parallel()

	got := Tokenize(LangGo, []string{
		"func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {",
		"type Result struct {",
		"func NewProber(timeout time.Duration) *Prober {",
	})
	classes := classesOf(got)

	if !classes[ClassFn] || !classes[ClassType] {
		t.Fatalf("classes = %v", classes)
	}

	found := false
	for _, seg := range got[0] {
		if strings.TrimSpace(seg.Text) == "ServeHTTP" && seg.Class == ClassFn {
			found = true
		}
	}
	if !found {
		t.Fatalf("ServeHTTP not highlighted as a function: %+v", got[0])
	}
}

func TestMarkdownStructure(t *testing.T) {
	t.Parallel()

	src := []string{
		"# Title",
		"",
		"## Section",
		"",
		"```go",
		"fmt.Println(\"inside a fence\")",
		"```",
		"",
		"Use **bold** and [`link`](https://example.com).",
		"- one item",
	}
	got := Tokenize(LangMarkdown, src)
	classes := classesOf(got)

	for _, want := range []string{ClassH1, ClassH2, ClassCode, ClassBold, ClassLink, ClassPunc} {
		if !classes[want] {
			t.Errorf("missing %q: %v", want, classes)
		}
	}

	for i, line := range src {
		if line != "" && lineText(got[i]) != line {
			t.Errorf("line %d text changed: %q", i+1, lineText(got[i]))
		}
	}
}

func TestMarkupTokens(t *testing.T) {
	t.Parallel()

	cases := map[string][]string{
		LangCSS:   {"@media (max-width: 900px) {", "  .card { color: #ff00aa; }"},
		LangJSON:  {"{", "  \"name\": \"beacon\",", "  \"port\": 8099", "}"},
		LangHTML:  {"<button class=\"chip\" data-tag=\"api\">API</button>"},
		LangYAML:  {"services:", "  - name: checkout", "    tags: [api]"},
		LangShell: {"#!/bin/sh", "set -eu", "for file in *.go; do echo \"$file\"; done"},
	}

	for lang, lines := range cases {
		got := Tokenize(lang, lines)

		for i, line := range lines {
			if lineText(got[i]) != line {
				t.Errorf("%s line %d text changed", lang, i+1)
			}
		}
	}
}

func TestHTMLEmbeddedSyntax(t *testing.T) {
	t.Parallel()

	lines := []string{
		`<style>body { color: red; }</STYLE>`,
		`<script>`,
		`  const ready = x < other;`,
		`  /* incomplete comment`,
		`</script><main>Ready</main>`,
	}
	got := Tokenize(LangHTML, lines)
	for i, line := range lines {
		if text := lineText(got[i]); text != line {
			t.Fatalf("line %d = %q, want %q", i+1, text, line)
		}
	}
	for _, want := range []struct {
		line        int
		text, class string
	}{
		{0, "color", ClassAttr},
		{2, "const", ClassKw},
		{3, "incomplete comment", ClassCom},
		{4, "main", ClassTag},
	} {
		found := false
		for _, seg := range got[want.line] {
			if seg.Class == want.class && strings.Contains(seg.Text, want.text) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("line %d missing %q with class %s: %+v", want.line+1, want.text, want.class, got[want.line])
		}
	}
}

func TestHighlightLineAlwaysHasText(t *testing.T) {
	t.Parallel()

	for _, lang := range []string{LangGo, LangPython, LangJS, LangMarkdown, LangCSS, LangJSON, LangHTML, LangYAML, LangShell, LangPlain} {
		got := HighlightLine(lang, "")
		if len(got) == 0 || lineText(got) == "" {
			t.Errorf("%s: empty line produced no text", lang)
		}
	}
}

func TestSpacesAtTokenBoundaries(t *testing.T) {
	t.Parallel()

	got := HighlightLine(LangGo, "Service string")
	if lineText(got) != "Service string" {
		t.Fatalf("text = %q", lineText(got))
	}

	for i := 0; i+1 < len(got); i++ {
		if strings.HasSuffix(got[i].Text, " ") {
			t.Fatalf("segment %d ends with a space: %+v", i, got)
		}
	}
}

func TestCache_IncrementalReuse(t *testing.T) {
	t.Parallel()

	lines := []string{
		"package main",
		"",
		"func add(a, b int) int {",
		"\treturn a + b",
		"}",
		"",
		"func sub(a, b int) int {",
		"\treturn a - b",
		"}",
	}

	cache := NewCache(LangGo)
	initial := cache.Tokenize(lines)
	if len(initial) != len(lines) {
		t.Fatalf("expected %d lines, got %d", len(lines), len(initial))
	}

	p0 := &initial[0][0]
	p2 := &initial[2][0]

	linesCopy := make([]string, len(lines))
	copy(linesCopy, lines)
	linesCopy[7] = "\treturn a - b - 1"

	cache.MarkDirty(7)
	updated := cache.Tokenize(linesCopy)

	if lineText(updated[7]) != "\treturn a - b - 1" {
		t.Fatalf("line 7 not updated: %q", lineText(updated[7]))
	}
	if &updated[0][0] != p0 {
		t.Errorf("line 0 was re-allocated instead of reused")
	}
	if &updated[2][0] != p2 {
		t.Errorf("line 2 was re-allocated instead of reused")
	}
}

func TestCache_MultilinePropagation(t *testing.T) {
	t.Parallel()

	lines := []string{
		"package main",
		"/*",
		"start of block comment",
		"end of block comment",
		"*/",
		"func hello() {}",
	}

	cache := NewCache(LangGo)
	initial := cache.Tokenize(lines)

	if !classesOf([][]Segment{initial[2]})[ClassCom] {
		t.Fatalf("line 2 should be comment")
	}
	if !classesOf([][]Segment{initial[5]})[ClassKw] {
		t.Fatalf("line 5 should be func keyword")
	}

	linesCopy := make([]string, len(lines))
	copy(linesCopy, lines)
	linesCopy[4] = "// no longer closing"

	cache.MarkDirty(4)
	updated := cache.Tokenize(linesCopy)

	if classesOf([][]Segment{updated[5]})[ClassKw] {
		t.Errorf("line 5 still has keyword class after block comment extended")
	}
	if !classesOf([][]Segment{updated[5]})[ClassCom] {
		t.Errorf("line 5 missing comment class after block comment extended")
	}
}

func TestCache_SameCountRescansLaterChangedLines(t *testing.T) {
	t.Parallel()

	lines := []string{
		"package main",
		"",
		"func alpha() int {",
		"\tx := 1",
		"\treturn x",
		"}",
		"",
		"func beta() int {",
		"\ty := 2",
		"\treturn y",
		"}",
		"",
	}

	cache := NewCache(LangGo)
	cache.Tokenize(lines)

	// Same line count, two non-contiguous edits with no dirty marks:
	// content comparison alone must rescan both changed lines. The old
	// walk stopped at the first clean line after the first edit and
	// cleared every dirty flag, leaving the later line stale.
	lines[4] = "\treturn x + 1"
	lines[9] = "\treturn y + 2"

	updated := cache.Tokenize(lines)
	if got := lineText(updated[4]); got != lines[4] {
		t.Errorf("line 4 tokens = %q, want %q", got, lines[4])
	}
	if got := lineText(updated[9]); got != lines[9] {
		t.Errorf("line 9 tokens = %q, want %q (later dirty line was skipped)", got, lines[9])
	}
	if got := lineText(updated[3]); got != lines[3] {
		t.Errorf("unchanged line 3 tokens = %q, want %q", got, lines[3])
	}
}
