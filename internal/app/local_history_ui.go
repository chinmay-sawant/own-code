package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/localhistory"
)

const (
	historyMode    = "local-history"
	historyPrefix  = "local-history-"
	historyMenu    = "code-view:local-history:"
	historyCompare = "local-history-compare"
	historyPurge   = "local-history-purge"
	historyUnsafe  = "local-history-no-checkpoint"
)

type revisionBrowser struct {
	owner         *fileHistory
	path          string
	versions      []localhistory.Revision
	end           int64 // non-zero while browsing a deleted lifetime
	selected      localhistory.Revision
	stage         string
	usage         int64
	left, right   string
	restore       bool
	current, disk [32]byte
}

func (a *App) historyNotice(ctx context.Context, msg string) error {
	a.showToast("info", "Local history", msg)
	a.refresh()
	return a.page.Redraw(ctx)
}

func (a *App) historyPalette(ctx context.Context, stage string) error {
	a.resetPalette()
	a.showPalette(historyMode)
	a.revisions.stage = stage
	a.paletteNote = ""
	a.paletteBusy = false
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		return err
	}
	return a.focusAfterLayout(ctx, "palette")
}

func (a *App) browseHistory(ctx context.Context, path string) error {
	return a.browseLifetime(ctx, path, 0)
}

func (a *App) browseLifetime(ctx context.Context, path string, end int64) error {
	if a.ws.history == nil {
		return a.historyNotice(ctx, "Local history is disabled or unavailable for this workspace.")
	}
	if path != "" && !a.ws.historyEligible(path) {
		return a.historyNotice(ctx, "This file is excluded from local history.")
	}
	upTo := end
	if upTo == 0 {
		upTo = math.MaxInt64
	}
	rows, size, err := a.ws.history.lifetime(path, upTo)
	if err != nil {
		return a.historyNotice(ctx, err.Error())
	}
	a.revisions = revisionBrowser{owner: a.ws.history, path: path, versions: rows, usage: size, end: end}
	return a.historyPalette(ctx, "list")
}

func (b *revisionBrowser) rows(query string) []paletteRow {
	var rows []paletteRow
	add := func(cmd, name, detail string) {
		if strings.Contains(strings.ToLower(name+" "+detail), strings.ToLower(strings.TrimSpace(query))) {
			rows = append(rows, paletteRow{Cmd: historyPrefix + cmd, Name: name, Dir: detail})
		}
	}
	switch b.stage {
	case "actions":
		detail := fmt.Sprintf("%s · revision %d", b.path, b.selected.ID)
		add("editor", "Compare with editor and restore…", detail)
		add("disk", "Compare with saved file", detail)
		add("other", "Compare with another revision…", detail)
		add("export", "Export original bytes to a new file…", detail)
		add("list", "Back to local history", b.path)
	case "export":
		return []paletteRow{{Cmd: historyPrefix + "create", Name: "Export as a new file", Dir: "Type a workspace-relative destination · existing files are protected"}}
	default:
		for i, v := range b.versions {
			if b.stage == "other" && v.ID == b.selected.ID {
				continue
			}
			source := v.Source
			if source == "before" {
				source = "before change"
			}
			name := fmt.Sprintf("%s · %s · #%d", v.When.Local().Format("02 Jan 2006 15:04:05"), source, v.ID)
			if b.path == "" {
				name = v.Path + " · " + v.When.Local().Format("02 Jan 2006 15:04:05")
			}
			cmd := strconv.FormatInt(v.ID, 10)
			if b.path == "" && b.owner.reg != nil {
				// Revision IDs repeat between the folders of a workspace.
				cmd = "deleted:" + strconv.Itoa(i)
			}
			add(cmd, name, fmt.Sprintf("%s · %s · %s · %s", v.Path, humanSize(int64(v.Size)), v.Encoding, v.EOL))
		}
		if b.stage == "list" {
			if len(b.versions) == 0 && b.path != "" {
				add("list", "No saved revisions yet", b.path)
			}
			if len(b.versions) == 0 && b.path == "" {
				add("list", "No deleted files in local history", "Refresh this list")
			}
			if b.path != "" && b.end == 0 {
				add("checkpoint", "Create checkpoint from disk", b.path)
			}
			if b.path != "" && len(b.versions) > 0 {
				add("clear", "Clear history for this file…", b.path)
			}
			add("clear-all", "Clear workspace history…", fmt.Sprintf("%s of 256 MiB · 50 versions per file · 30 days", humanSize(b.usage)))
		}
	}
	return rows
}

