package app

// Multi-root rules for the explorer, tabs, breadcrumbs and quick open. Paths
// stay "<rootID>/<rel>" everywhere; only what the user reads uses the root's
// display name. Every helper is a no-op on a single-folder workspace.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

var (
	errRootFolder = errors.New("workspace folders cannot be renamed, moved or deleted here")
	errPickFolder = errors.New("choose a folder inside a workspace folder")
)

// rootOf is the root ID segment of a composite path.
func rootOf(path string) string {
	id, _, _ := strings.Cut(path, "/")
	return id
}

// rootName is the display name of a root ID, or the ID when it is unknown.
func (w *workspace) rootName(id string) string {
	if w.composite() {
		if root, ok := w.multi.reg.Root(multiroot.RootID(id)); ok && root.Name != "" {
			return root.Name
		}
	}
	return id
}

// displayPath swaps the root ID of a composite path for the folder's name.
// Anything else is returned unchanged.
func (a *App) displayPath(path string) string {
	if a.ws == nil || !a.ws.composite() || remote.IsSSHPath(path) {
		return path
	}
	ref, ok := multiroot.ParseRef(path)
	if !ok {
		return path
	}
	if _, found := a.ws.multi.reg.Root(ref.Root); !found {
		return path
	}
	ref.Root = multiroot.RootID(a.ws.rootName(string(ref.Root)))
	return ref.String()
}

// canonicalPath gives one file one identity: a disk path, or a path reaching
// into a nested root through its parent, becomes the owning root's path.
func (a *App) canonicalPath(path string) string {
	if a.ws == nil || !a.ws.composite() {
		return path
	}
	abs := a.ws.Abs(path)
	p, ok := a.ws.PathFor(abs)
	if !ok || (abs != path && rootOf(p) == rootOf(path)) {
		return path
	}
	return p
}

// activeRoot is the root that rootless commands act in: the focused row's,
// else the active document's, else the first available one.
func (a *App) activeRoot() string {
	if a.ws == nil || !a.ws.composite() {
		return ""
	}
	candidates := []string{a.activeDocPath()}
	if a.page != nil {
		if id := a.page.Form().FocusID(); isTreeRowID(id) {
			candidates = append([]string{strings.TrimPrefix(id, "tree-")}, candidates...)
		}
	}
	for _, path := range candidates {
		if a.ws.rootNode(rootOf(path)) != nil {
			return rootOf(path)
		}
	}
	if ids := a.ws.openRootIDs(); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// holdsRoot reports whether path is a composite root, or a folder with another
// root inside it. Such a folder must not be renamed, moved or deleted.
func (w *workspace) holdsRoot(path string) bool {
	if !w.composite() {
		return false
	}
	if !strings.Contains(path, "/") {
		return true
	}
	abs := w.Abs(path)
	if abs == "" {
		return false
	}
	for _, r := range w.multi.reg.Roots() {
		rel, err := relWorkspacePath(abs, r.Dir)
		rel = filepath.ToSlash(rel)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return true
		}
	}
	return false
}

// qualifyTabRows labels tabs and names the folder on any tab whose file name
// is also open from another root.
func (a *App) qualifyTabRows(rows []tabRow) {
	roots := map[string]string{} // base name -> root ID, "" when several
	if a.ws.composite() {
		for _, path := range a.groupPaths() {
			name := baseName(path)
			if id, seen := roots[name]; !seen {
				roots[name] = rootOf(path)
			} else if id != rootOf(path) {
				roots[name] = ""
			}
		}
	}
	for i := range rows {
		rows[i].Label = a.displayPath(rows[i].Path)
		if id, seen := roots[rows[i].Name]; seen && id == "" && a.ws.rootNode(rootOf(rows[i].Path)) != nil {
			rows[i].Name += " — " + a.ws.rootName(rootOf(rows[i].Path))
		}
	}
}

// searchDisk lists files for quick open. A composite asks every available
// root, then interleaves the answers so one large folder cannot fill the list.
// skipped names the folders that could not be searched.
func (a *App) searchDisk(ctx context.Context) (paths, skipped []string, err error) {
	if !a.ws.composite() {
		paths, err = diskSearchFiles(ctx, a.ws.Root)
		return paths, nil, err
	}

	roots := a.ws.Roots()
	found := make([][]string, len(roots))
	failed := make([]bool, len(roots))
	var wg sync.WaitGroup
	for i, root := range roots {
		if root.Err != "" {
			failed[i] = root.Duplicate == ""
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			list, searchErr := diskSearchFiles(ctx, root.Dir)
			failed[i] = searchErr != nil
			for _, p := range list {
				ref := multiroot.FileRef{Root: root.ID, Path: filepath.ToSlash(p)}.String()
				// A nested root lists its own files.
				if !underNestedRoot(roots, root, filepath.ToSlash(p)) {
					found[i] = append(found[i], ref)
				}
			}
		}()
	}
	wg.Wait()

	for i, root := range roots {
		if failed[i] {
			skipped = append(skipped, root.Name)
		}
	}
	for n, more := 0, true; more; n++ {
		more = false
		for _, list := range found {
			if n < len(list) {
				paths = append(paths, list[n])
				more = true
			}
		}
	}
	return paths, skipped, nil
}

func underNestedRoot(roots []workspaceRoot, parent workspaceRoot, rel string) bool {
	for _, r := range roots {
		if r.Parent != parent.ID || r.Err != "" {
			continue
		}
		sub, err := relWorkspacePath(parent.Dir, r.Dir)
		if err == nil && strings.HasPrefix(rel, filepath.ToSlash(sub)+"/") {
			return true
		}
	}
	return false
}

// copyTree copies the folder at from to the not yet existing folder at to.
// Either side may be remote. On any failure the partial copy is removed, so
// the caller never deletes a source that was not copied whole.
func copyTree(from, to string) error {
	if sub, err := relWorkspacePath(from, to); err == nil {
		if sub = filepath.ToSlash(sub); sub != ".." && !strings.HasPrefix(sub, "../") {
			return fmt.Errorf("cannot copy a folder into itself")
		}
	}
	if err := remote.MkdirAll(to, workspaceDirMode); err != nil {
		return err
	}
	var err error
	if remoteSide(from) || remoteSide(to) {
		err = copyRemoteTree(from, to, 0)
	} else {
		err = os.CopyFS(to, os.DirFS(from))
	}
	if err != nil {
		_ = remote.RemoveAll(to)
	}
	return err
}

func remoteSide(p string) bool { return remote.IsSSHPath(p) || remote.IsRemotePath(p) }

// copyRemoteTree copies through the owning filesystem. Links and other special
// files are refused rather than silently left behind.
func copyRemoteTree(from, to string, depth int) error {
	if depth > maxTreeDepth*4 {
		return fmt.Errorf("folder is nested too deeply: %s", from)
	}
	entries, err := remote.ReadDir(from)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		src, dst := joinWorkspacePath(from, entry.Name()), joinWorkspacePath(to, entry.Name())
		switch {
		case entry.IsDir():
			if err := remote.MkdirAll(dst, workspaceDirMode); err != nil {
				return err
			}
			err = copyRemoteTree(src, dst, depth+1)
		case entry.Type()&fs.ModeType != 0:
			err = fmt.Errorf("cannot copy special file %s", src)
		default:
			var raw []byte
			if raw, err = remote.ReadFile(src); err == nil {
				err = remote.WriteFile(dst, raw, workspaceFileMode)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
