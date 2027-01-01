package app

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/ownframe"
)

// The editor context menu adapts to what was right-clicked. The window hands
// the app only an element id, but it asks for rows while the pointer is still
// at the click, so the clicked line and column come from the cursor position.
// Nothing moves until a row runs; the row then acts on the clicked target,
// not on the old caret.

const (
	editorMenuID    = contextMenuIDPrefix + "ed:"
	editorMenuSubID = editorMenuID + "sub:"
	editorMenuOCID  = editorMenuID + "oc:"
)

// editorMenu is what the last editor right-click landed on.
type editorMenu struct {
	path  string
	group int
	// line and col are zero based; col is -1 right of the line's text.
	// hasPos is false below the last line.
	line, col int
	hasPos    bool
	// inSelection keeps the selection: the click landed inside it.
	inSelection bool

	word     string
	importOf string
	// test is the test enclosing the click. Go needs only its name; found
	// holds the rest for the other languages.
	test     string
	found    foundTest
	funcName bool // word names a function
	typeName bool // word names a struct, interface or other type
	problem  string
}

func menuSep() contextMenuRow { return contextMenuRow{Label: "-"} }

func menuRow(verb, label, hint string) contextMenuRow {
	return contextMenuRow{ID: editorMenuID + verb, Label: label, Hint: hint, Enabled: true}
}

// menuGroups joins the non-empty groups with separators.
func menuGroups(groups ...[]contextMenuRow) []contextMenuRow {
	var out []contextMenuRow

	for _, g := range groups {
		if len(g) == 0 {
			continue
		}

		if len(out) > 0 {
			out = append(out, menuSep())
		}

		out = append(out, g...)
	}

	return out
}

func editorMenuGroupFor(id string) (int, bool) {
	switch {
	case id == "code-body", id == "edit-surface", strings.HasPrefix(id, "edit-line-"):
		return 0, true
	case id == "code-body-2":
		return 1, true
	}

	return 0, false
}

// editorClickAt resolves the pointer to a zero-based line and raw column.
func (a *App) editorClickAt(group int) (line, col int, ok bool) {
	if a.viewPointerHook != nil {
		return a.viewPointerHook()
	}

	n, ok := a.pointerSourceLine(group)
	if !ok {
		return 0, 0, false
	}

	id := "code-body"
	if group == 1 {
		id = "code-body-2"
	}

	box, found := findBoxID(a.page.Boxes(), id)
	x, y := a.page.Window().CursorPosition()

	if found {
		if l, c, hit := a.pointerLineColIn(group, box.X, box.Y, float64(x), float64(y)); hit && l == n-1 {
			return l, c, true
		}
	}

	return n - 1, -1, true
}

// editorText is the text the pane shows: the live buffer when it is edited.
func (a *App) editorText(doc *fileDoc) string {
	if a.editing && a.edit != nil && a.edit.Path == doc.Path {
		return a.edit.Text()
	}

	return strings.Join(doc.Lines, "\n")
}

// editorContextMenu returns the rows for a right-click on editor text.
func (a *App) editorContextMenu(id string) ([]contextMenuRow, bool) {
	group, ok := editorMenuGroupFor(id)
	if !ok || a.mode != "explorer" || (group == 1 && !a.split) {
		return nil, false
	}

	doc := a.groupDoc(group)
	if doc == nil || doc.Err != "" || doc.Binary || doc.Image != nil {
		return nil, false
	}

	t := editorMenu{path: doc.Path, group: group, col: -1}
	text := a.editorText(doc)
	lines := strings.Split(text, "\n")

	if line, col, hit := a.editorClickAt(group); hit && line >= 0 && line < len(lines) {
		t.line, t.col, t.hasPos = line, col, true
	}

	// Only the left pane edits, so only it has a caret and a selection.
	editable := group == 0 && !doc.LargeReadOnly
	editing := editable && a.editing && a.edit != nil && a.edit.Path == doc.Path
	selected := editing && a.editCaret != a.editAnchor

	if selected {
		lo, hi := a.editSelectionRange()
		t.inSelection = true

		if t.hasPos {
			col := t.col
			if col < 0 {
				col = utf8.RuneCountInString(lines[t.line])
			}

			off := lineRuneOffsetInText(text, t.line) + col
			t.inSelection = off >= lo && off <= hi
		}

		selected = t.inSelection
	}

	if t.hasPos {
		a.analyzeClick(doc, lines, &t)
	}

	a.editorMenu = t

	return a.editorRows(doc, t, editable, editing, selected), true
}