func (a *App) historyCommand(ctx context.Context, cmd string) error {
	b := &a.revisions
	switch cmd {
	case "browse":
		if path := a.activeDocPath(); path != "" {
			return a.browseHistory(ctx, path)
		}
		return a.historyNotice(ctx, "Open a text file first.")
	case "deleted":
		return a.browseHistory(ctx, "")
	}
	if b.owner == nil || b.owner != a.ws.history || !a.paletteOpen || a.paletteMode != historyMode {
		return nil
	}
	h := b.owner
	switch cmd {
	case "list":
		return a.browseLifetime(ctx, b.path, b.end)
	case "checkpoint":
		raw, err := h.read(b.path)
		if err == nil {
			err = h.record(b.path, "checkpoint", raw)
		}
		if err != nil {
			return a.historyNotice(ctx, err.Error())
		}
		return a.browseHistory(ctx, b.path)
	case "clear", "clear-all":
		a.resetPalette()
		a.confirmOpen = true
		a.confirmKind = historyPurge
		a.confirmTitle = "Clear local file history?"
		a.confirmMsg = "Permanently delete all saved revisions for " + b.path + "?"
		if cmd == "clear-all" {
			b.path = ""
			a.confirmMsg = "Permanently delete all saved revisions for this workspace?"
			if a.ws.composite() {
				a.confirmMsg = "Permanently delete all saved revisions of every folder here, including those made with a folder opened on its own?"
			}
		}
		a.refresh()
		return a.page.Redraw(ctx)
	case "editor", "disk":
		return a.previewHistory(ctx, cmd, localhistory.Revision{})
	case "other", "export":
		return a.historyPalette(ctx, cmd)
	case "create":
		return a.exportRevision(ctx, strings.TrimSpace(a.paletteQuery))
	}
	if n, ok := strings.CutPrefix(cmd, "deleted:"); ok {
		if i, err := strconv.Atoi(n); err == nil && i >= 0 && i < len(b.versions) {
			return a.browseLifetime(ctx, b.versions[i].Path, b.versions[i].ID)
		}
		return nil
	}
	id, err := strconv.ParseInt(cmd, 10, 64)
	if err != nil {
		return nil
	}
	for _, r := range b.versions {
		if r.ID != id {
			continue
		}
		if b.path == "" {
			return a.browseLifetime(ctx, r.Path, r.ID)
		}
		if b.stage == "other" {
			return a.previewHistory(ctx, "other", r)
		}
		b.selected = r
		return a.historyPalette(ctx, "actions")
	}
	return nil
}

func (a *App) exportRevision(ctx context.Context, path string) error {
	b := &a.revisions
	if b.stage != "export" || !validCompareFileArg(path) || !filepath.IsLocal(path) || strings.Contains(path, "\\") {
		return a.historyNotice(ctx, "Choose a relative path inside an existing workspace folder.")
	}
	data, err := b.owner.readRevision(b.selected)
	if err != nil {
		return a.historyNotice(ctx, err.Error())
	}
	owner, rel := b.owner.at(path)
	if owner == nil || rel == "" {
		return a.historyNotice(ctx, "Start the path with a workspace folder, for example <folder-id>/name.")
	}
	root, err := os.OpenRoot(owner.root)
	if err != nil {
		return a.historyNotice(ctx, err.Error())
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(filepath.FromSlash(rel), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return a.historyNotice(ctx, err.Error())
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// This call created the file, so a partial copy is safe to remove.
		_ = root.Remove(filepath.FromSlash(rel))
		return a.historyNotice(ctx, err.Error())
	}
	a.resetPalette()
	a.openFileIn(0, path)
	return a.historyNotice(ctx, "Exported "+path)
}

func (a *App) historyTarget(path string) (string, [32]byte, error) {
	raw, err := a.ws.history.read(path)
	if err != nil {
		return "", [32]byte{}, err
	}
	text, _, _, ok := decodeText(raw)
	if !ok {
		return "", [32]byte{}, errHistoryExcluded
	}
	if a.isDirty(path) {
		text, _ = a.unsavedText(path)
	}
	return text, sha256.Sum256(raw), nil
}

func (a *App) previewHistory(ctx context.Context, mode string, other localhistory.Revision) error {
	b := &a.revisions
	raw, err := b.owner.readRevision(b.selected)
	if err != nil {
		return a.historyNotice(ctx, err.Error())
	}
	left, _, _, ok := decodeText(raw)
	if !ok {
		return a.historyNotice(ctx, "Cannot preview this file.")
	}
	b.left = fmt.Sprintf("Revision %d · %s · %s", b.selected.ID, b.selected.Encoding, b.selected.EOL)
	b.restore = mode == "editor"
	var right string
	switch mode {
	case "editor":
		b.right = "Current editor"
		right, b.disk, err = a.historyTarget(b.path)
		b.current = sha256.Sum256([]byte(right))
	case "disk":
		b.right = "On disk"
		raw, err = b.owner.read(b.path)
		right, _, _, _ = decodeText(raw)
	default:
		b.right = fmt.Sprintf("Revision %d", other.ID)
		raw, err = b.owner.readRevision(other)
		right, _, _, _ = decodeText(raw)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return a.historyNotice(ctx, "File missing. Choose Export to recover it under a new name.")
		}
		return a.historyNotice(ctx, err.Error())
	}
	if len(left) > maxDiffBytes || len(right) > maxDiffBytes || strings.Count(left, "\n") > maxDiffLines || strings.Count(right, "\n") > maxDiffLines {
		return a.historyNotice(ctx, "Revision exceeds the diff limit. Use Export for a byte-exact copy.")
	}
	rows, differs := buildCompareRows(left, right)
	styleCompareRows(rows, languageOf(b.path))
	a.resetPalette()
	_ = a.page.Form().Focus(ctx, "")
	a.confirmOpen = true
	a.confirmKind = historyCompare
	a.confirmTitle = "Local history · " + clipPathHead(b.path, 54)
	a.extCompare = extCompareState{open: true, rows: rows, differs: differs}
	a.refresh()
	return a.page.Redraw(ctx)
}

