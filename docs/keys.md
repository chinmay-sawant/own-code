# Keys

Default keyboard shortcuts. Every one except the fixed ones is rebindable in Settings, Keyboard.

| Key | Action |
|---|---|
| **`Ctrl+P`** | Quick open |
| **`Ctrl+G`** | Go to line (`:<line>[:<col>]`) |
| **`Ctrl+Shift+O`** | Go to symbol in the active file |
| **`Ctrl+M`** | Jump to the matching bracket (`Ctrl+Shift+M` selects to it) |
| **`Ctrl+/`** | Toggle line comment while editing |
| **`Ctrl+Shift+Up` `Ctrl+Shift+Down`** | Move the line or selected lines up or down while editing |
| **`Ctrl+Shift+D`** | Duplicate the line or selected lines |
| **`Ctrl+Shift+[` `Ctrl+Shift+]`** | Fold or unfold the indent region at the caret while editing (also palette: Fold: Fold All / Unfold All; gutter chevrons toggle with a click) |
| **`Ctrl+Shift+K`** | Delete the line or selected lines |
| **`Ctrl+J`** | Join the line with the next (or the selected lines) |
| **`Tab` `Shift+Tab`** | Indent or outdent while editing |
| **`Ctrl+Left` `Ctrl+Right`** | Move the caret by word while editing (add `Shift` to select) |
| **`Ctrl+Backspace` `Ctrl+Delete`** | Delete the word before or after the caret |
| **`Ctrl+F`** | Find in the active file |
| **`Ctrl+H`** | Find and replace in the active file (`Enter` replaces next, `Ctrl+Enter` replaces all) |
| **`Ctrl+Shift+F`** | Search workspace contents |
| **`Ctrl+Shift+H`** | Search and replace across the workspace (per-file checkboxes, `Ctrl+Enter` confirms) |
| **`Alt+C` / `Alt+R` / `Alt+W`** | Match case, regular expression, whole word in the find or search bar |
| *Pointer rests ~400 ms on an identifier* | Hover card from the language server (`Esc`, scrolling, or moving away closes it; not rebindable) |
| **`Ctrl+E`** | Edit the active file |
| **`Ctrl+S`** | Save while editing |
| **`Ctrl+A`** | Select all in the edit buffer |
| **`Ctrl+C`** | Copy the edit selection |
| **`Ctrl+V`** | Paste a staged copy or clipboard file into the explorer folder |
| **`Ctrl+\`** | Split or close the second editor |
| **`Ctrl+Shift+\`** | Swap the left and right editors of a split |
| **`Ctrl+Shift+N`** | Show or hide line numbers |
| **`Ctrl+Shift+B`** | Show or hide whitespace dots |
| **`Ctrl+1` `Ctrl+2`** | Focus the left or right editor |
| **`F6`** | Cycle the focused editor pane while split |
| **`Ctrl+Tab`** | Open the recent-file switcher; repeat to cycle and release Ctrl to switch |
| **`M` or `Ctrl+Shift+V`** | Markdown preview |
| **`Z`** | Toggle soft wrap in files and diffs |
| **`Enter` `Space`** | Activate the focused control |
| **`1`** | Explorer |
| **`2`** | Source control |
| **`3`** | Details |
| **`F`** | Focus the sidebar file filter |
| **`Up` `Down`** | Scroll a row group |
| **`Page Up` `Page Down`** | Scroll a page |
| **`Home` `End`** | First or last row |
| **`R`** | Reload the open file, or refresh the diff |
| **`W`** | Close the focused pane's active tab, or the Working tree tab in Source Control |
| **`S` `U`** | Split or unified diff |
| **`N` `P`** | Next or previous hunk |
| **`Esc`** | Close Details, the toast, search, or the edit buffer |

`F12` and `Ctrl+Shift+I` belong to the window and toggle the developer dock. `Tab` moves through id bearing controls. While the palette, content search, or branch picker is open, background controls get `tabindex="-1"`, so Tab stays inside the overlay.
