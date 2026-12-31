# Keys

Default keyboard shortcuts. Actions in Settings → Keyboard are rebindable (and support importing VS Code `keybindings.json`); fixed window, editor-input, and overlay chords cannot be rebound.

| Key | Action |
|---|---|
| **`Ctrl+P`** | Quick open (`>` opens commands, `:<line>[:<col>]` jumps to line) |
| **`Ctrl+G`** | Go to line (`:<line>[:<col>]`) |
| **`Ctrl+Shift+O`** | Go to symbol in the active file |
| **`Ctrl+T`** | Go to symbol in the workspace (LSP or local symbol index) |
| **`Ctrl+D`** | Go to definition at the caret or pointer (`Ctrl+Click` also jumps) |
| **`Ctrl+Space`** | Trigger language-server completion while editing |
| **`Ctrl+.`** | List language-server code actions (quick fixes) while editing |
| **`F2`** | Rename symbol via language server while editing, or rename the focused item in Explorer |
| **`Shift+F12`** | Find references via language server |
| **`F7` / `Shift+F7`** | Next or previous missed block, when a [coverage](features/coverage.md) report is loaded |
| **`Ctrl+M`** | Jump to the matching bracket (`Ctrl+Shift+M` selects to it) |
| **`Ctrl+/`** | Toggle line comment (works in or out of edit mode) |
| **`Ctrl+Shift+Up` `Ctrl+Shift+Down`** | Move the line or selected lines up or down while editing |
| **`Ctrl+Shift+D`** | Duplicate the line or selected lines while editing |
| **`Ctrl+Shift+[` `Ctrl+Shift+]`** | Fold or unfold the indent region at the caret while editing (also palette: Fold: Fold All / Unfold All; gutter chevrons toggle with a click) |
| **`Ctrl+Shift+K`** | Delete the line or selected lines while editing |
| **`Ctrl+J`** | Join the line with the next (or the selected lines) while editing |
| **`Ctrl+Alt+Up` `Ctrl+Alt+Down`** | Add an edit caret on the line above or below |
| **`Ctrl+Alt+D` `Ctrl+Alt+L`** | Add the next occurrence, or select all occurrences, of the selection or word under the caret |
| *`Alt+Click` / `Alt+Shift+Drag` in edit mode* | Add/toggle a caret at the clicked position, or drag a rectangular column selection |
| **`Tab` `Shift+Tab`** | Indent or outdent while editing (`Tab` also cycles snippet placeholders when active) |
| **`Ctrl+Home` `Ctrl+End`** | Move the caret to the start or end of the file while editing (add `Shift` to select); scroll to the top or bottom otherwise |
| **`Ctrl+Left` `Ctrl+Right`** | Move the caret by word while editing (add `Shift` to select) |
| **`Ctrl+Backspace` `Ctrl+Delete`** | Delete the word before or after the caret |
| **`Ctrl+F`** | Find in the active file, or in the diff shown in Source Control (`Enter` next, `Shift+Enter` previous) |
| **`Ctrl+H`** | Find and replace in the active file, not in a diff (`Enter` replaces next, `Ctrl+Enter` replaces all) |
| **`Ctrl+Shift+F`** | Search workspace contents |
| **`Ctrl+Shift+H`** | Search and replace across the workspace (per-file checkboxes, `Space` toggles file, `Ctrl+Enter` confirms) |
| **`Alt+C` / `Alt+R` / `Alt+W` / `Alt+L`** | Match case, regular expression, whole word, or find in selection (`Alt+L` in the file find bar) |
| *Pointer rests ~400 ms on an identifier* | Hover card from the language server (`Esc`, scrolling, or moving away closes it; not rebindable) |
| **`Ctrl+E`** | Toggle edit mode for the active file |
| **`Ctrl+S`** | Save the active file (in edit mode, token view, or Merge view) |
| **`Ctrl+Z` `Ctrl+Y`** | Undo or redo while editing, or undo/redo a reverted hunk when not editing |
| **`Ctrl+A`** | Select all in the edit buffer, or select all files in Source Control |
| **`Ctrl+C` `Ctrl+X`** | Copy or cut the edit selection while editing, or copy/cut the focused Explorer path/file (`Ctrl+Shift+C` copies in the focused terminal; `Ctrl+C` interrupts the shell) |
| **`Ctrl+V`** | Paste into the edit buffer, or paste a staged copy or clipboard file into the Explorer folder |
| **`Ctrl+\`** | Split or close the second editor |
| **`Ctrl+Shift+\`** | Swap the left and right editors of a split |
| **`Ctrl+Shift+N`** | Show or hide line numbers |
| **`Ctrl+Shift+B`** | Show or hide whitespace dots |
| **`Ctrl+1` `Ctrl+2`** | Focus the left or right editor (works even when the terminal has focus) |
| **`F6`** | Cycle the focused editor pane while split |
| **`F5` / `Shift+F5`** | Start or continue debugging (`Shift+F5` stops the active debug session) |
| **`F9` / `F10` / `F11` / `Shift+F11`** | Toggle line breakpoint (`F9`), step over (`F10`), step into (`F11`), or step out (`Shift+F11`) |
| **`Ctrl+Tab`** | Open the recent-file switcher; repeat to cycle (`Ctrl+Shift+Tab` reverses) and release `Ctrl` to switch |
| **`Ctrl+K`** | Pin or unpin the focused tab |
| **`Ctrl+Shift+T`** | Reopen the last closed tab |
| **`Alt+Left` `Alt+Right`** | Navigate back or forward in file history |
| **`Ctrl+I`** | Open the inline diff/blame line card at the current source line, with **Parent** and **Sub** model pills, one-click **Explain**, and **Add to chat**. Typing a question starts a new chat about those lines |
| **`Ctrl+Shift+L`** | Open or close the AI agent chat panel |
| **`` Ctrl+` ``** | Toggle the integrated terminal panel (works even when the terminal has focus) |
| **`Ctrl+=` `Ctrl+-` `Ctrl+0`** | Zoom in, zoom out, or reset layout zoom |
| **`M` or `Ctrl+Shift+V`** | Markdown preview |
| **`Z`** | Toggle soft wrap in files and diffs |
| **`B`** | Toggle inline git blame annotations |
| **`T`** | Toggle sticky scroll headers |
| **`Enter` `Space`** | Activate the focused control (in Explorer: `Space` toggles folder or previews file, `Enter` pins file) |
| **`Delete`** | Delete the focused file or selection in Explorer (opens confirmation) |
| **`1`** | Explorer |
| **`2`** | Source control |
| **`3`** | Details |
| **`F`** | Focus the sidebar file filter |
| **`Up` `Down`** | Scroll a row group (`Left` `Right` scroll horizontally when wrap is off; `Shift+PageUp` `Shift+PageDown` scroll the focused terminal) |
| **`Page Up` `Page Down`** | Scroll a page |
| **`Home` `End`** | First or last row (in edit mode: start or end of line; on focused split divider: reset or cycle presets) |
| **`R`** | Reload the open file, or refresh the diff |
| **`W`** | Close the focused pane's active tab, the Working tree tab in Source Control, or the Merge view |
| **`S` `U`** | Split or unified diff (`Shift+S` stages the hunk at the cursor in Source Control) |
| **`N` `P`** | Next or previous hunk in Source Control, or next/previous conflict in Merge view |
| **`Esc`** | Close Details, Problems, inline line card, the toast, search, menus/overlays, or leave the edit buffer |
| *In Test Explorer (focused row)* | `r` run, `c` run with coverage, `o` jump to first failure or declaration, `→`/`←` expand/collapse, `Space`/`Enter` fold or jump |
| *In crash recovery / external-change dialog* | `C` Compare, `P` Recover as Copy, `R` Discard, `Enter` Keep Mine, `Esc` leave comparison or dismiss |

`F12` and `Ctrl+Shift+I` belong to the window and toggle the developer dock. `Tab` moves through id bearing controls, except while the editor or the terminal has the keys. While the palette, content search, or branch picker is open, background controls get `tabindex="-1"`, so Tab stays inside the overlay.