// cancelConfirm closes a dialog. History dialogs go back to the list they came from.
func (a *App) cancelConfirm(ctx context.Context) error {
	back := (a.confirmKind == historyCompare || a.confirmKind == historyPurge || a.confirmKind == historyUnsafe) && a.revisions.owner == a.ws.history
	a.closeConfirm()
	if !back {
		a.refresh()
		return a.page.Redraw(ctx)
	}
	stage := a.revisions.stage
	if stage == "other" {
		stage = "actions"
	}
	return a.historyPalette(ctx, stage)
}

// checkpointBeforeRestore keeps the text a restore is about to replace.
func (a *App) checkpointBeforeRestore(path, cur string) error {
	h := a.ws.history
	if !a.isDirty(path) {
		raw, err := h.read(path)
		if err != nil {
			return err
		}
		return h.record(path, "before restore", raw)
	}
	data, err := a.ws.encodeForDisk(path, []byte(cur))
	if err != nil {
		data = []byte(cur) // The file's encoding cannot hold it; keep UTF-8.
	}
	return h.record(path, "before restore", data)
}

func (a *App) confirmHistory(ctx context.Context) error {
	b := a.revisions
	kind := a.confirmKind
	a.closeConfirm()
	if b.owner == nil || b.owner != a.ws.history {
		return nil
	}
	if kind == historyPurge {
		if err := b.owner.purge(b.path); err != nil {
			return a.historyNotice(ctx, err.Error())
		}
		a.revisions = revisionBrowser{}
		return a.historyNotice(ctx, "Saved revisions cleared.")
	}
	if kind != historyUnsafe && !b.restore {
		return a.page.Redraw(ctx)
	}
	cur, disk, err := a.historyTarget(b.path)
	if err != nil || disk != b.disk || sha256.Sum256([]byte(cur)) != b.current || a.mergeOpen || !a.ws.historyEligible(b.path) {
		return a.historyNotice(ctx, "The file or workspace changed. Reopen local history to compare again.")
	}
	raw, err := b.owner.readRevision(b.selected)
	if err != nil {
		return a.historyNotice(ctx, err.Error())
	}
	text, enc, eol, ok := decodeText(raw)
	if !ok {
		return a.historyNotice(ctx, "Cannot restore this revision. Use Export for an exact copy.")
	}
	meta := a.ws.ByPath[b.path]
	sameFormat := meta == nil || cmp.Or(meta.Encoding, encUTF8) == enc && cmp.Or(meta.EOL, eolLF) == eol
	if text == cur && sameFormat {
		return a.historyNotice(ctx, "No changes to restore.")
	}
	if kind != historyUnsafe {
		if err := a.checkpointBeforeRestore(b.path, cur); err != nil {
			a.confirmOpen, a.confirmKind = true, historyUnsafe
			a.confirmTitle = "Restore without a checkpoint?"
			a.confirmMsg = "Your current text could not be saved to local history (" + err.Error() + "). After restoring, only Undo can bring it back."
			a.refresh()
			return a.page.Redraw(ctx)
		}
	}
	if a.edit != nil && a.edit.Path == b.path && !a.isDirty(b.path) {
		// Re-enter from the disk bytes shown in the preview if the live clean buffer is stale.
		if a.edit.Text() != cur && a.edit.Text() != cur+"\n" {
			a.finishEdit()
		}
	}
	if a.edit == nil || a.edit.Path != b.path {
		a.openFileIn(0, b.path)
		a.toggleEdit()
	}
	if a.edit == nil || a.edit.Path != b.path {
		return a.historyNotice(ctx, "Cannot edit this file. Use Export to save a copy.")
	}
	a.cancelAutoSave()
	if a.edit.Text() == text {
		a.pushUndo()
		a.editRedo = nil
	} else {
		a.applyEditRanges([]bufferRep{{Start: 0, End: a.edit.RuneLen(), Insert: text}})
	}
	if prev := a.swapFormat(&fileFormat{enc, eol}); prev != nil && !sameFormat {
		a.editUndo[len(a.editUndo)-1].Format = prev
		a.edit.Dirty = true
		a.setDirty(b.path, true)
	}
	return a.historyNotice(ctx, "Revision restored in the editor. Undo to go back, or save to write the file.")
}
