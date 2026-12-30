# Phase 1 — Crash recovery

[Master checklist](00-master-checklist.md) · Critical priority · v0.0.5

Start here. Establish a stable root and file identity that phases 2, 3 and 5 can reuse.

Reopen a workspace after a killed process and recover every completed snapshot as unsaved work. Opening the workspace must leave the user's files byte-for-byte untouched.

## A. Map every way an edit can leave memory

- [x] 1.01 Trace live typing, paste, composition, multi-cursor edits, undo, replace-all, format and encoding changes through `text_edit.go`, `edit_ops.go`, `encoding.go` and `dirty.go`. Record which paths update the live buffer before the folded document. **Evidence** Typing, paste, undo, multi-cursor operations and formatting update the live buffer first. Source replacement updates the folded document. Both now reach setDirty, including find.go and opencode_inline.go. See TestRecoverySourceReplaceAndFormat and TestRecoveryScheduledWrite.
- [x] 1.02 Capture the live edit.Text() when its path matches. For inactive tabs use docRawEditText so tabs survive display expansion. Preserve empty text, trailing newline state, encoding, EOL and selection separately. **Evidence** TestRecoveryKill restores a folded selection, tabs, Unicode and an empty live buffer. TestRecoverySourceReplaceAndFormat checks UTF-16 and CRLF. Final newlines follow the existing edit.Buffer normalization.
- [x] 1.03 Audit direct dirty-map deletion in `open_file.go`, `watch.go`, `explorer_ops.go` and `unsaved.go`. Distinguish explicit discard from a rescan losing an entry. An absent file must never imply user consent to discard. **Evidence** TestRecoveryRescanAndReload retains a deleted dirty file through rescan and removes it only on discard. Close and explorer cleanup use setDirty.
- [x] 1.04 Identify sample, merge staging, remote, absolute external and newly created files. Specify recovery for each. Keep merge staging outside ordinary save paths and offer a detached copy when the original target cannot be verified. **Evidence** See documentation/limits.md. TestRecoverySymlinkSubstitution exercises detached copies and TestRecoveryDisabled checks opt-out. Remote routing still needs a live host check.

## B. Snapshot and commit

- [x] 1.05 Allocate a private store beside the workspace session, independent of session JSON. Key by canonical root, host, relative path and writer identity. Never derive a write target from arbitrary snapshot text. **Evidence** TestRecoveryLiveWritersAndRedundantSave checks independent locks. enableRecovery scopes random slots to the resolved workspace session and records the root in the header.
- [x] 1.06 Record schema version, generation, capture time, original disk digest and existence, content digest, text and metadata. Record an unknown baseline explicitly when disk reads fail. **Evidence** draftHeader and readDraft preserve provenance, including unknown baselines, and verify a digest over metadata and raw text. TestRecoveryDamagedSiblingAndDeletedFile isolates a corrupt sibling.
- [x] 1.07 Capture an immutable revision on the app loop. Coalesce writes per file on a bounded worker. Start with a 500 ms delay and a 2 s maximum wait during continuous input. Measure the actual recovery window on slow storage. **Evidence** TestRecoveryScheduledWrite measured 606 ms from paste to synced snapshot with a 100 ms injected delay. TestRecoveryDebounceAndDurability checks scheduling and subsequent edits while a write is blocked.
- [~] 1.08 Publish complete revisions atomically. For file storage use private temporary files in the same directory, sync, close, replace and sync directory metadata where supported. Inject failures at each boundary and retain the last good revision. **Evidence** TestRecoveryInterruptedPublication injects header, body, sync and close failures. Rename and directory-sync failures still need separate injection.
- [x] 1.09 Serialize publication with cleanup. A completed save of revision 8 must never erase revision 9. A delayed write of revision 7 must never revive discarded work. Isolate two live windows editing the same path. **Evidence** TestRecoveryRetireWhilePublishing, TestRecoveryLiveWritersAndRedundantSave and TestRecoveryDebounceAndDurability verify late writes, window isolation and overlapping generations.
- [x] 1.10 Flush pending work before switchProject replaces the workspace and before orderly shutdown where edits remain. Stop workers without blocking indefinitely. Report unavailable storage and retry without a toast per keystroke. **Evidence** TestRecoverySwitchAndStorageRetry blocks a failed switch and verifies retry. stopRecovery shares the bounded flush with Close.

## C. Recover and reconcile