// analyzeClick fills in what the clicked line and column are.
func (a *App) analyzeClick(doc *fileDoc, lines []string, t *editorMenu) {
	runes := []rune(lines[t.line])

	if t.col >= 0 && t.col < len(runes) && isIdentRune(runes[t.col]) {
		word := gotoDefinitionWordAt(lines[t.line], t.col)
		if !keywordAt(doc, lines, t.line, t.col, word) && !unicode.IsDigit([]rune(word)[0]) {
			t.word = word

			end := t.col
			for end < len(runes) && isIdentRune(runes[end]) {
				end++
			}

			t.funcName = end < len(runes) && runes[end] == '('
		}
	}

	if a.lspm != nil {
		for _, d := range a.lspm.diags[doc.Path] {
			if !d.Unopened && d.Line == t.line {
				t.problem = d.Message

				break
			}
		}
	}

	if doc.Lang == langGo {
		analyzeGoClick(doc.Path, lines, t)

		return
	}

	if found, ok := testAt(doc.Path, lines, t.line); ok {
		t.test, t.found = found.name, found
	}

	if spec := importOn(doc.Path, lines[t.line]); spec != "" {
		t.importOf, t.word = spec, ""
	}
}

// keywordAt reports whether the word is a keyword, by Go's token table or by
// the highlighter's class.
func keywordAt(doc *fileDoc, lines []string, line, col int, word string) bool {
	if doc.Lang == langGo {
		return token.Lookup(word).IsKeyword()
	}

	if line >= len(doc.Tokens) || line >= len(doc.Lines) || doc.Lines[line] != lines[line] {
		return false
	}

	for _, seg := range doc.Tokens[line] {
		n := utf8.RuneCountInString(seg.Text)
		if col < n {
			return seg.Class == classKw
		}

		col -= n
	}

	return false
}

var importLines = map[string]*regexp.Regexp{
	testLangPython: regexp.MustCompile(`^\s*(?:from\s+([\w.]+)\s+import\b|import\s+([\w.]+))`),
	testLangJS:     regexp.MustCompile(`^\s*(?:(?:import|export)\b[^'"]*?|.*\brequire\(\s*)['"]([^'"]+)['"]`),
	testLangRust:   regexp.MustCompile(`^\s*(?:pub\s+)?(?:use\s+([\w:]+)|mod\s+(\w+)\s*;)`),
}

// importOn is what a Python, JavaScript or Rust line imports, or "".
func importOn(file, line string) string {
	re := importLines[testLangOf(file)]
	if re == nil {
		return ""
	}

	if m := re.FindStringSubmatch(line); m != nil {
		for _, g := range m[1:] {
			if g != "" {
				return strings.TrimRight(g, ":")
			}
		}
	}

	return ""
}

// analyzeGoClick reads the enclosing declaration from the Go parse tree.
func analyzeGoClick(file string, lines []string, t *editorMenu) {
	fset := token.NewFileSet()
	// A partial tree is still useful while the file does not parse.
	f, _ := parser.ParseFile(fset, file, strings.Join(lines, "\n"), parser.ParseComments)
	if f == nil {
		return
	}

	lineOf := func(p token.Pos) int { return fset.Position(p).Line - 1 }

	for _, imp := range f.Imports {
		if lineOf(imp.Pos()) == t.line {
			if p, err := strconv.Unquote(imp.Path.Value); err == nil {
				t.importOf, t.word = p, ""
			}
		}
	}

	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok && t.word != "" && ts.Name.Name == t.word {
					t.typeName, t.funcName = true, false
				}
			}
		case *ast.FuncDecl:
			start := lineOf(d.Pos())
			if d.Doc != nil {
				start = lineOf(d.Doc.Pos())
			}

			if t.word != "" && d.Name.Name == t.word && lineOf(d.Name.Pos()) == t.line {
				t.funcName = true
			}

			if t.line < start || t.line > lineOf(d.End()) || !goFuncClosed(fset, lines, d) {
				continue
			}

			if strings.HasSuffix(file, "_test.go") && isGoTestFunc(d) {
				t.test = d.Name.Name
			}
		}
	}
}

