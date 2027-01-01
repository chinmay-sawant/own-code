# Context menus, gutter actions and running tests

What a right-click offers, the line-number margin, and running tests in languages other than Go.

## Editor menu

The menu acts on the position you clicked, not on where the caret is.

- **A test.** Run it, its file or folder. Go also offers Debug Test, Run Test with Coverage and Run Package Tests.
- **A symbol.** Go to Definition, and with a language server Peek Definition, Find All References, Show Call Hierarchy or Find Implementations, and Rename. **Go To More** has the type definition.
- **An import.** Go to Import and Organize Imports.
- **A selection.** Cut, Copy and Paste come first, then Format Selection, Refactor and Search Workspace.
- **A diagnostic.** Quick Fix and Show Problem.
- **Empty space.** Format Document, Organize Imports and the file's tests.

**Git**, **OpenCode** and **More** hold staging and history, agent actions, and undo, paths and the terminal. Rows that need a language server are hidden without one. The menu covers the left (editable) pane and the right split pane; editing rows apply to the left one only.

## Line numbers and markers

- Right-click a line number for Toggle Breakpoint, Copy Line, Git Blame and **Line History…**. Test lines add Run Test (Debug Test for Go), and changed lines add Stage Line and Revert Change (save the file first).
- **▶** beside a test opens Run, plus Debug for Go.
- A lightbulb marks a line with a diagnostic and opens its quick fixes (left pane).
- **Line History** lists up to 30 commits that changed the line (`git log -L`).

## Explorer

Files and folders add **Copy Relative Path**, **Open in Integrated Terminal**, and **Run Tests in File** or **Folder**.

## Tests outside Go

| Language | Runner |
|---|---|
| Python | pytest or unittest, using `.venv` when present |
| JavaScript, TypeScript | vitest, jest, mocha or `node --test`, chosen from `package.json` |
| Rust | `cargo test` |

Each run opens its own terminal with the command as an argument list, without a shell. Save the file first.

Limits: tests are found by line patterns, not by parsing; running Rust `test_a` also runs `test_ab`; `node --test` is not offered for a single TypeScript or JSX file. Debug and coverage are Go only. The [Test explorer](test-explorer.md) is also Go only.

[Back to the features](../features.md)
