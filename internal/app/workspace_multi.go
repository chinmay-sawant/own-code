package app

// Multi-root composite workspace.
//
// A composite is an ordinary *workspace whose paths are
// "<rootID>/<slash-relative path>" (multiroot.FileRef). Files, ByPath, Tree,
// docs, dirty, diskBase, tabs and undo therefore stay distinct per root. Each
// root is a top-level tree node with Path = ID and Name = display name. A
// composite is always Lazy.
//
// w.Root is the manifest FILE path. It keys the session and recent projects.
// It is deliberately not a directory: code that still joins w.Root with a path
// fails with "not a directory" instead of touching the wrong checkout.
//
// Route I/O through Abs (workspace path to disk path), Locate (to the owning
// folder) and PathFor (disk path back to workspace path). All three also work
// on a single-folder workspace, where paths carry no prefix.

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

// compositeState is the multi-root part of a workspace.
type compositeState struct {
	// reg is immutable and safe to read from any goroutine.
	reg *multiroot.Registry
	// unavailable maps a root to why it could not be read. UI thread only.
	unavailable map[multiroot.RootID]string
}

// workspaceRoot is one folder as Roots reports it.
type workspaceRoot struct {
	multiroot.Root
	// Err is empty when the folder was readable.
	Err string
}

func (w *workspace) composite() bool { return w != nil && w.multi != nil }

// Roots lists the folders in manifest order. A single-folder workspace reports
// one root with an empty ID.
func (w *workspace) Roots() []workspaceRoot {
	if !w.composite() {
		return []workspaceRoot{{Root: multiroot.Root{Name: filepath.Base(w.Root), Dir: w.Root}}}
	}
	var out []workspaceRoot
	for _, r := range w.multi.reg.Roots() {
		out = append(out, workspaceRoot{Root: r, Err: w.multi.unavailable[r.ID]})
	}
	return out
}

// Locate finds the folder owning path: a workspace path, or an absolute or
// ssh:// path (the deepest root wins). rel is slash-relative and empty for a
// composite root itself. ok is false when no root owns the path, including an
// unknown ID, "..", or a duplicate root. It does not check availability.
func (w *workspace) Locate(path string) (rootDir, rel string, id multiroot.RootID, ok bool) {
	external := remote.IsSSHPath(path) || filepath.IsAbs(filepath.FromSlash(path))
	if !w.composite() {
		if external {
			r, err := relWorkspacePath(w.Root, path)
			r = filepath.ToSlash(r)
			if err != nil || r == ".." || strings.HasPrefix(r, "../") {
				return "", "", "", false
			}
			return w.Root, r, "", true
		}
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return "", "", "", false
		}
		return w.Root, clean, "", true
	}
	var ref multiroot.FileRef
	if external {
		ref, ok = w.multi.reg.Match(path)
	} else {
		ref, ok = multiroot.ParseRef(filepath.ToSlash(path))
	}
	if !ok {
		return "", "", "", false
	}
	root, found := w.multi.reg.Root(ref.Root)
	if !found || root.Duplicate != "" {
		return "", "", "", false
	}
	return root.Dir, ref.Path, ref.Root, true
}

// Abs is the disk path of a workspace path. External (absolute or ssh://)
// paths name themselves. It returns "" for a path no root owns.
func (w *workspace) Abs(path string) string {
	if remote.IsSSHPath(path) {
		return path
	}
	if clean := filepath.Clean(filepath.FromSlash(path)); filepath.IsAbs(clean) {
		return clean
	}
	dir, rel, _, ok := w.Locate(path)
	if !ok {
		return ""
	}
	return joinWorkspacePath(dir, rel)
}

// PathFor maps a disk path to its workspace path. ok is false outside every
// root. It reads only immutable state, so goroutines may call it.
func (w *workspace) PathFor(abs string) (string, bool) {
	if !remote.IsSSHPath(abs) && !filepath.IsAbs(abs) {
		return "", false
	}
	_, rel, id, ok := w.Locate(abs)
	if !ok {
		return "", false
	}
	if !w.composite() {
		return rel, true
	}
	return multiroot.FileRef{Root: id, Path: rel}.String(), true
}

// relInRoot strips the root ID, for rules written against root-relative paths.
func (w *workspace) relInRoot(path string) string {
	if !w.composite() {
		return path
	}
	_, rel, _ := strings.Cut(path, "/")
	return rel
}

// treeDepth is the folder depth of path below its root.
func (w *workspace) treeDepth(path string) int {
	return strings.Count(w.relInRoot(path), "/")
}

// requireRoot refuses a write into a folder that is gone, so MkdirAll can
// never recreate a missing checkout.
func (w *workspace) requireRoot(path string) error {
	if !w.composite() || remote.IsSSHPath(path) || filepath.IsAbs(filepath.FromSlash(path)) {
		return nil
	}
	dir, _, _, ok := w.Locate(path)
	if !ok {
		return fmt.Errorf("path is not in a workspace folder: %s", path)
	}
	if info, err := remote.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("workspace folder is not available: %s", dir)
	}
	return nil
}

// label is the short workspace name for the title area.
func (w *workspace) label() string {
	name := baseName(w.Root)
	if w.composite() {
		name = strings.TrimSuffix(filepath.Base(w.Root), multiroot.Suffix)
	}
	return name
}

// openRootIDs lists the composite roots the explorer expands on open.
func (w *workspace) openRootIDs() []string {
	var ids []string
	if w.composite() {
		for _, r := range w.Roots() {
			if r.Err == "" {
				ids = append(ids, string(r.ID))
			}
		}
	}
	return ids
}