// goFuncClosed rejects a function whose end the parser had to guess: an
// unclosed body would otherwise swallow the functions below it.
func goFuncClosed(fset *token.FileSet, lines []string, d *ast.FuncDecl) bool {
	if d.Body == nil || !d.Body.Rbrace.IsValid() {
		return false
	}

	from, to := fset.Position(d.Pos()).Line-1, fset.Position(d.Body.Rbrace).Line-1
	if from < 0 || to >= len(lines) {
		return false
	}

	if from == to {
		return true
	}

	for _, line := range lines[from+1 : to] {
		if strings.HasPrefix(line, "func ") {
			return false
		}
	}

	return strings.HasPrefix(lines[to], "}")
}

// isGoTestFunc follows cmd/go: TestX, BenchmarkX and FuzzX with one
// *testing parameter of the matching type.
func isGoTestFunc(d *ast.FuncDecl) bool {
	if d.Recv != nil || d.Type.Params == nil || len(d.Type.Params.List) != 1 || len(d.Type.Params.List[0].Names) > 1 {
		return false
	}

	star, ok := d.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}

	typ := ""

	switch x := star.X.(type) {
	case *ast.Ident:
		typ = x.Name
	case *ast.SelectorExpr:
		typ = x.Sel.Name
	}

	for prefix, want := range map[string]string{"Test": "T", "Benchmark": "B", "Fuzz": "F"} {
		rest, found := strings.CutPrefix(d.Name.Name, prefix)
		if !found || typ != want {
			continue
		}

		r, _ := utf8.DecodeRuneInString(rest)

		return rest == "" || !unicode.IsLower(r)
	}

	return false
}

// hasLanguageServer reports whether a server answers for path.
func (a *App) hasLanguageServer(file string) bool {
	m := a.lspm
	if m == nil || !m.enabled {
		return false
	}

	ld := m.docs[file]

	return ld != nil && !ld.skipped && ld.server != nil
}

