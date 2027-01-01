package app

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

// Explorer context-menu rows that act on a folder: a terminal in it and a run
// of its tests.

const (
	contextMenuTerminalID  = contextMenuIDPrefix + "terminal-in:"
	contextMenuRunTestsID  = contextMenuIDPrefix + "run-tests:"
	runTestsInFolderLabel  = "Run Tests in Folder"
	runTestsInFileLabel    = "Run Tests in File"
	openInTerminalRowLabel = "Open in Integrated Terminal"
)

// explorerToolRows returns the rows added below the file operations. rel is
// "" for the empty space under the tree.
func (a *App) explorerToolRows(rel string, isDir bool) []contextMenuRow {
	onDisk := a.ws != nil && !a.ws.Sample && a.ws.Root != "" && (rel != "" || !a.ws.composite())
	rows := []contextMenuRow{
		{Label: "-"},
		{ID: contextMenuTerminalID + rel, Label: openInTerminalRowLabel, Enabled: onDisk},
	}
	switch {
	case rel != "" && isDir:
		rows = append(rows, contextMenuRow{ID: contextMenuRunTestsID + rel, Label: runTestsInFolderLabel, Enabled: onDisk})
	case a.isTestPath(rel):
		rows = append(rows, contextMenuRow{ID: contextMenuRunTestsID + rel, Label: runTestsInFileLabel, Enabled: onDisk})
	}
	return rows
}

// isTestPath reports whether a tree file holds tests. Rust keeps tests inside
// source files, so those are read.
func (a *App) isTestPath(rel string) bool {
	text := ""
	if testLangOf(rel) == testLangRust && a.ws != nil && !a.ws.Sample {
		raw, err := a.ws.readFile(rel)
		if err != nil {
			return false
		}
		text = string(raw)
	}
	return isTestFile(rel, text)
}

// explorerToolAction runs a row returned by explorerToolRows.
func (a *App) explorerToolAction(ctx context.Context, id string) (bool, error) {
	if rel, ok := strings.CutPrefix(id, contextMenuTerminalID); ok {
		a.openTerminalAt(ctx, rel)
		return true, a.redrawTreeMenu(ctx)
	}
	if rel, ok := strings.CutPrefix(id, contextMenuRunTestsID); ok {
		a.runExplorerTests(ctx, rel)
		a.refresh()
		return true, a.redrawTreeMenu(ctx)
	}
	return false, nil
}

// terminalDirFor is the folder a terminal opens in for one tree row: the row
// itself, or its parent for a file.
func (a *App) terminalDirFor(rel string) (string, bool) {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		return "", false
	}
	if rel == "" {
		return a.ws.Root, !a.ws.composite()
	}
	isDir, ok := a.lookupTreePath(rel)
	if !ok {
		return "", false
	}
	dir := a.ws.Abs(rel)
	if !isDir {
		dir = filepath.Dir(dir)
	}
	return dir, true
}

func (a *App) openTerminalAt(ctx context.Context, rel string) {
	if dir, ok := a.terminalDirFor(rel); ok {
		a.startTerminalIn(ctx, a.terminalShell(), dir)
	}
}

// runExplorerTests asks to run the tests of a folder or of one test file.
func (a *App) runExplorerTests(ctx context.Context, rel string) {
	isDir, ok := a.lookupTreePath(rel)
	if !ok || a.ws.Sample {
		return
	}
	lang, scope := testLangOf(rel), scopeTestFile
	if isDir {
		lang, scope = a.folderTestLang(rel), scopeTestFolder
	}
	if lang != testLangGo {
		a.runFileTests(ctx, lang, rel, scope, foundTest{})
		return
	}
	a.openTests(ctx)
	if a.startTests() == nil {
		a.showToast("info", "Tests unavailable", "Open a project on disk.")
		return
	}
	abs := testAbs(a.ws.Abs(rel))
	run := func() {
		if isDir {
			a.runTestScope(testexplorer.ScopeFolder, testexplorer.Selection{Dir: abs})
			return
		}
		var ids []testexplorer.ID
		for _, m := range a.tests.catalog.Modules {
			for _, p := range m.Packages {
				for _, t := range p.Tests {
					if t.Pos.File == abs {
						ids = append(ids, t.ID)
					}
				}
			}
		}
		if len(ids) == 0 {
			a.showToast("info", "Nothing to run", "No test found in "+rel+".")
			a.refresh()
			return
		}
		a.runTestScope(testexplorer.ScopeTest, testexplorer.Selection{IDs: ids})
	}
	if a.tests.discovering && len(a.tests.catalog.Modules) == 0 {
		a.tests.queuedRun = run
		a.showToast("info", "Tests", "Discovering tests; the run starts when that finishes.")
		return
	}
	run()
}
