package app

import (
	"slices"
	"strings"
)

// keymapGroups orders the headings of Settings → Keyboard and Help. Every
// catalog action is listed in one group (see TestKeymapGroupsCoverCatalog).
var keymapGroups = []struct {
	name    string
	actions []string
}{
	{"View", []string{"zoom-in", "zoom-out", "zoom-reset", "toggle-terminal", "toggle-split", actionSwapEditors,
		actionToggleLineNumbers, actionToggleWhitespace, "focus-left", "focus-right", "cycle-pane", "toggle-preview",
		"toggle-preview-key", "toggle-details", "toggle-wrap", "toggle-blame", "toggle-sticky", actionAgentChat}},
	{"Files", []string{"new-window", "select-project", "quick-open", "previous-file", "save-file", "reload-file", "close-tab", "mode-explorer",
		"focus-filter", "select-all-files", "copy-path", "cut-path", "paste-explorer"}},
	{"Search and navigation", []string{"find-in-file", "replace-in-file", "workspace-search", "workspace-replace",
		"goto-definition", "history-back", "history-forward"}},
	{"Editing", []string{"toggle-edit", "line-card", actionMoveLineUp, actionMoveLineDown, actionDuplicateLn,
		actionDeleteLine, actionJoinLines}},
	{"Source control", []string{"mode-changes", "hunk-next", "hunk-prev", "stage-hunk"}},
	{"Developer tools", []string{"devtools", "devtools-alt"}},
}

// groupKeymapRows sorts the rows under their headings and splits each chord
// into its keys.
func groupKeymapRows(rows []keymapRow) []keymapRow {
	out := make([]keymapRow, 0, len(rows))

	for _, g := range keymapGroups {
		head := g.name

		for _, action := range g.actions {
			i := slices.IndexFunc(rows, func(r keymapRow) bool { return r.Action == action })
			if i < 0 {
				continue
			}

			row := rows[i]
			row.Head, head = head, ""
			row.Keys = chordKeys(row.Chord)
			out = append(out, row)
		}
	}

	return out
}

// chordKeys splits "Ctrl+Shift+F" into its keys; a trailing "+" is the plus
// key itself.
func chordKeys(chord string) []string {
	if rest, ok := strings.CutSuffix(chord, "++"); ok {
		return append(strings.Split(rest, "+"), "+")
	}

	return strings.Split(chord, "+")
}