// editorRows lays out the menu: what fits the click first, the rest behind
// the Git, OpenCode and More rows.
func (a *App) editorRows(doc *fileDoc, t editorMenu, editable, editing, selected bool) []contextMenuRow {
	lsp := a.hasLanguageServer(doc.Path)
	_, external := a.formatterFor(doc.Path)
	canFormat := editable && (lsp || external)
	isGo := doc.Lang == langGo

	var problem, tests, imports, nav, code, clip, file []contextMenuRow

	if t.problem != "" {
		if editable && lsp {
			problem = append(problem, menuRow("quickfix", "Quick Fix…", "Ctrl+."))
		}

		problem = append(problem, menuRow("problem", "Show Problem", ""))
	}

	if t.test != "" && !selected {
		tests = []contextMenuRow{
			menuRow("test-run:"+t.test, "Run "+clipProblemText(t.test, 26), ""),
		}

		if isGo {
			tests = append(tests,
				menuRow("test-debug:"+t.test, "Debug Test", ""),
				menuRow("test-cover:"+t.test, "Run Test with Coverage", ""),
				menuRow("test-package", "Run Package Tests", ""),
			)
		} else {
			tests = append(tests,
				menuRow("test-file", "Run File Tests", ""),
				menuRow("test-folder", "Run Folder Tests", ""),
			)
		}
	}

	if t.importOf != "" && !selected {
		if _, ok := a.importFile(t.path, t.importOf); ok || lsp || isGo {
			imports = append(imports, menuRow("package", "Go to Import", ""))
		}

		if editable && lsp {
			imports = append(imports, menuRow("organize", "Organize Imports", ""))
		}
	}

	if editable && t.word != "" && !selected {
		nav = append(nav, menuRow("definition", "Go to Definition", "Ctrl+D"))
		if lsp {
			nav = append(nav,
				menuRow("peek", "Peek Definition", ""),
				menuRow("references", "Find All References", "Shift+F12"),
			)

			switch {
			case t.typeName:
				nav = append(nav, menuRow("implementations", "Find Implementations", ""))
			case t.funcName:
				nav = append(nav, menuRow("calls", "Show Call Hierarchy", ""))
			}

			nav = append(nav,
				menuRow("rename", "Rename Symbol", "F2"),
				menuRow("sub:goto", "Go To More ▸", ""),
			)
		}
	}

	if selected {
		if canFormat && lsp {
			code = append(code, menuRow("format-selection", "Format Selection", ""))
		}

		if lsp {
			code = append(code, menuRow("refactor", "Refactor…", ""))
		}

		code = append(code, menuRow("search", "Search Workspace", "Ctrl+Shift+F"))
	} else if t.word == "" && t.test == "" && t.importOf == "" {
		// Empty area: file-wide actions.
		if canFormat {
			code = append(code, menuRow("format", "Format Document", ""))
		}

		if editable && lsp {
			code = append(code, menuRow("organize", "Organize Imports", ""))
		}

		if isGo {
			code = append(code, menuRow("test-package", "Run Package Tests", ""))
		} else if isTestFile(doc.Path, a.editorText(doc)) {
			code = append(code, menuRow("test-file", "Run File Tests", ""))
		}
	}

	if editing {
		clip = []contextMenuRow{
			{ID: "cut", Label: "Cut", Hint: "Ctrl+X", Enabled: selected},
			{ID: "copy", Label: "Copy", Hint: "Ctrl+C", Enabled: selected},
			{ID: "paste", Label: "Paste", Hint: "Ctrl+V", Enabled: true},
		}
	}

	if a.split {
		file = append(file, menuRow("sub:split", "Split ▸", ""))
	}

	file = append(file,
		menuRow("sub:git", "Git ▸", ""),
		menuRow("sub:opencode", "OpenCode ▸", ""),
		menuRow("sub:more", "More ▸", ""),
		menuRow("palette", "Command Palette…", "Ctrl+P >"),
	)

	// With a selection the clipboard is what a right-click is usually for.
	if selected {
		return menuGroups(clip, problem, code, file)
	}

	return menuGroups(problem, tests, imports, nav, code, clip, file)
}

