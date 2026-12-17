package app

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

// LSP polish: semantic tokens recolor identifiers the built-in lexer cannot
// classify, inlay hints show parameter names and inferred types at the end of
// their line (opt-in), and folding ranges replace the indent heuristic when a
// server provides them. Each request is asked once per document version, only
// for the active document, and only when the server advertises it.

const paletteCmdInlayToggle = "lsp-inlay-toggle"

// polishDoc is the per-document state of the three requests.
type polishDoc struct {
	askedSem, askedFold, askedHint int
	// hints maps a line to the text drawn after it; hintVersion is the
	// document version they answer.
	hints       map[int]string
	hintVersion int
}

type polishState struct {
	docs map[string]*polishDoc
	// off remembers servers that do not support a feature: "sem", "fold" or
	// "hint" per server.
	off map[*lspServer]map[string]bool
}

// semanticEnabled, foldingEnabled and inlayEnabled resolve the three switches.
// Semantic tokens and folding default on; inlay hints default off.
func semanticEnabled(s *lspSettings) bool {
	return s == nil || s.SemanticTokens == nil || *s.SemanticTokens
}
func foldingEnabled(s *lspSettings) bool {
	return s == nil || s.FoldingRanges == nil || *s.FoldingRanges
}
func inlayEnabled(s *lspSettings) bool { return s != nil && s.InlayHints != nil && *s.InlayHints }

// setInlayHints flips the opt-in switch and saves settings.
func (a *App) setInlayHints(on bool) {
	next := cloneLSPSettings(a.settings.LSP)
	next.InlayHints = &on
	a.settings.LSP = next
	a.persistSettings()

	if m := a.lspm; m != nil {
		m.cfg = a.settings.LSP
		delete(m.ext.pol.docs, a.activeDocPath())
	}
}

func (st *polishState) doc(path string) *polishDoc {
	if st.docs == nil {
		st.docs = map[string]*polishDoc{}
	}

	pd := st.docs[path]
	if pd == nil {
		pd = &polishDoc{}
		st.docs[path] = pd
	}

	return pd
}

func (st *polishState) unsupported(srv *lspServer, feature string) bool {
	return st.off[srv][feature]
}

func (st *polishState) markUnsupported(srv *lspServer, feature string) {
	if st.off == nil {
		st.off = map[*lspServer]map[string]bool{}
	}

	if st.off[srv] == nil {
		st.off[srv] = map[string]bool{}
	}

	st.off[srv][feature] = true
}

// polishUnsupported is the reply of a request the server cannot answer.
type polishUnsupported struct{}

// pollPolish asks for whatever the active document is missing at its current
// version. It runs on the tick and reports a visible change.
func (m *lspManager) pollPolish() bool {
	a := m.app
	path := a.activeDocPath()

	if path == "" {
		return false
	}

	ld := m.docs[path]
	if ld == nil || ld.skipped || ld.server == nil || !ld.pendingAt.IsZero() {
		return false
	}

	st := &m.ext.pol
	pd := st.doc(path)

	if semanticEnabled(m.cfg) && pd.askedSem != ld.version && !st.unsupported(ld.server, "sem") {
		pd.askedSem = ld.version
		m.requestSemantic(ld)
	}

	if foldingEnabled(m.cfg) && pd.askedFold != ld.version && !st.unsupported(ld.server, "fold") {
		pd.askedFold = ld.version
		m.requestFolding(ld)
	}

	if inlayEnabled(m.cfg) && pd.askedHint != ld.version && !st.unsupported(ld.server, "hint") {
		pd.askedHint = ld.version
		m.requestInlay(ld)
	}

	return false
}

// requestPolish runs one request and hands the typed result to apply, but
// only while the document is still at the version that was asked.
func (m *lspManager) requestPolish(ld *lspDoc, feature string,
	work func(ctx context.Context, c *lsp.Client, sent *lspSent) (any, error),
	apply func(doc *fileDoc, res any) bool,
) {
	srv, path, version := ld.server, ld.path, ld.version
	st := &m.ext.pol

	m.callServer(srv, ld.uri, func(ctx context.Context, c *lsp.Client, sent *lspSent) (any, error) {
		if sent == nil || sent.version != version {
			return nil, errLSPNotSynced
		}

		return work(ctx, c, sent)
	}, func(_ context.Context, res any, err error) bool {
		cur := m.docs[path]
		if cur == nil || cur.server != srv || err != nil || cur.version != version || !cur.pendingAt.IsZero() {
			return false
		}

		if _, off := res.(polishUnsupported); off {
			st.markUnsupported(srv, feature)

			return false
		}

		doc := m.app.docs[path]
		if doc == nil {
			return false
		}

		return apply(doc, res)
	})
}