- [x] 1.11 Integrate with EnableSession, including first run, corrupt session and project switching. Restore tabs absent from session JSON. Deduplicate by full file identity across editor groups. **Evidence** TestRecoveryKill, TestRecoveryDamagedSiblingAndDeletedFile and TestRecoverySwitchAndStorageRetry exercise startup, damaged layout and project switching. restoreDraft checks groupPaths before appending.
- [x] 1.12 Validate versions, lengths, hashes and paths before decoding. Isolate damaged records, preserve newer formats and recover healthy siblings. Never follow a substituted symlink outside the approved root. **Evidence** TestRecoverySymlinkSubstitution and TestRecoveryDamagedSiblingAndDeletedFile check isolation. readDraft checks version, root, lengths and digest. Recovered local writes use os.Root.
- [x] 1.13 Compare raw disk bytes with the original baseline and the correctly encoded draft. If disk already contains the saved result, retire the redundant draft. If unchanged from baseline, restore the dirty buffer. **Evidence** TestRecoveryPublicationBoundaries checks a disk save before cleanup. TestRecoverySourceReplaceAndFormat checks encoded text and TestRecoveryKill checks external edits.
- [~] 1.14 For changed, deleted or unreachable targets retain both versions and offer Compare, Recover as Copy and Discard. Preserve the old baseline for `external_change.go`. Block silent writes in both autosave modes until resolved. **Evidence** TestRecoveryKill and TestRecoveryDamagedSiblingAndDeletedFile exercise Compare, Copy and both autosave modes. A disconnected remote is handled as a private copy and still needs end-to-end host validation.
- [x] 1.15 Show recovered file count and paths, allow review by keyboard, restore bounded caret positions and keep dirty markers visible. Closing the notice leaves the draft intact. **Evidence** TestRecoveryKill exercises C and Escape, checks the restored selection and keeps the draft. Reviewed the notice, dirty dots and comparison in the headless captures.
- [x] 1.16 Clear only after confirmed save, explicit discard or verified return to the original state. Exercise failed saves, rename, reload, close-many, second crash during recovery and a newer edit during save. **Evidence** TestRecoveryLongPathAndFailedSave, TestRecoverySecondInterruptionAndRename, TestRecoveryRescanAndReload and TestUnsavedCloseMany pass. Disk saves are synchronous on the app loop. TestRecoveryDebounceAndDurability interleaves edits with the background snapshot writer.

## Worked interruption test

Open `a.go` and `b.go`. Paste a tab and Unicode into `a.go`, switch tabs and delete all text in `b.go`. Wait for an acknowledgement from the storage worker, then kill the child process without Close. Change `a.go` externally. Restart with the same isolated config directory and autosave enabled.

- [x] 1.17 Assert that `a.go` offers comparison, `b.go` is empty and dirty, and neither disk file changes after both autosave triggers. Save `b.go` and discard `a.go`. A third launch must offer neither. **Evidence** TestRecoveryKill kills a helper after its write acknowledgements, verifies unchanged disk content, then saves and discards before a clean third launch.
- [~] 1.18 Repeat with a crash before publication, after replacement and between successful file save and cleanup. Assert that only complete revisions appear. Record maximum observed lost edit interval. **Evidence** TestRecoveryPublicationBoundaries passes before publication, after replacement and after save. The scheduled-write measurement covers one delayed write. Maximum lost edit time under sustained I/O contention remains unmeasured.
- [x] 1.19 Inspect the recovery notice and comparison screenshot, including a long path and keyboard-only dismissal. Document plaintext storage, exclusions, cleanup, privacy controls and recovery limits in `documentation/limits.md`. **Evidence** Reviewed recovery.png, recovery-long.png and recovery-compare.png from Xvfb. The long path preserves the filename suffix. TestRecoveryKill verifies keyboard dismissal. See documentation/limits.md for storage and opt-out.

## Focused proof

Run each batch separately. The helper uses an isolated config home and a readiness pipe. The verified runs also used a temporary process watchdog with a 2,800 MiB job RSS threshold and a 2,500 MiB minimum for available system memory. GOMEMLIMIT is a soft limit.

```sh
export GOMAXPROCS=2 GOMEMLIMIT=1100MiB GOGC=45
OWNFRAME_CODE_VIEW_SCREENSHOT=1 xvfb-run -a go test -p 1 -parallel 1 -count=1 -timeout 90s ./internal/app -run '^TestRecovery' -v
xvfb-run -a go test -p 1 -parallel 1 -count=1 -timeout 90s ./internal/agentstore ./internal/app -run 'Profile|Session|ExternalChange|ExternalCompare|AutoSave|Unsaved|SwitchProject|SettingsThemesAndSelection|Encoding|EOL|^TestReplaceOneLiteral|^TestExplorerDirtyDot' -v
```

---

[Master checklist](00-master-checklist.md) · [Next phase](02-local-file-history.md)
