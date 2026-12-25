# Details drawer, sessions and activity

Status bar, persisted sessions, file watcher, blame and the Activity center.

- Details drawer with outline, status bar, persisted sessions, soft wrap (`Z`), desktop file watcher, and inline blame after source text on its final visual row. A run of lines from one commit prints the hash and the inline text once, at the top of the run or of the view; every line's gutter keeps the hover title and, for committed lines, opens the commit. The Activity center keeps recent notifications and shows progress/cancel controls for indexing, workspace search, and replace. A damaged session file is kept beside the original as `<name>.corrupt` and the app starts fresh; a session saved by a newer own-code is left untouched.

[Back to the features](../features.md)