// editorSubmenu returns the rows behind one "▸" row.
func (a *App) editorSubmenu(name string) []contextMenuRow {
	t := a.editorMenu
	doc := a.docs[t.path]

	if doc == nil {
		return nil
	}

	editable := t.group == 0 && !doc.LargeReadOnly
	editing := editable && a.editing && a.edit != nil && a.edit.Path == t.path
	selected := editing && t.inSelection

	var groups [][]contextMenuRow

	switch name {
	case "goto":
		groups = [][]contextMenuRow{{
			menuRow("type-definition", "Go to Type Definition", ""),
			menuRow("implementations", "Find Implementations", ""),
			menuRow("calls", "Show Call Hierarchy", ""),
		}}
	case "git":
		var change []contextMenuRow

		if _, ok := a.scmChangeFile(t.path); ok {
			change = append(change, menuRow("git-diff", "View Changes", ""))

			if a.isStaged(t.path) {
				change = append(change, contextMenuRow{ID: contextMenuUnstageFileID + t.path, Label: "Unstage Changes", Enabled: true})
			} else {
				change = append(change, contextMenuRow{ID: contextMenuStageFileID + t.path, Label: "Stage Changes", Enabled: true})
			}

			change = append(change, contextMenuRow{ID: contextMenuDiscardFileID + t.path, Label: "Discard Changes", Enabled: true})
		}

		view := []contextMenuRow{menuRow("git-blame", "Toggle Blame", "")}
		if a.ws.historyEligible(t.path) {
			view = append(view, contextMenuRow{ID: historyMenu + t.path, Label: "Local History…", Enabled: true})
		}

		view = append(view, menuRow("git-open", "Open Source Control", ""))
		groups = [][]contextMenuRow{change, view}
	case "opencode":
		oc := func(cmd, label string) contextMenuRow {
			return contextMenuRow{ID: editorMenuOCID + cmd, Label: label, Enabled: true}
		}

		var rows []contextMenuRow
		if selected {
			rows = append(rows, oc(paletteCmdOCExplainSelection, "Explain Selection"))
		}

		if t.problem != "" {
			rows = append(rows, oc(paletteCmdOCExplainProblem, "Explain Problem"), oc(paletteCmdOCFixProblem, "Fix Problem"))
		}

		if editable {
			rows = append(rows, oc(paletteCmdOCInlineEdit, "Edit Inline…"))
		}

		rows = append(rows, oc(paletteCmdOCReviewChanges, "Review Changes"), oc(paletteCmdOCStartTask, "Start Agent Task"))
		groups = [][]contextMenuRow{rows}
	case "more":
		var edits []contextMenuRow
		if editing {
			edits = []contextMenuRow{
				{ID: "select-all", Label: "Select All", Hint: "Ctrl+A", Enabled: true},
				{ID: "undo", Label: "Undo", Hint: "Ctrl+Z", Enabled: len(a.editUndo) > 0},
				{ID: "redo", Label: "Redo", Hint: "Ctrl+Y", Enabled: len(a.editRedo) > 0},
			}
		}

		var code []contextMenuRow
		if _, external := a.formatterFor(t.path); editable && (external || a.hasLanguageServer(t.path)) {
			code = append(code, menuRow("format", "Format Document", ""))
		}

		if !selected && (t.word != "" || t.hasPos) {
			code = append(code, menuRow("search", "Search Workspace", "Ctrl+Shift+F"))
		}

		paths := []contextMenuRow{
			{ID: contextMenuCopyPathID + t.path, Label: "Copy Relative Path", Enabled: true},
			{ID: contextMenuRevealID + t.path, Label: revealMenuLabel(), Enabled: true},
			menuRow("terminal", "Open in Integrated Terminal", ""),
		}
		groups = [][]contextMenuRow{edits, code, paths}
	case "split":
		id := "code-body"
		if t.group == 1 {
			id = "code-body-2"
		}

		rows, _ := a.splitContextMenu(id)
		groups = [][]contextMenuRow{rows}
	default:
		return nil
	}

	return menuGroups(groups...)
}

// focusEditorTarget makes the clicked pane active. It reports false when the
// pane no longer shows the clicked file.
func (a *App) focusEditorTarget() bool {
	t := a.editorMenu
	if doc := a.groupDoc(t.group); t.path == "" || doc == nil || doc.Path != t.path {
		return false
	}

	if a.split {
		a.setFocusGroup(t.group)
	}

	return true
}

// placeEditorCaret enters edit mode and moves the caret to the clicked point.
// A click inside the selection keeps the selection.
func (a *App) placeEditorCaret() bool {
	t := a.editorMenu
	if t.group != 0 || !a.focusEditorTarget() {
		return false
	}

	if !a.editing || a.edit == nil || a.edit.Path != t.path {
		scroll := a.scrollY
		a.toggleEdit()

		if !a.editing || a.edit == nil || a.edit.Path != t.path {
			return false
		}

		a.scrollTo(scroll)
	}

	if !t.hasPos || t.inSelection {
		return true
	}

	text := a.edit.Text()
	length := utf8.RuneCountInString(lineTextAt(text, t.line))
	col := t.col

	if col < 0 || col > length {
		col = length
	}

	off := lineRuneOffsetInText(text, t.line) + col
	a.setSingleCursor(off, off)
	a.clearBracket()
	a.refresh()

	return true
}

// editorMenuAction runs one editor menu row.
func (a *App) editorMenuAction(ctx context.Context, id string) (bool, error) {
	verb, ok := strings.CutPrefix(id, editorMenuID)
	if !ok {
		return false, nil
	}

	if name, sub := strings.CutPrefix(id, editorMenuSubID); sub {
		rows := a.editorSubmenu(name)
		items := make([]ownframe.MenuItem, 0, len(rows))

		for _, r := range rows {
			items = append(items, ownframe.MenuItem{ID: r.ID, Label: r.Label, Hint: r.Hint, Enabled: r.Enabled})
		}

		a.presentMenu(a.menuX, a.menuY, items)

		return true, nil
	}

	if !a.focusEditorTarget() {
		a.showToast("info", "Menu", "The file under the menu is no longer open.")
		a.refresh()

		return true, a.redrawMenuAction(ctx)
	}

	if err := a.runEditorVerb(ctx, verb); err != nil {
		return true, err
	}

	a.refresh()

	return true, a.redrawMenuAction(ctx)
}

