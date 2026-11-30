package app

import (
	"sort"
)

// Per-file soft wrap.
//
// The global wrap setting (the Z key) is the default. A file can carry its own
// override: wrapByFile[path] is true (always wrap), false (never wrap), or
// absent (follow the global setting). Only file views read overrides; diffs
// and the merge view keep the global setting.
//
// Z flips what the active file is actually using: its override when it has
// one, the global setting otherwise, so Z behaves exactly as before for
// anyone who never creates an override. Two palette commands manage the
// override: View: Toggle Wrap for This File and View: Use Global Wrap for This
// File.

// maxWrapOverrides bounds the saved override list.
const maxWrapOverrides = 256

// wrapForPath is the effective wrap for one file.
func (a *App) wrapForPath(path string) bool {
	if v, ok := a.wrapByFile[path]; ok {
		return v
	}

	return a.wrap
}

// wrapForGroup is the effective wrap for the file one editor group shows.
func (a *App) wrapForGroup(group int) bool {
	if doc := a.groupDoc(group); doc != nil {
		return a.wrapForPath(doc.Path)
	}

	return a.wrap
}

// wrapNow is the effective wrap of the view that has focus: the focused
// group's file in the explorer, the global setting in diff-like modes.
func (a *App) wrapNow() bool {
	if a.mode != "explorer" {
		return a.wrap
	}

	return a.wrapForGroup(a.activeGroup())
}

// wrapFirstPane is the wrap the first pane paints with: its file's setting in
// the explorer, the global setting in diff-like modes.
func (a *App) wrapFirstPane() bool {
	if a.mode != "explorer" {
		return a.wrap
	}

	return a.wrapForGroup(0)
}

// activeWrapPath is the file the focused group shows, or "".
func (a *App) activeWrapPath() string {
	if a.mode != "explorer" {
		return ""
	}

	if doc := a.groupDoc(a.activeGroup()); doc != nil {
		return doc.Path
	}

	return ""
}

// hasWrapOverride reports whether path carries its own wrap setting.
func (a *App) hasWrapOverride(path string) bool {
	_, ok := a.wrapByFile[path]

	return ok
}

// changeWrap runs one wrap change and keeps the top source line in view. A
// group whose file now wraps loses its horizontal offset, as it always did
// when the global setting turned wrap on.
func (a *App) changeWrap(change func()) {
	line := a.topSourceLine()

	change()

	for group := 0; group < 2; group++ {
		if a.wrapForGroup(group) {
			a.scrollXGrp[group] = 0
		}
	}

	if a.wrapForGroup(0) {
		a.scrollX = 0
	}

	a.viewportCols = 0

	if doc := a.activeDoc(); doc != nil {
		a.scrollTo(a.rowOfLine(doc, a.activeGroup(), line) * a.zx(rowH))
	} else {
		a.scrollTo(line * a.zx(rowH))
	}

	a.persistSession()
}

// toggleWrapThisFile gives the active file the opposite of what it uses now,
// as an explicit override.
func (a *App) toggleWrapThisFile() {
	path := a.activeWrapPath()
	if path == "" {
		a.showToast("info", "Wrap", "Open a file in the editor first.")
		a.refresh()

		return
	}

	next := !a.wrapForPath(path)

	a.changeWrap(func() {
		if a.wrapByFile == nil {
			a.wrapByFile = map[string]bool{}
		}

		a.wrapByFile[path] = next
	})

	a.showToast("info", "Wrap", baseName(path)+" now "+wrapWord(next)+" on its own. Z flips it.")
	a.refresh()
}

// clearWrapThisFile drops the active file's override.
func (a *App) clearWrapThisFile() {
	path := a.activeWrapPath()
	if path == "" || !a.hasWrapOverride(path) {
		a.showToast("info", "Wrap", "This file already follows the global setting.")
		a.refresh()

		return
	}

	a.changeWrap(func() { delete(a.wrapByFile, path) })

	a.showToast("info", "Wrap", baseName(path)+" follows the global setting again.")
	a.refresh()
}

func wrapWord(on bool) string {
	if on {
		return "wraps"
	}

	return "does not wrap"
}

// sortedWrapOverrides lists the overrides in path order for the session file.
func (a *App) sortedWrapOverrides() map[string]bool {
	if len(a.wrapByFile) == 0 {
		return nil
	}

	paths := make([]string, 0, len(a.wrapByFile))
	for path := range a.wrapByFile {
		paths = append(paths, path)
	}

	sort.Strings(paths)

	out := make(map[string]bool, min(len(paths), maxWrapOverrides))
	for _, path := range paths {
		if len(out) == maxWrapOverrides {
			break
		}

		out[path] = a.wrapByFile[path]
	}

	return out
}

// cleanWrapOverrides keeps only usable entries from a saved session: clean
// relative paths, bounded in number.
func cleanWrapOverrides(in map[string]bool) map[string]bool {
	if len(in) == 0 {
		return nil
	}

	paths := make([]string, 0, len(in))
	for path := range in {
		paths = append(paths, path)
	}

	sort.Strings(paths)

	out := map[string]bool{}

	for _, raw := range paths {
		path, ok := cleanSessionPath(raw)
		if !ok {
			continue
		}

		out[path] = in[raw]

		if len(out) == maxWrapOverrides {
			break
		}
	}

	if len(out) == 0 {
		return nil
	}

	return out
}
