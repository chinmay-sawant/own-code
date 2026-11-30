package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

const maxVSCodeKeybindingsBytes = 1 << 20

type vscodeKeybinding struct {
	Key     string `json:"key"`
	Command string `json:"command"`
	When    string `json:"when"`
}

type keymapImportReport struct {
	Imported  int
	Skipped   int
	Conflicts int
}

var vscodeKeymapActions = map[string]string{
	"workbench.action.zoomIn":                                     "zoom-in",
	"workbench.action.zoomOut":                                    "zoom-out",
	"workbench.action.zoomReset":                                  "zoom-reset",
	"workbench.action.quickOpen":                                  "quick-open",
	"workbench.action.quickOpenPreviousRecentlyUsedEditorInGroup": "previous-file",
	"workbench.action.openPreviousRecentlyUsedEditor":             "previous-file",
	"workbench.action.files.save":                                 "save-file",
	"workbench.action.files.revert":                               "reload-file",
	"workbench.action.terminal.toggleTerminal":                    "toggle-terminal",
	"workbench.action.togglePanel":                                "toggle-terminal",
	"workbench.action.splitEditor":                                "toggle-split",
	"workbench.action.focusFirstEditorGroup":                      "focus-left",
	"workbench.action.focusSecondEditorGroup":                     "focus-right",
	"workbench.action.focusNextGroup":                             "cycle-pane",
	"editor.action.find":                                          "find-in-file",
	"editor.action.startFindReplaceAction":                        "replace-in-file",
	"workbench.action.findInFiles":                                "workspace-search",
	"workbench.action.replaceInFiles":                             "workspace-replace",
	"editor.action.goToDefinition":                                "goto-definition",
	"editor.action.revealDefinition":                              "goto-definition",
	"workbench.action.navigateBack":                               "history-back",
	"workbench.action.navigateForward":                            "history-forward",
	"workbench.action.closeActiveEditor":                          "close-tab",
	"editor.action.moveLinesUpAction":                             actionMoveLineUp,
	"editor.action.moveLinesDownAction":                           actionMoveLineDown,
	"editor.action.copyLinesDownAction":                           actionDuplicateLn,
	"editor.action.deleteLines":                                   actionDeleteLine,
	"editor.action.joinLines":                                     actionJoinLines,
	"workbench.view.explorer":                                     "mode-explorer",
	"workbench.view.scm":                                          "mode-changes",
	"editor.action.toggleWordWrap":                                "toggle-wrap",
	"editor.action.toggleStickyScroll":                            "toggle-sticky",
	"editor.action.diffReview.next":                               "hunk-next",
	"editor.action.diffReview.prev":                               "hunk-prev",
	"editor.action.toggleRenderWhitespace":                        actionToggleWhitespace,
	"editor.action.toggleLineNumbers":                             actionToggleLineNumbers,
}

// importVSCodeKeymapFile reads and applies supported VS Code user bindings.
// Existing own-code bindings for actions absent from the imported file remain.
func (a *App) importVSCodeKeymapFile(path string) (keymapImportReport, error) {
	data, err := readVSCodeKeybindings(path)
	if err != nil {
		return keymapImportReport{}, err
	}

	bindings, skipped, err := parseVSCodeKeybindings(data)
	if err != nil {
		return keymapImportReport{}, err
	}

	report := keymapImportReport{Skipped: skipped}
	if len(bindings) == 0 {
		return report, nil
	}

	base := cloneKeymap(a.keymapDiffs())
	proposed := cloneKeymap(base)
	actions := sortedBindingActions(bindings)
	for _, action := range actions {
		setImportedChord(proposed, action, bindings[action])
	}

	blocked := make(map[string]bool)
	for _, action := range actions {
		for _, other := range resolveChord(proposed, bindings[action]) {
			if other == action {
				continue
			}
			blocked[action] = true
			if _, imported := bindings[other]; imported {
				blocked[other] = true
			}
		}
	}

	final := cloneKeymap(base)
	for _, action := range actions {
		if blocked[action] {
			report.Conflicts++
			continue
		}
		setImportedChord(final, action, bindings[action])
		report.Imported++
	}
	report.Skipped += report.Conflicts
	if report.Imported == 0 {
		return report, nil
	}
	if len(final) == 0 {
		final = nil
	}

	a.settings.Keymap = final
	a.persistSettings()

	return report, nil
}

