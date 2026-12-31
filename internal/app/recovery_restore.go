package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/filelock"
	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

// Never use an external path from a snapshot as an authority to open a file.
// For a target we can't verify, keep the editor text as a private local copy.
func (a *App) safeRecoveryTarget(path string) bool {
	clean, ok := cleanSessionPath(path)
	if !ok || clean != path || !filepath.IsLocal(filepath.FromSlash(path)) || remote.IsSSHPath(a.ws.Root) || remote.IsRemotePath(a.ws.Root) {
		return false
	}
	root, rel, ok := a.recoveryTarget(path)
	if !ok {
		return false
	}
	target := filepath.Join(root, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(target)
	if errors.Is(err, os.ErrNotExist) {
		if _, linkErr := os.Lstat(target); !errors.Is(linkErr, os.ErrNotExist) {
			return false
		}
		real, err = filepath.EvalSymlinks(filepath.Dir(target))
		return err == nil && real == filepath.Dir(target)
	}
	if err != nil || real != target {
		return false
	}
	info, err := os.Stat(real)
	return err == nil && info.Mode().IsRegular() && info.Size() <= maxDraftBytes
}

// recoveryTarget splits a draft path into the real folder it may be written
// under and the path inside it. Composite drafts are stored with the manifest
// but written under the owning root.
func (a *App) recoveryTarget(path string) (root, rel string, ok bool) {
	base, err := filepath.EvalSymlinks(a.ws.Root)
	if err != nil || base != a.recovery.root {
		return "", "", false
	}
	if !a.ws.composite() {
		return base, path, true
	}
	dir, rel, _, ok := a.ws.Locate(path)
	if !ok || rel == "" || remote.IsSSHPath(dir) || remote.IsRemotePath(dir) {
		return "", "", false
	}
	root, err = filepath.EvalSymlinks(dir)
	return root, rel, err == nil
}

// draftStore is one directory of drafts and the workspace path its names get.
type draftStore struct{ dir, root, prefix string }

// draftStores lists the manifest or folder store, plus every readable folder of
// a composite. only limits it to folders just added.
func (a *App) draftStores(only map[multiroot.RootID]bool) []draftStore {
	var out []draftStore
	if only == nil {
		out = append(out, draftStore{a.recovery.dir, a.recovery.root, ""})
	}
	if a.ws.composite() {
		for _, r := range a.ws.Roots() {
			if r.Err != "" || r.Duplicate != "" || only != nil && !only[r.ID] {
				continue
			}
			if real, session, ok := privateHome(r.Dir); ok {
				out = append(out, draftStore{session + ".drafts", real, string(r.ID) + "/"})
			}
		}
	}
	return out
}

func (a *App) loadDrafts(only map[multiroot.RootID]bool) {
	var paths, copies []string
	var conflict string
	var skipped int
	var skippedDir string
	for _, store := range a.draftStores(only) {
		entries, err := os.ReadDir(store.dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			a.recoveryError(err)
			continue
		}
		// Clean interrupted writes before taking long-lived locks for restored tabs.
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			// Only a writer holding this slot's lock can own a temporary file.
			if prefix, _, ok := strings.Cut(entry.Name(), ".draft.writing-"); ok {
				slot := &draftSlot{name: filepath.Join(store.dir, prefix+".draft")}
				if slot.claim() == nil {
					_ = os.Remove(filepath.Join(store.dir, entry.Name()))
					slot.release()
				}
			}
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".draft") {
				continue
			}
			slot := &draftSlot{name: filepath.Join(store.dir, entry.Name())}
			if err := slot.claim(); err != nil {
				if !errors.Is(err, filelock.ErrBusy) {
					a.recoveryError(err)
				}
				continue
			}
			d, err := readDraft(slot.name, store.root)
			if err != nil {
				slot.release()
				skipped++
				skippedDir = store.dir
				continue
			}
			d.Path = store.prefix + d.Path
			path := d.Path
			if a.isDirty(path) || !a.safeRecoveryTarget(path) {
				copyPath, err := a.writeRecoveryCopy(d.text)
				if err != nil {
					slot.release()
					a.recoveryError(err)
					continue
				}
				copies = append(copies, copyPath)
				if err = slot.retire(); err != nil {
					a.recoveryError(err)
				}
				continue
			}
			target, _ := a.diskTargetFor(path)
			raw, err := remote.ReadFileCapped(target, maxDraftBytes+1)
			encoded, encErr := encodeText(d.text, d.Encoding, d.EOL)
			if err == nil && encErr == nil && bytes.Equal(raw, encoded) {
				if err = slot.retire(); err != nil {
					a.recoveryError(err)
				}
				continue
			}
			if err != nil || !d.Known || !d.Exists || sha256.Sum256(raw) != d.Original {
				conflict = path
			}
			a.restoreDraft(d, slot)
			paths = append(paths, path)
		}
	}
	if skipped > 0 {
		a.showToast("error", "Some drafts could not be read", fmt.Sprintf("%d kept in %s", skipped, skippedDir))
	}
	if len(copies) > 0 {
		a.showToast("info", "Recovered as private text copies", strings.Join(copies, ", "))
		for _, path := range copies {
			a.openFileIn(0, path)
		}
	}
	if len(paths) > 0 {
		slices.Sort(paths)
		if conflict != "" {
			target, _ := a.diskTargetFor(conflict)
			probe := probeDisk(target, a.diskBase[conflict])
			a.openExternalPrompt(conflict, probe, false)
			if a.extPrompted == nil {
				a.extPrompted = map[string]diskBaseline{}
			}
			a.extPrompted[conflict] = probe.cur
		}
		title := fmt.Sprintf("Recovered %d unsaved files", len(paths))
		if len(paths) == 1 {
			title = "Recovered 1 unsaved file"
		}
		a.showToast("info", title, strings.Join(paths, ", ")+". Autosave paused until manual save.")
	}
	if skipped > 0 || len(paths)+len(copies) > 0 {
		a.refresh()
	}
}