func (m *lspManager) requestSemantic(ld *lspDoc) {
	m.requestPolish(ld, "sem", func(ctx context.Context, c *lsp.Client, _ *lspSent) (any, error) {
		if !c.SupportsSemanticTokens() {
			return polishUnsupported{}, nil
		}

		return c.SemanticTokens(ctx, ld.uri)
	}, func(doc *fileDoc, res any) bool {
		toks, _ := res.([]lsp.SemanticToken)

		return applySemanticTokens(doc, toks)
	})
}

func (m *lspManager) requestFolding(ld *lspDoc) {
	m.requestPolish(ld, "fold", func(ctx context.Context, c *lsp.Client, _ *lspSent) (any, error) {
		if !c.SupportsFoldingRanges() {
			return polishUnsupported{}, nil
		}

		return c.FoldingRanges(ctx, ld.uri)
	}, func(doc *fileDoc, res any) bool {
		ranges, _ := res.([]lsp.FoldingRange)

		return doc.setServerFolds(ranges)
	})
}

func (m *lspManager) requestInlay(ld *lspDoc) {
	version, path := ld.version, ld.path

	m.requestPolish(ld, "hint", func(ctx context.Context, c *lsp.Client, sent *lspSent) (any, error) {
		if !c.SupportsInlayHints() {
			return polishUnsupported{}, nil
		}

		end := lsp.Position{Line: len(sent.lines), Character: 0}

		return c.InlayHints(ctx, ld.uri, lsp.Range{End: end})
	}, func(doc *fileDoc, res any) bool {
		hints, _ := res.([]lsp.InlayHint)
		pd := m.ext.pol.doc(path)
		pd.hints, pd.hintVersion = inlayLineText(doc, hints), version

		return true
	})
}

// ---- semantic tokens ----

// semanticClass maps a server token type to a highlight class. "" keeps the
// lexer's own class.
func semanticClass(tokType string, mods []string) string {
	switch tokType {
	case "namespace", "type", "class", "enum", "interface", "struct", "typeParameter":
		return classType
	case "function", "method":
		return classFn
	case "keyword", "modifier":
		return classKw
	case "string", "regexp":
		return classStr
	case "number":
		return classNum
	case "comment":
		return classCom
	case "macro":
		return classMeta
	case "decorator":
		return classDec
	case "enumMember":
		return classLit
	case "parameter", "variable", "property":
		for _, mod := range mods {
			if mod == "readonly" {
				return classLit
			}
		}

		return classVar
	}

	return ""
}

// applySemanticTokens recolors the document's cached tokens, mapping server
// UTF-16 columns from the unexpanded source line onto the tab-expanded
// doc.Lines. It reports whether anything changed.
func applySemanticTokens(doc *fileDoc, toks []lsp.SemanticToken) bool {
	if len(doc.Tokens) != len(doc.Lines) {
		return false
	}

	byLine := map[int][]lsp.SemanticToken{}

	for _, tok := range toks {
		if tok.Line >= 0 && tok.Line < len(doc.Lines) && tok.Length > 0 {
			byLine[tok.Line] = append(byLine[tok.Line], tok)
		}
	}

	changed := false

	for line, list := range byLine {
		next := overlaySemanticTabs(doc.Lines[line], doc.Tabs[line], doc.Tokens[line], list)
		if !sameSegments(next, doc.Tokens[line]) {
			doc.Tokens[line] = next
			changed = true
		}
	}

	return changed
}

// overlaySemantic returns segs with the token classes applied. A variable or
// parameter only recolors text the lexer left plain, so keywords, strings and
// comments keep their class.
func overlaySemantic(line string, segs []segment, toks []lsp.SemanticToken) []segment {
	return overlaySemanticTabs(line, nil, segs, toks)
}

func overlaySemanticTabs(line string, tabs []int, segs []segment, toks []lsp.SemanticToken) []segment {
	runes := []rune(line)
	classes := make([]string, len(runes))
	pos := 0

	for _, seg := range segs {
		for _, r := range seg.Text {
			if pos < len(classes) {
				classes[pos] = seg.Class
			}

			_ = r
			pos++
		}
	}

	if pos != len(runes) {
		return segs
	}

	for _, tok := range toks {
		class := semanticClass(tok.Type, tok.Modifiers)
		if class == "" {
			continue
		}

		from := utf16ToExpandedRuneCol(runes, tabs, tok.Start)
		to := utf16ToExpandedRuneCol(runes, tabs, tok.Start+tok.Length)

		for i := from; i < to && i < len(runes); i++ {
			if (class == classVar || class == classLit) && classes[i] != classPlain {
				continue
			}

			classes[i] = class
		}
	}

	var out []segment

	start := 0

	for i := 1; i <= len(runes); i++ {
		if i == len(runes) || classes[i] != classes[start] {
			out = addSeg(out, string(runes[start:i]), classes[start])
			start = i
		}
	}

	return finishLine(out)
}

