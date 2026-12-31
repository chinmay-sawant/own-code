package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

// replaceUndoTooLarge is shown before and after an apply the journal cannot hold.
var replaceUndoTooLarge = fmt.Sprintf("Undo unavailable: the change is over %d MB.", replaceJournalCapBytes>>20)

type replaceFileResult struct {
	Path string
	Size int64
}

type replaceApplyReply struct {
	Token      int
	TaskID     int
	Root       string
	Base       *workspace
	Journal    []appliedFile
	JournalOK  bool
	JournalMsg string
	Skipped    replaceSkipped
	Files      []replaceFileResult
	Applied    int
	Replaced   int
	Cancelled  bool
	// Unavailable lists files left alone because their folder is gone.
	Unavailable []string
}

// replaceApplyWork owns the disk side of a confirmed replace. Each target is
// replaced atomically; cancellation is observed between files, so an in-flight
// write always finishes as one whole file. Completed files are returned in
// the undo journal even when cancellation stops the remaining work.
func replaceApplyWork(ctx context.Context, ws *workspace, files []string, query string, opts searchOpts, replacement string, skipped replaceSkipped, hashes map[string][sha256.Size]byte, progress func(done, total int)) replaceApplyReply {
	reply := replaceApplyReply{Root: ws.Root, Base: ws, Skipped: skipped, JournalOK: true}
	m := compileMatcher(query, opts)
	if !m.valid || m.Err != "" {
		reply.Skipped.ReadErr++
		return reply
	}

	journalBytes := 0
	for index, path := range files {
		if ctx.Err() != nil {
			reply.Cancelled = true
			break
		}
		if ws.composite() && ws.requireRoot(path) != nil {
			reply.Unavailable = append(reply.Unavailable, path)
			continue
		}
		raw, ok := readReplaceable(ws, path, &reply.Skipped)
		if want, previewed := hashes[path]; ok && previewed && sha256.Sum256(raw) != want {
			reply.Skipped.Changed++
			ok = false
		}
		if ok {
			next, count := replaceRawBytes(raw, m, replacement)
			// A replacement must not push a file past the editable range.
			text, _ := searchDecode(next)
			if count > 0 && filelimit.Classify(int64(len(next)), text) != filelimit.Editable {
				reply.Skipped.Large++
			} else if count > 0 {
				target, err := ws.diskPath(path)
				if err == nil {
					change := ws.beforeChange(path)
					err = remote.WriteFileAtomic(target, next, workspaceFileMode)
					if err == nil {
						change.finish("replace", "")
					}
				}
				if err != nil {
					reply.Skipped.ReadErr++
				} else {
					reply.Files = append(reply.Files, replaceFileResult{Path: path, Size: int64(len(next))})
					if !reply.JournalOK || journalBytes+len(raw)+len(next) > replaceJournalCapBytes {
						reply.JournalOK = false
						reply.Journal = nil // a partial journal is never offered
					} else {
						reply.Journal = append(reply.Journal, appliedFile{Path: path, Old: raw, New: next, Count: count, Target: target})
						journalBytes += len(raw) + len(next)
					}
					reply.Applied++
					reply.Replaced += count
				}
			}
		}
		if progress != nil {
			progress(index+1, len(files))
		}
	}
	reply.Cancelled = reply.Cancelled || errors.Is(ctx.Err(), context.Canceled)
	if !reply.JournalOK {
		reply.JournalMsg = replaceUndoTooLarge
	}
	return reply
}