func (a *App) runEditorVerb(ctx context.Context, verb string) error {
	t := a.editorMenu

	// Rows that act at the clicked point move the caret there first.
	atCaret := map[string]func(context.Context) error{
		"definition":      a.gotoDefinitionAtCaret,
		"type-definition": a.gotoTypeDefinitionAtCaret,
		"peek":            a.peekDefinition,
		"calls":           a.showCallHierarchy,
		"implementations": a.findImplementations,
		"references":      a.lspCommand(paletteCmdLSPReferences),
		"rename":          a.lspCommand(paletteCmdLSPRename),
		"quickfix":        a.lspCommand(paletteCmdLSPCodeAction),
		"refactor": func(ctx context.Context) error {
			return a.codeActionsOfKind(ctx, "refactor")
		},
		"organize": func(ctx context.Context) error {
			return a.codeActionsOfKind(ctx, "source.organizeImports")
		},
		"format-selection": a.lspCommand(paletteCmdLSPFormatSel),
		"format": func(ctx context.Context) error {
			if a.hasLanguageServer(t.path) {
				return a.formatWithLSP(ctx, false)
			}

			a.formatEditExternal(ctx, t.path)

			return nil
		},
	}

	if run, ok := atCaret[verb]; ok {
		if !a.placeEditorCaret() {
			return nil
		}

		return run(ctx)
	}

	if testLangOf(t.path) != testLangGo {
		scope, target := scopeOneTest, t.path

		switch {
		case verb == "test-file":
			scope = scopeTestFile
		case verb == "test-folder":
			scope, target = scopeTestFolder, path.Dir(t.path)
		case !strings.HasPrefix(verb, "test-run:"):
			scope = -1
		}

		if scope >= 0 {
			a.runFileTests(ctx, testLangOf(t.path), target, scope, t.found)

			return nil
		}
	}

	// The gutter helpers run a test by name, so edits that moved lines since
	// discovery cannot pick a neighbour.
	if name, ok := strings.CutPrefix(verb, "test-run:"); ok {
		a.runGutterTest(ctx, t.path, name)

		return nil
	}

	if name, ok := strings.CutPrefix(verb, "test-cover:"); ok {
		a.withCoverage(func() { a.runGutterTest(ctx, t.path, name) })

		// A run waiting for discovery must still collect coverage.
		if queued := a.tests.queuedRun; queued != nil {
			a.tests.queuedRun = func() { a.withCoverage(queued) }
		}

		return nil
	}

	if name, ok := strings.CutPrefix(verb, "test-debug:"); ok {
		return a.debugGutterTest(ctx, t.path, name)
	}

	if cmd, ok := strings.CutPrefix(verb, "oc:"); ok {
		if t.group == 0 && (t.problem != "" || cmd == paletteCmdOCInlineEdit) {
			a.placeEditorCaret()
		}

		return a.runOpenCodeAction(ctx, cmd)
	}

	switch verb {
	case "test-package":
		return a.testCommand(ctx, testCmdPrefix+"package")
	case "problem":
		a.placeEditorCaret()
		a.showProblems()
		a.showToast("info", "Problem", t.problem)
	case "package":
		return a.goToPackage(ctx)
	case "search":
		query := t.word
		if t.inSelection && a.editing && a.edit != nil && a.edit.Path == t.path {
			text, start, end := a.editSelection()
			query, _, _ = strings.Cut(sliceRuneRange(text, start, end), "\n")
		}

		if query != "" {
			a.searchQuery = clampFieldLen(query)
		}

		if err := a.openWorkspaceSearch(ctx); err != nil {
			return err
		}

		if query != "" {
			a.runWorkspaceSearch(ctx)
		}
	case "palette":
		if err := a.openPalette(ctx); err != nil {
			return err
		}

		a.paletteQuery = ">"
		a.page.Form().SetFormValue("palette", ">")
	case "terminal":
		dir := a.terminalDir()
		if a.ws != nil && !a.ws.Sample {
			dir = filepath.Dir(a.ws.Abs(t.path))
		}

		if a.startTerminalIn(ctx, a.terminalShell(), dir) {
			a.focusTerminal(ctx)
		}
	case "git-diff":
		a.setMode(ctx, "changes")
		a.selectDiff(t.path)
	case "git-blame":
		a.toggleBlame()
	case "git-open":
		a.setMode(ctx, "changes")
	}

	return nil
}