// utf16ToExpandedRuneCol maps a UTF-16 code-unit offset on the original
// unexpanded line to a rune column in the tab-expanded line. Each entry in tabs
// marks the expanded rune column where a source '\t' (1 UTF-16 unit, expanded to
// tabWidth spaces) starts.
func utf16ToExpandedRuneCol(runes []rune, tabs []int, u16 int) int {
	if u16 <= 0 {
		return 0
	}

	n, ti := 0, 0

	for i := 0; i < len(runes); {
		for ti < len(tabs) && tabs[ti] < i {
			ti++
		}

		if ti < len(tabs) && tabs[ti] == i {
			if n+1 > u16 {
				return i
			}

			n++
			ti++
			i = min(i+tabWidth, len(runes))

			continue
		}

		w := 1
		if runes[i] >= 0x10000 {
			w = 2
		}

		if n+w > u16 {
			return i
		}

		n += w
		i++
	}

	return len(runes)
}

func sameSegments(a, b []segment) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i].Text != b[i].Text || a[i].Class != b[i].Class {
			return false
		}
	}

	return true
}

// ---- folding ranges ----

// setServerFolds installs the regions a server computed. They apply while the
// line count is unchanged; an edit that moves lines falls back to the indent
// regions until the next answer.
func (d *fileDoc) setServerFolds(ranges []lsp.FoldingRange) bool {
	folds := map[int]int{}

	for _, r := range ranges {
		if r.StartLine >= 0 && r.EndLine > r.StartLine && r.EndLine < len(d.Lines) {
			if end, ok := folds[r.StartLine]; !ok || r.EndLine > end {
				folds[r.StartLine] = r.EndLine
			}
		}
	}

	if len(folds) == 0 {
		return false
	}

	d.ServerFolds, d.serverFoldN = folds, len(d.Lines)
	d.regsKeyLines = -1 // rebuild the cached regions

	return true
}

// ---- inlay hints ----

const inlayLineRunes = 72

// inlayLineText joins the hints of each line into one trailing annotation.
func inlayLineText(doc *fileDoc, hints []lsp.InlayHint) map[int]string {
	sort.SliceStable(hints, func(i, j int) bool {
		if hints[i].Position.Line != hints[j].Position.Line {
			return hints[i].Position.Line < hints[j].Position.Line
		}

		return hints[i].Position.Character < hints[j].Position.Character
	})

	parts := map[int][]string{}

	for _, h := range hints {
		label := strings.TrimSpace(h.Label)
		if label == "" || h.Position.Line < 0 || h.Position.Line >= len(doc.Lines) {
			continue
		}

		parts[h.Position.Line] = append(parts[h.Position.Line], label)
	}

	out := make(map[int]string, len(parts))

	for line, list := range parts {
		text := strings.Join(list, " ")
		if utf8.RuneCountInString(text) > inlayLineRunes {
			text = string([]rune(text)[:inlayLineRunes-1]) + "…"
		}

		out[line] = text
	}

	return out
}

// inlayShows reports whether hints draw for doc right now.
func (a *App) inlayShows(doc *fileDoc) bool {
	if doc == nil || a.lspm == nil || !a.lspm.enabled || !inlayEnabled(a.settings.LSP) {
		return false
	}

	ld := a.lspm.docs[doc.Path]
	pd := a.lspm.ext.pol.docs[doc.Path]

	return ld != nil && pd != nil && len(pd.hints) > 0 && pd.hintVersion == ld.version && ld.pendingAt.IsZero()
}

// decorateInlay puts each line's hint text on its final visual row. It rides
// the inline-blame slot, so it shows only while blame is off.
func (a *App) decorateInlay(doc *fileDoc, rows []codeRow) {
	if !a.inlayShows(doc) {
		return
	}

	hints := a.lspm.ext.pol.docs[doc.Path].hints

	for i := range rows {
		row := &rows[i]

		text := hints[row.Line]
		if text == "" || row.Line < 0 || row.Line >= len(doc.Lines) {
			continue
		}

		row.BlameInlineEnd = utf8.RuneCountInString(doc.Lines[row.Line])
		if row.Start+codeRowRuneCount(*row) == row.BlameInlineEnd {
			row.BlameInline = text
			row.BlameTitle = "Inlay hints from the language server"
		}
	}
}