// startReplaceApply moves a reviewed replacement off the UI loop. Cancellation
// takes effect after the current atomic file write and keeps the completed-file
// journal available for Undo.
func (a *App) startReplaceApply(ctx context.Context) error {
	if a.ws.Sample {
		a.showToast("info", "Sample workspace is read-only", "Open a disk folder with -root to replace across files.")
		a.refresh()
		return a.page.Redraw(ctx)
	}
	if a.replaceApplying {
		return nil
	}
	plan := a.replacePlan
	if plan == nil || plan.Workspace != a.ws || plan.Query != a.searchQueryForScan() || plan.Replacement != a.searchReplace {
		a.showToast("info", "Replace review expired", "Scan the workspace again before applying this replacement.")
		a.refresh()
		return a.page.Redraw(ctx)
	}
	files := make([]string, 0, len(plan.Files))
	skipped := plan.ScanSkipped
	for _, path := range plan.Files {
		if a.fileChecked(path) {
			files = append(files, path)
		}
	}
	if len(files) == 0 {
		a.replaceSkipped = skipped
		a.showToast("info", "Replace", "No checked matches to replace.")
		a.refresh()
		return a.page.Redraw(ctx)
	}
	if blocked := a.replaceBlockedFiles(files); len(blocked) > 0 {
		a.showToast("error", "Save first", "Unsaved edits in: "+strings.Join(blocked, ", "))
		a.refresh()
		return a.page.Redraw(ctx)
	}
	sort.Strings(files)

	a.replaceApplyToken++
	token := a.replaceApplyToken
	applyCtx, cancel := context.WithCancel(ctx)
	taskID := a.startActivityTask("Workspace replace", "Replacing files…", cancel)
	a.replaceTaskID = taskID
	a.replaceApplyCancel = cancel
	a.replaceBusy = true
	a.replaceApplying = true
	a.replaceProgressDone = 0
	a.replaceProgressTotal = len(files)
	a.replacePlan = nil
	base := a.ws
	query := plan.Query
	replacement := plan.Replacement
	hashes := plan.Hashes
	opts := a.workspaceSearchOpts()
	results := a.replaceApplyResult
	page := a.page
	go func() {
		reply := replaceApplyWork(applyCtx, base, files, query, opts, replacement, skipped, hashes, func(done, total int) {
			a.publishActivityProgress(taskID, done, total, fmt.Sprintf("Replacing file %d of %d…", done, total))
		})
		reply.Token = token
		reply.TaskID = taskID
		select {
		case results <- reply:
		default:
		}
		if page != nil {
			page.WantFrameIn(0)
		}
	}()
	a.refresh()
	return a.page.Redraw(ctx)
}

func (a *App) receiveReplaceApply(ctx context.Context) bool {
	changed := false
	for {
		select {
		case reply := <-a.replaceApplyResult:
			if reply.Token != a.replaceApplyToken || reply.TaskID != a.replaceTaskID {
				continue
			}
			a.replaceTaskID = 0
			a.replaceBusy = false
			a.replaceApplying = false
			a.replaceProgressDone = 0
			a.replaceProgressTotal = 0
			if a.replaceApplyCancel != nil {
				a.replaceApplyCancel()
				a.replaceApplyCancel = nil
			}
			a.discardActivityTask(reply.TaskID)
			_ = a.completeReplaceApply(ctx, reply)
			changed = true
		default:
			return changed
		}
	}
}

func (a *App) completeReplaceApply(ctx context.Context, reply replaceApplyReply) error {
	a.replaceJournal = reply.Journal
	a.replaceJournalRoot = reply.Root
	a.replaceJournalOK = reply.JournalOK && len(reply.Journal) > 0
	a.replaceJournalMsg = reply.JournalMsg
	a.replaceSkipped = reply.Skipped
	a.replacePlan = nil
	if a.ws == reply.Base {
		for _, file := range reply.Files {
			a.dropParkedUndo(file.Path)
			if meta := a.ws.ByPath[file.Path]; meta != nil {
				a.ws.Bytes += file.Size - meta.Size
				meta.Size = file.Size
				meta.Big = file.Size > maxFileBytes
				meta.Large = file.Size > maxEditableBytes
			}
			if _, open := a.docs[file.Path]; open {
				a.docs[file.Path] = a.ws.openDoc(file.Path)
			}
		}
		a.runWorkspaceSearch(ctx)
	}
	msg := fmt.Sprintf("%s in %d files", pluralOccurrences(reply.Replaced), reply.Applied)
	kind, title := "success", "Replaced"
	if reply.Cancelled {
		kind, title = "info", "Replace canceled"
		msg = fmt.Sprintf("Stopped after %s in %d files; completed files can be undone.", pluralOccurrences(reply.Replaced), reply.Applied)
	}
	if reply.Skipped.Total() > 0 {
		msg += " (" + reply.Skipped.String() + ")"
	}
	if len(reply.Unavailable) > 0 {
		kind = "info"
		msg += ". Folder unavailable, not changed: " + strings.Join(reply.Unavailable, ", ")
	}
	if reply.JournalMsg != "" {
		msg += ". " + reply.JournalMsg
	}
	a.showToast(kind, title, msg)
	a.refresh()
	if a.page != nil {
		return a.page.Redraw(ctx)
	}
	return nil
}

