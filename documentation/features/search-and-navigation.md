# Search and navigation

Quick open, in-file and diff find, workspace search and replace, and code navigation.

- **Quick open and file switching.** `Ctrl+P` searches filenames across the workspace (paste an absolute path to open a file outside the workspace). `Ctrl+Tab` opens the recent-file switcher (`Ctrl+Shift+Tab` reverses). `Alt+Left` and `Alt+Right` step back and forward through visited locations.
- **In-file find and replace.** `Ctrl+F` searches the active file or the Source Control diff view (`Enter` next, `Shift+Enter` previous). `Ctrl+H` opens find and replace in files (`Enter` replaces next, `Ctrl+Enter` replaces all as one undo step). Both share toggles for match case (`Alt+C`), Go RE2 regular expressions with `$1`/`$name` backreferences (`Alt+R`), whole word (`Alt+W`), and find in selection (`Alt+L`, single or multi-cursor).
- **Workspace search and replace.** `Ctrl+Shift+F` searches file contents across the workspace; `Ctrl+Shift+H` replaces across files with per-file checkboxes (`Space` toggles a file, `Ctrl+Enter` confirms), an explicit Undo replace backed by a **16 MiB** undo journal, and encoding/EOL preservation. Both cover files up to **4 MiB**, **100,000 lines**, and **32 KiB** per line. In multi-root workspaces, use the folder filter button to scope results to `All folders` or one root.
- **Symbol and definition navigation.** Jump to a line (`Ctrl+G`), symbol in the active file (`Ctrl+Shift+O`), workspace symbol (`Ctrl+T`, with folder filtering in multi-root workspaces), definition (`Ctrl+D` or `Ctrl+Click`), or references (`Shift+F12`).

[Back to the features](../features.md)