func readVSCodeKeybindings(path string) ([]byte, error) {
	file, err := os.Open(path) //nolint:gosec // path comes from the user's file picker
	if err != nil {
		return nil, fmt.Errorf("open keybindings file: %w", err)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxVSCodeKeybindingsBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read keybindings file: %w", err)
	}
	if len(data) > maxVSCodeKeybindingsBytes {
		return nil, fmt.Errorf("keybindings file exceeds %d bytes", maxVSCodeKeybindingsBytes)
	}

	return data, nil
}

func parseVSCodeKeybindings(data []byte) (map[string]string, int, error) {
	bindings := make(map[string]string)
	if len(data) > maxVSCodeKeybindingsBytes {
		return bindings, 0, fmt.Errorf("keybindings file exceeds %d bytes", maxVSCodeKeybindingsBytes)
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})

	clean, err := stripJSONC(data)
	if err != nil {
		return bindings, 0, err
	}

	var entries []vscodeKeybinding
	if err := json.Unmarshal(clean, &entries); err != nil {
		return bindings, 0, fmt.Errorf("decode keybindings JSON: %w", err)
	}
	if entries == nil {
		return bindings, 0, errors.New("keybindings file must contain a JSON array")
	}

	skipped := 0
	for _, entry := range entries {
		action, ok := vscodeKeymapActions[entry.Command]
		if !ok || strings.TrimSpace(entry.When) != "" {
			skipped++
			continue
		}

		chord, ok := normalizeVSCodeChord(entry.Key)
		if !ok || isReservedChord(chord) || isTerminalRiskyChord(chord) {
			skipped++
			continue
		}
		bindings[action] = chord
	}

	return bindings, skipped, nil
}

func normalizeVSCodeChord(raw string) (string, bool) {
	key := strings.TrimSpace(raw)
	if key == "" || strings.ContainsAny(key, " \t\r\n") {
		return "", false
	}

	return normalizeChord(key)
}

// stripJSONC removes line and block comments and trailing commas without
// interpreting comment markers or commas inside quoted strings.
func stripJSONC(data []byte) ([]byte, error) {
	clean := make([]byte, 0, len(data))
	inString := false
	escaped := false
	for i := 0; i < len(data); {
		c := data[i]
		if inString {
			clean = append(clean, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			i++
			continue
		}

		if c == '"' {
			inString = true
			clean = append(clean, c)
			i++
			continue
		}
		if c != '/' || i+1 >= len(data) {
			clean = append(clean, c)
			i++
			continue
		}

		switch data[i+1] {
		case '/':
			for i < len(data) && data[i] != '\n' {
				clean = append(clean, ' ')
				i++
			}
		case '*':
			clean = append(clean, ' ', ' ')
			i += 2
			closed := false
			for i < len(data) {
				if data[i] == '*' && i+1 < len(data) && data[i+1] == '/' {
					clean = append(clean, ' ', ' ')
					i += 2
					closed = true
					break
				}
				if data[i] == '\n' {
					clean = append(clean, '\n')
				} else {
					clean = append(clean, ' ')
				}
				i++
			}
			if !closed {
				return nil, errors.New("keybindings JSON has an unterminated block comment")
			}
		default:
			clean = append(clean, c)
			i++
		}
	}

	return stripTrailingJSONCommas(clean), nil
}

func stripTrailingJSONCommas(data []byte) []byte {
	clean := make([]byte, 0, len(data))
	inString := false
	escaped := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			clean = append(clean, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			clean = append(clean, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(data) && (data[j] == ' ' || data[j] == '\t' || data[j] == '\r' || data[j] == '\n') {
				j++
			}
			if j < len(data) && (data[j] == ']' || data[j] == '}') {
				continue
			}
		}
		clean = append(clean, c)
	}

	return clean
}

func cloneKeymap(source map[string]string) map[string]string {
	copy := make(map[string]string, len(source))
	for action, chord := range source {
		copy[action] = chord
	}
	return copy
}

func sortedBindingActions(bindings map[string]string) []string {
	actions := make([]string, 0, len(bindings))
	for action := range bindings {
		actions = append(actions, action)
	}
	sort.Strings(actions)

	return actions
}

func setImportedChord(keymap map[string]string, action, chord string) {
	if defaultChord, ok := defaultChordFor(action); ok {
		if normalized, valid := normalizeChord(defaultChord); valid && normalized == chord {
			delete(keymap, action)
			return
		}
	}
	keymap[action] = chord
}
