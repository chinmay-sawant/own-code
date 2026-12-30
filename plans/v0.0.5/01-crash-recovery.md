# Phase 1 — Crash recovery

[Master checklist](00-master-checklist.md) · Critical priority · v0.0.5

Start here. Establish a stable root and file identity that phases 2, 3 and 5 can reuse.

Reopen a workspace after a killed process and recover every completed snapshot as unsaved work. Opening the workspace must leave the user's files byte-for-byte untouched.

## A. Map every way an edit can leave memory

- [ ] 1.01 Trace live typing, paste, composition, multi-cursor edits, undo, replace-all, format and encoding changes through `text_edit.go`, `edit_ops.go`, `encoding.go` and `dirty.go`. Record which paths update the live buffer before the folded document.
- [ ] 1.02 Capture the live edit.Text() when its path matches. For inactive tabs use docRawEditText so tabs survive display expansion. Preserve empty text, trailing newline state, encoding, EOL and selection separately.
- [ ] 1.03 Audit direct dirty-map deletion in `open_file.go`, `watch.go`, `explorer_ops.go` and `unsaved.go`. Distinguish explicit discard from a rescan losing an entry. An absent file must never imply user consent to discard.
- [ ] 1.04 Identify sample, merge staging, remote, absolute external and newly created files. Specify recovery for each. Keep merge staging outside ordinary save paths and offer a detached copy when the original target cannot be verified.

## B. Snapshot and commit

- [ ] 1.05 Allocate a private store beside the workspace session, independent of session JSON. Key by canonical root, host, relative path and writer identity. Never derive a write target from arbitrary snapshot text.
- [ ] 1.06 Record schema version, generation, capture time, original disk digest and existence, content digest, text and metadata. Record an unknown baseline explicitly when disk reads fail.
- [ ] 1.07 Capture an immutable revision on the app loop. Coalesce writes per file on a bounded worker. Start with a 500 ms delay and a 2 s maximum wait during continuous input. Measure the actual recovery window on slow storage.
- [ ] 1.08 Publish complete revisions atomically. For file storage use private temporary files in the same directory, sync, close, replace and sync directory metadata where supported. Inject failures at each boundary and retain the last good revision.
- [ ] 1.09 Serialize publication with cleanup. A completed save of revision 8 must never erase revision 9. A delayed write of revision 7 must never revive discarded work. Isolate two live windows editing the same path.
- [ ] 1.10 Flush pending work before switchProject replaces the workspace and before orderly shutdown where edits remain. Stop workers without blocking indefinitely. Report unavailable storage and retry without a toast per keystroke.

## C. Recover and reconcile

- [ ] 1.11 Integrate with EnableSession, including first run, corrupt session and project switching. Restore tabs absent from session JSON. Deduplicate by full file identity across editor groups.
- [ ] 1.12 Validate versions, lengths, hashes and paths before decoding. Isolate damaged records, preserve newer formats and recover healthy siblings. Never follow a substituted symlink outside the approved root.
- [ ] 1.13 Compare raw disk bytes with the original baseline and the correctly encoded draft. If disk already contains the saved result, retire the redundant draft. If unchanged from baseline, restore the dirty buffer.
- [ ] 1.14 For changed, deleted or unreachable targets retain both versions and offer Compare, Recover as Copy and Discard. Preserve the old baseline for `external_change.go`. Block silent writes in both autosave modes until resolved.
- [ ] 1.15 Show recovered file count and paths, allow review by keyboard, restore bounded caret positions and keep dirty markers visible. Closing the notice leaves the draft intact.
- [ ] 1.16 Clear only after confirmed save, explicit discard or verified return to the original state. Exercise failed saves, rename, reload, close-many, second crash during recovery and a newer edit during save.

## Worked interruption test

Open `a.go` and `b.go`. Paste a tab and Unicode into `a.go`, switch tabs and delete all text in `b.go`. Wait for an acknowledgement from the storage worker, then kill the child process without Close. Change `a.go` externally. Restart with the same isolated config directory and autosave enabled.

- [ ] 1.17 Assert that `a.go` offers comparison, `b.go` is empty and dirty, and neither disk file changes after both autosave triggers. Save `b.go` and discard `a.go`. A third launch must offer neither.
- [ ] 1.18 Repeat with a crash before publication, after replacement and between successful file save and cleanup. Assert that only complete revisions appear. Record maximum observed lost edit interval.
- [ ] 1.19 Inspect the recovery notice and comparison screenshot, including a long path and keyboard-only dismissal. Document plaintext storage, exclusions, cleanup, privacy controls and recovery limits in `documentation/limits.md`.

## Focused proof

Proposed tests should use a helper subprocess with isolated HOME and platform config directories, readiness pipes and deterministic worker barriers. Avoid sleeps as proof of durability.

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/app -run 'Recovery|Session|ExternalChange|AutoSave|Unsaved'
```

---

[Master checklist](00-master-checklist.md) · [Next phase](02-local-file-history.md)