func replacePlanFromSearch(result workspaceSearchResult) *replacePlan {
	plan := &replacePlan{
		Hits:        map[string][]workspaceHit{},
		Lookup:      map[string][]workspaceHit{},
		ScanSkipped: result.Skipped,
	}
	for _, hit := range result.Hits {
		if _, ok := plan.Hits[hit.Path]; !ok {
			plan.Files = append(plan.Files, hit.Path)
		}
		plan.Hits[hit.Path] = append(plan.Hits[hit.Path], hit)
		plan.Total++
	}
	plan.Lookup = plan.Hits
	return plan
}

func (a *App) retireReplaceScan() {
	if a.replaceApplying {
		return
	}
	if a.replaceScanCancel != nil {
		a.replaceScanCancel()
		a.replaceScanCancel = nil
	}
	if a.replaceTaskID != 0 {
		a.removeActivityTask(a.replaceTaskID)
		a.replaceTaskID = 0
	}
	a.replaceScanToken++
	a.replaceBusy = false
	a.replacePlan = nil
}

func (a *App) startReplaceScan(ctx context.Context) error {
	if a.replaceApplying {
		a.showToast("info", "Replace in progress", "Wait for the current replacement to finish or cancel it first.")
		a.refresh()
		return a.page.Redraw(ctx)
	}
	query := a.searchQueryForScan()
	if query == "" {
		a.showToast("info", "Replace", "Type a search pattern first.")
		a.refresh()
		return a.page.Redraw(ctx)
	}

	if a.replaceScanResult == nil {
		a.replaceScanResult = make(chan replaceScanReply, 1)
	}
	a.replaceScanToken++
	token := a.replaceScanToken
	scanCtx, cancel := context.WithCancel(ctx)
	taskID := a.startActivityTask("Replace scan", "Indexing workspace…", cancel)
	a.replaceBusy = true
	a.replaceTaskID = taskID
	a.replaceScanCancel = cancel
	root := a.ws.Root
	lazy := a.ws.Lazy
	base := a.ws
	filter := a.scanFilter
	opts := a.workspaceSearchOpts()
	replacement := a.searchReplace
	limit := a.replaceScanLimit()
	var roots []searchRoot
	var missing []string
	composite := a.ws.composite()
	if composite {
		roots, missing = a.ws.searchRoots(a.liveRootFilter(a.multiSearch.search))
	}
	results := a.replaceScanResult
	page := a.page

	go func() {
		reply := replaceScanReply{Token: token, TaskID: taskID, Root: root, Base: base, Query: query, Replacement: replacement}
		send := func() {
			select {
			case results <- reply:
			default:
			}
			if page != nil {
				page.WantFrameIn(0)
			}
		}
		if composite {
			plan, err := scanCompositeReplace(scanCtx, roots, missing, limit, filter, query, opts, replacement, func(done, total int) {
				a.publishActivityProgress(taskID, done, total, "Scanning replacement matches…")
			})
			reply.Cancelled = scanCtx.Err() != nil
			if err != nil && !reply.Cancelled {
				reply.Err = err.Error()
			}
			reply.Plan = plan
			send()
			return
		}
		snapshot, err := loadDiskWorkspaceWithLimitProgress(scanCtx, root, limit, filter, func(files int) {
			a.publishActivityProgress(taskID, files, 0, fmt.Sprintf("Indexed %d files…", files))
		})
		if err != nil {
			reply.Cancelled = errors.Is(err, context.Canceled)
			if !reply.Cancelled {
				reply.Err = err.Error()
			}
		} else {
			snapshot.Lazy = lazy
			lastProgress := time.Now()
			progress := func(done, total int) {
				if done != total && done%16 != 0 && time.Since(lastProgress) < 100*time.Millisecond {
					return
				}
				lastProgress = time.Now()
				a.publishActivityProgress(taskID, done, total, "Scanning replacement matches…")
			}
			found := searchWorkspaceOptsFilteredProgress(scanCtx, snapshot, query, opts, workspaceReplaceCeil+1, workspaceReplaceCeil+1, filter, progress)
			if scanCtx.Err() != nil {
				reply.Cancelled = true
			} else if found.Capped {
				reply.Err = fmt.Sprintf("more than %d matches; narrow the query first", workspaceReplaceCeil)
			} else {
				reply.Plan = replacePlanFromSearch(found)
				reply.Plan.Workspace = snapshot
				reply.Plan.Query = query
				reply.Plan.Replacement = replacement
				preflightReplace(scanCtx, reply.Plan, snapshot, compileMatcher(query, opts))
				reply.Cancelled = scanCtx.Err() != nil
			}
		}
		send()
	}()

	a.refresh()
	return a.page.Redraw(ctx)
}