// loadCompositeWorkspace opens a manifest. Only a bad manifest is an error;
// an unreadable folder becomes an empty marked node. Each folder is read with
// the single-folder lazy loader and grafted under its ID. Loading is
// sequential, so a slow ssh host delays the folders after it.
func loadCompositeWorkspace(manifest string, filter *scanExcludes) (*workspace, error) {
	abs, err := filepath.Abs(manifest)
	if err != nil {
		return nil, fmt.Errorf("workspace path: %w", err)
	}
	m, err := multiroot.Load(abs)
	if err != nil {
		return nil, err
	}
	if len(m.Folders) == 0 {
		return nil, errors.New("workspace file lists no folders")
	}
	w := &workspace{
		Root:       abs,
		Lazy:       true,
		ByPath:     map[string]*fileMeta{},
		ignored:    map[string]bool{},
		scanFilter: filter,
		multi: &compositeState{
			reg:         multiroot.NewRegistry(m.Folders),
			unavailable: map[multiroot.RootID]string{},
		},
	}
	roots := w.multi.reg.Roots()
	subs, errs := make([]*workspace, len(roots)), make([]error, len(roots))
	var scans sync.WaitGroup
	for i, root := range roots {
		if root.Duplicate != "" {
			errs[i] = fmt.Errorf("same folder as %q", root.Duplicate)
			continue
		}
		scans.Add(1)
		go func() {
			defer scans.Done()
			subs[i], errs[i] = loadDiskWorkspaceLazyInner(root.Dir, filter)
		}()
	}
	scans.Wait()
	for i, root := range roots {
		node := &fileNode{Path: string(root.ID), Name: root.Name, Dir: true, Loaded: true}
		w.Tree = append(w.Tree, node)

		sub, err := subs[i], errs[i]
		if err != nil {
			w.markRootUnavailable(node, err.Error())
			continue
		}
		w.graft(node, sub)
		w.ScanMillis += sub.ScanMillis
	}
	sortFiles(w.Files)
	return w, nil
}

// graft moves a single-folder scan under one root node.
func (w *workspace) graft(node *fileNode, sub *workspace) {
	prefix := node.Path + "/"
	var walk func([]*fileNode)
	walk = func(nodes []*fileNode) {
		for _, n := range nodes {
			n.Path = prefix + n.Path
			walk(n.Children)
		}
	}
	walk(sub.Tree)
	node.Children = sub.Tree
	for _, meta := range sub.Files {
		meta.Path = prefix + meta.Path
		meta.Dir = dirName(meta.Path)
		w.Files = append(w.Files, meta)
		w.ByPath[meta.Path] = meta
		w.Bytes += meta.Size
	}
	for path := range sub.ignored {
		w.ignored[prefix+path] = true
	}
}

// rootNode returns the tree node of a composite root, or nil when path is not one.
func (w *workspace) rootNode(path string) *fileNode {
	if !w.composite() {
		return nil
	}
	for _, n := range w.Tree {
		if n.Path == path {
			return n
		}
	}
	return nil
}

// isWorkspaceFile reports whether root names an existing local multi-root
// manifest.
func isWorkspaceFile(root string) bool {
	if !multiroot.IsManifestPath(root) || remote.IsSSHPath(root) {
		return false
	}
	info, err := remote.Stat(strings.TrimSpace(root))
	return err == nil && info.Mode().IsRegular()
}

const unavailableSuffix = " (unavailable)"

// markRootUnavailable empties a root and records why. The node and its ID stay.
func (w *workspace) markRootUnavailable(node *fileNode, reason string) {
	w.multi.unavailable[multiroot.RootID(node.Path)] = reason
	node.Name = strings.TrimSuffix(node.Name, unavailableSuffix) + unavailableSuffix
	node.Children, node.More = nil, 0
	node.Loading, node.Loaded = false, true
	node.LoadErr = reason
	prefix := node.Path + "/"
	kept := w.Files[:0]
	for _, meta := range w.Files {
		if !strings.HasPrefix(meta.Path, prefix) {
			kept = append(kept, meta)
		}
	}
	w.Files = kept
	// ByPath keeps its entries: open buffers still need their encoding and a
	// save target once the folder returns. requireRoot guards writes meanwhile.
}

// markRootAvailable clears the mark after a successful reload.
func (w *workspace) markRootAvailable(node *fileNode) {
	delete(w.multi.unavailable, multiroot.RootID(node.Path))
	node.Name = strings.TrimSuffix(node.Name, unavailableSuffix)
}

// pruneExcluded applies the scan excludes in place, keeping the root order
// that finish and sortTree would lose.
func (w *workspace) pruneExcluded() {
	var walk func([]*fileNode) []*fileNode
	walk = func(nodes []*fileNode) []*fileNode {
		kept := nodes[:0]
		for _, n := range nodes {
			if w.scanFilter.excludedByScan(w.relInRoot(n.Path), n.Dir) {
				continue
			}
			n.Children = walk(n.Children)
			kept = append(kept, n)
		}
		return kept
	}
	for _, root := range w.Tree {
		root.Children = walk(root.Children)
	}
	kept := w.Files[:0]
	for _, meta := range w.Files {
		if w.scanFilter.excludedByScan(w.relInRoot(meta.Path), false) {
			delete(w.ByPath, meta.Path)
			continue
		}
		kept = append(kept, meta)
	}
	w.Files = kept
}

func sortFiles(files []*fileMeta) {
	sort.Slice(files, func(i, j int) bool {
		return strings.ToLower(files[i].Path) < strings.ToLower(files[j].Path)
	})
}