func (a *App) restoreDraft(d draftSnapshot, slot *draftSlot) {
	path := d.Path
	meta := a.ws.ByPath[path]
	if meta == nil {
		meta = &fileMeta{Path: path, Name: baseName(path), Dir: dirName(path), Lang: languageOf(path)}
		a.ws.ByPath[path] = meta
	}
	meta.Encoding, meta.EOL = d.Encoding, d.EOL
	doc := &fileDoc{Path: path, Lang: meta.Lang, Encoding: d.Encoding, EOL: d.EOL}
	buf := edit.NewBuffer(path, []byte(d.text))
	foldBuffer(doc, buf)
	a.docs[path] = doc
	if !slices.Contains(a.groupPaths(), path) {
		a.tabs = append(a.tabs, path)
		a.syncLegacyGroup(0)
	}
	a.autoPinForEdit(path)
	if a.diskBase == nil {
		a.diskBase = map[string]diskBaseline{}
	}
	// Force a byte comparison on first probe, including same-size replacements.
	a.diskBase[path] = diskBaseline{stamp: mergeFileStamp{exists: true, size: -1}, sum: d.Original}
	if a.dirty == nil {
		a.dirty = map[string]bool{}
	}
	a.dirty[path] = true
	a.recovery.files[path] = &pendingDraft{slot: slot, generation: d.Generation, selection: d.Selection, recovered: true}
	a.invalidateSymbols(path)
	a.kickExternalPoll()
}

func (a *App) writeRecoveryCopy(text string) (string, error) {
	if err := os.MkdirAll(a.recovery.dir, sessionDirMode); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(a.recovery.dir, "recovered-*.txt")
	if err != nil {
		return "", err
	}
	if _, err = f.WriteString(text); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return filepath.ToSlash(f.Name()), nil
}

func (a *App) recoverCopy(ctx context.Context) error {
	path := a.extPath
	if !a.confirmOpen || a.confirmKind != confirmKindExternal || !a.recovered(path) {
		return nil
	}
	text, _ := a.unsavedText(path)
	copyPath, err := a.writeRecoveryCopy(text)
	if err != nil {
		a.recoveryError(err)
		return a.page.Redraw(ctx)
	}
	a.closeConfirm()
	a.discardDirty(path)
	a.openFileIn(0, copyPath)
	a.showToast("info", "Recovered as a private text copy", copyPath)
	a.refresh()
	return a.page.Redraw(ctx)
}

// Recheck the path after formatting and constrain the actual write too. A
// component swapped for an escaping symlink after the check must fail closed.
// Remote and external drafts are detached at load, so only local roots reach
// this branch.
func (a *App) writeEditorFile(path string, data []byte) error {
	if !a.recovered(path) {
		return a.ws.writeFile(path, data)
	}
	meta := a.ws.ByPath[path]
	if meta == nil || !a.safeRecoveryTarget(path) {
		return errors.New("recovered file no longer has a safe target")
	}
	encoded, err := a.ws.encodeForDisk(path, data)
	if err != nil {
		return err
	}
	dir, rel, ok := a.recoveryTarget(path)
	if !ok {
		return errors.New("recovered file no longer has a safe target")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile(filepath.FromSlash(rel), encoded, workspaceFileMode); err != nil {
		return err
	}
	size := int64(len(encoded))
	a.ws.Bytes += size - meta.Size
	meta.Size, meta.Big = size, size > maxFileBytes
	return nil
}