// replaceScanLimit is the per-folder file budget of a replace scan.
func (a *App) replaceScanLimit() int {
	if a.scanLimit > 0 {
		return a.scanLimit
	}

	return MaxWorkspaceFiles
}

func (a *App) receiveReplaceScan(ctx context.Context) bool {
	changed := false
	for {
		select {
		case reply := <-a.replaceScanResult:
			if reply.Token != a.replaceScanToken || reply.TaskID != a.replaceTaskID {
				a.removeActivityTask(reply.TaskID)
				continue
			}
			a.replaceBusy = false
			a.replaceTaskID = 0
			if a.replaceScanCancel != nil {
				a.replaceScanCancel()
				a.replaceScanCancel = nil
			}
			if reply.Cancelled {
				a.finishActivityTask(reply.TaskID, "Replacement scan canceled.")
				a.searchNote = "Replacement scan canceled."
				changed = true
				continue
			}
			if reply.Err != "" {
				a.discardActivityTask(reply.TaskID)
				a.showToast("error", "Replace", reply.Err)
				changed = true
				continue
			}
			if a.ws == nil || a.ws != reply.Base || a.ws.Root != reply.Root || a.searchQueryForScan() != reply.Query || a.searchReplace != reply.Replacement {
				a.finishActivityTask(reply.TaskID, "Replacement scan became stale.")
				changed = true
				continue
			}

			if a.ws.composite() {
				a.finishActivityTask(reply.TaskID, fmt.Sprintf("Found %d files for replacement.", len(reply.Plan.Files)))
				a.ws.loadPlanFiles(reply.Plan.Files)
			} else {
				a.finishActivityTask(reply.TaskID, fmt.Sprintf("Scanned %d files for replacement.", len(reply.Plan.Workspace.Files)))
				next := reply.Plan.Workspace
				next.Lazy = a.ws.Lazy
				a.installRescan(next, diffWorkspace(a.ws, next))
			}
			reply.Plan.Workspace = a.ws
			a.replacePlan = reply.Plan

			files := make([]string, 0, len(reply.Plan.Files))
			total, undoBytes := 0, 0
			for _, path := range reply.Plan.Files {
				if !a.fileChecked(path) {
					continue
				}
				files = append(files, path)
				total += len(reply.Plan.Hits[path])
				undoBytes += reply.Plan.UndoBytes[path]
			}
			if total == 0 {
				msg := "No checked matches to replace."
				if skipped := reply.Plan.ScanSkipped; skipped.Total() > 0 {
					msg += " (" + skipped.String() + ")"
				}
				a.showToast("info", "Replace", strings.TrimSpace(msg+" "+reply.Plan.Partial))
				changed = true
				continue
			}
			if blocked := a.replaceBlockedFiles(files); len(blocked) > 0 {
				a.showToast("error", "Save first", "Unsaved edits in: "+strings.Join(blocked, ", "))
				changed = true
				continue
			}
			sort.Strings(files)
			a.confirmOpen = true
			a.confirmKind = confirmKindReplaceAll
			a.confirmPaths = files
			a.confirmTitle = fmt.Sprintf("Replace %d in %d files?", total, len(files))
			a.confirmMsg = fmt.Sprintf("This replaces %s with %q across %d files. Skipped files are listed after the apply. Undo restores every file with one button, not Ctrl+Z.",
				pluralOccurrences(total), reply.Replacement, len(files))
			if undoBytes > replaceJournalCapBytes {
				a.confirmMsg = fmt.Sprintf("This replaces %s with %q across %d files. %s",
					pluralOccurrences(total), reply.Replacement, len(files), replaceUndoTooLarge)
			}
			if partial := reply.Plan.Partial; partial != "" {
				a.confirmMsg = partial + " " + a.confirmMsg
			}
			changed = true
		default:
			if changed {
				a.refresh()
				if a.page != nil {
					_ = a.page.Redraw(ctx)
				}
			}
			return changed
		}
	}
}