func (a *App) lspCommand(id string) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := a.runLSPPaletteCommand(ctx, id)

		return err
	}
}

// formatEditExternal runs the configured formatter on the edit buffer.
func (a *App) formatEditExternal(ctx context.Context, file string) {
	spec, ok := a.formatterFor(file)
	if !ok || a.edit == nil || a.edit.Path != file {
		return
	}

	dir, abs := "", file
	if a.ws != nil {
		dir, _, _, _ = a.ws.Locate(file)
		abs = a.ws.Abs(file)
	}

	text := a.edit.Text()

	out, ok := runFormatter(ctx, spec, dir, abs, text)
	if !ok {
		a.showToast("error", "Format document", "The formatter failed.")

		return
	}

	a.installFormatted(text, out)
}

// goToPackage opens the clicked import: a folder of the file's own module
// directly, anything else through the language server.
func (a *App) goToPackage(ctx context.Context) error {
	t := a.editorMenu
	if file, ok := a.importFile(t.path, t.importOf); ok {
		return a.jumpToDefinition(ctx, file, 0)
	}

	if doc := a.activeDoc(); doc != nil {
		lines := strings.Split(a.editorText(doc), "\n")
		if t.line < len(lines) {
			if i := strings.Index(lines[t.line], t.importOf); i >= 0 &&
				a.requestLSPDefinition(t.path, t.importOf, t.line, utf8.RuneCountInString(lines[t.line][:i]), "textDocument/definition", "Go to import", false) {
				return nil
			}
		}
	}

	a.showToast("info", "Go to import", t.importOf+" was not found in the project.")

	return nil
}

// importFile resolves an import without a server: a package of the file's Go
// module, or a relative JavaScript path.
func (a *App) importFile(from, spec string) (string, bool) {
	switch testLangOf(from) {
	case testLangGo:
		return a.modulePackageFile(from, spec)
	case testLangJS:
		if !strings.HasPrefix(spec, ".") {
			return "", false
		}

		base := path.Join(path.Dir(from), spec)

		for _, suffix := range []string{"", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", "/index.ts", "/index.js"} {
			if info, err := remote.Stat(a.ws.Abs(base + suffix)); err == nil && !info.IsDir() {
				return base + suffix, true
			}
		}
	}

	return "", false
}

// modulePackageFile finds a source file of an import that belongs to the
// module of from.
func (a *App) modulePackageFile(from, importPath string) (string, bool) {
	for root := path.Dir(from); ; root = path.Dir(root) {
		raw, err := a.ws.readFile(path.Join(root, "go.mod"))
		if err != nil {
			if root == "." || root == "/" {
				return "", false
			}

			continue
		}

		module := ""

		for _, line := range strings.Split(string(raw), "\n") {
			if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "module" {
				module = strings.Trim(fields[1], `"`)

				break
			}
		}

		rest, ok := strings.CutPrefix(importPath, module)
		if module == "" || !ok || (rest != "" && rest[0] != '/') {
			return "", false
		}

		dir := path.Join(root, rest)

		entries, err := remote.ReadDir(a.ws.Abs(dir))
		if err != nil {
			return "", false
		}

		// ReadDir sorts by name, so the pick is stable.
		for _, e := range entries {
			if name := e.Name(); !e.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				return path.Join(dir, name), true
			}
		}

		return "", false
	}
}

// splitFromTab opens a tab's file in a second pane.
func (a *App) splitFromTab(ctx context.Context, group int, file string) {
	if a.mode != "explorer" {
		return
	}

	other := 1
	if a.split {
		other = 1 - group
	} else {
		a.toggleSplit()
	}

	if doc := a.groupDoc(other); doc == nil || doc.Path != file {
		a.openFileIn(other, file)
	}
}
