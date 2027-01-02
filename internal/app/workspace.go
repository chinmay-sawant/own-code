package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"

	owncode "github.com/chinmay-sawant/own-code"
)

const (
	tabWidth            = 4
	tabSpaces           = "    "
	maxFileBytes        = 512 << 10
	maxEditableBytes    = 4 << 20
	maxLargeFileBytes   = 50 << 20
	maxImageBytes       = 32 << 20
	maxFileLines        = 20000
	maxEditableLines    = 100000
	maxLineKB           = 32
	maxLineBytes        = maxLineKB * byteKB
	MaxWorkspaceFiles   = 10000
	maxIgnoredDirs      = 200
	maxIgnoreCandidates = 5000
	maxTreeDepth        = 12
	maxFileBytesKB      = maxFileBytes >> 10
	maxEditableBytesMB  = maxEditableBytes >> 20
	maxLargeFileBytesMB = maxLargeFileBytes >> 20
	byteKB              = 1 << 10
	byteMB              = 1 << 20
)

var errBinaryFile = errors.New("binary file")

// fileMeta is one file the explorer found. The viewer reads the bytes only
// when the file opens.
type fileMeta struct {
	Path     string
	Name     string
	Dir      string
	Size     int64
	Lang     string
	Big      bool
	Large    bool
	TooLarge bool
	Ignored  bool
	Lines    int
	Encoding string
	EOL      string
	Indent   string
}

// fileNode is one directory or file in the tree.
type fileNode struct {
	Path    string
	Name    string
	Dir     bool
	Ignored bool
	Loaded  bool
	// Loading marks an in-flight async expand. LoadErr carries the last
	// async failure for the retry row. More counts children hidden by
	// dirChildCap. All three are transient render state, not scan state.
	Loading  bool
	LoadErr  string
	More     int
	Meta     *fileMeta
	Children []*fileNode
}

// workspace is a scanned directory, either the embedded sample or a real
// directory passed with -root.
type workspace struct {
	history   *fileHistory
	undo      *persistUndo
	Root      string
	Sample    bool
	Lazy      bool
	Files     []*fileMeta
	ByPath    map[string]*fileMeta
	Tree      []*fileNode
	Bytes     int64
	Truncated bool
	// Limit is the file cap the scan ran under, so the UI can name it.
	Limit int
	// TruncatedNote explains a stopped scan. It is empty when the whole
	// workspace was scanned.
	TruncatedNote string
	// ScanMillis is how long the walk took, in milliseconds.
	ScanMillis int64

	ignored map[string]bool
	// scanFilter is the compiled custom-excludes snapshot. Hard skips
	// (skipDir, symlinks, depth, binary) always run first and win; this
	// adds the user scan layer. loadNode and walkIgnoredDir consult it so
	// lazy expansion respects excludes; search consults it separately.
	scanFilter *scanExcludes
	// multi is set for a multi-root composite (workspace_multi.go).
	multi *compositeState
}

// loadSampleWorkspace scans the embedded demo project.
func loadSampleWorkspace() (*workspace, error) {
	sub, err := fs.Sub(owncode.SampleFiles, "testdata/sample")
	if err != nil {
		return nil, fmt.Errorf("sample workspace: %w", err)
	}

	w := &workspace{Root: "sample", Sample: true, ByPath: map[string]*fileMeta{}}
	started := time.Now()

	err = fs.WalkDir(sub, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if path == "." {
			return nil
		}

		name := entry.Name()
		if entry.IsDir() {
			if skipDir(name) || strings.Count(path, "/") >= maxTreeDepth {
				return fs.SkipDir
			}

			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return nil //nolint:nilerr // one unreadable entry must not hide the workspace
		}

		w.addFile(path, name, info.Size())

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("sample workspace: %w", err)
	}

	w.ScanMillis = time.Since(started).Milliseconds()
	w.finish()

	return w, nil
}

// loadDiskWorkspace scans a real directory for the -root flag.
func loadDiskWorkspace(root string) (*workspace, error) {
	return loadDiskWorkspaceWithLimit(root, MaxWorkspaceFiles)
}

// loadDiskWorkspaceWithLimitExcludes scans with a custom-excludes filter.
// A nil filter scans exactly like loadDiskWorkspaceWithLimit. When the
// filter disables gitignore integration, git calls are skipped.
func loadDiskWorkspaceWithLimitExcludes(root string, limit int, filter *scanExcludes) (*workspace, error) {
	return loadDiskWorkspaceInner(root, limit, filter)
}

func loadDiskWorkspaceWithLimitProgress(ctx context.Context, root string, limit int, filter *scanExcludes, progress func(files int)) (*workspace, error) {
	return loadDiskWorkspaceInnerContext(ctx, root, limit, filter, progress)
}

// loadDiskWorkspaceWithLimit scans a real directory and stops before the file
// after limit. A limit of zero or less means MaxWorkspaceFiles.
func loadDiskWorkspaceWithLimit(root string, limit int) (*workspace, error) {
	return loadDiskWorkspaceInner(root, limit, nil)
}

// loadDiskWorkspaceLazy reads only the immediate entries of root for on-demand expansion.
func loadDiskWorkspaceLazy(root string) (*workspace, error) {
	return loadDiskWorkspaceLazyInner(root, nil)
}

func resolveWorkspaceRoot(root string) (string, error) {
	trimmed := strings.TrimSpace(root)
	if target, sub, ok := remote.ParseSSHPath(trimmed); ok {
		if sub == "/" {
			return "", fmt.Errorf("workspace %s: pick a folder inside the SSH host", root)
		}
		if !remote.SSHEnabled() {
			return "", fmt.Errorf("workspace %s: ssh remote routing is disabled", root)
		}
		if _, err := remote.ConnectSSH(target); err != nil {
			return "", fmt.Errorf("workspace %s: %w", root, err)
		}
		return "ssh://" + target + sub, nil
	}
	if hasSSHScheme(trimmed) {
		return "", fmt.Errorf("invalid ssh workspace path %q", root)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	return diskCase(abs), nil
}

// diskCase returns path spelled the way the disk stores it. Windows opens
// "C:\Users\Me" and "C:\Users\me" alike, but gopls refuses the wrong one.
func diskCase(path string) string {
	// Only a change of case is taken: a symlinked folder keeps its own name.
	if real, err := filepath.EvalSymlinks(path); err == nil && strings.EqualFold(real, path) {
		return real
	}
	return path
}

func joinWorkspacePath(root, rel string) string {
	if target, sub, ok := remote.ParseSSHPath(root); ok {
		slashRel := strings.TrimLeft(filepath.ToSlash(rel), "/")
		if slashRel == "" || slashRel == "." {
			return "ssh://" + target + sub
		}
		if sub == "/" {
			return "ssh://" + target + "/" + pathpkg.Clean(slashRel)
		}
		return "ssh://" + target + pathpkg.Clean(sub+"/"+slashRel)
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

func relWorkspacePath(root, full string) (string, error) {
	if target, sub, ok := remote.ParseSSHPath(root); ok {
		ft, fsub, fok := remote.ParseSSHPath(full)
		if !fok || ft != target {
			return "", fmt.Errorf("path %q outside workspace %q", full, root)
		}
		if fsub == sub {
			return ".", nil
		}
		prefix := strings.TrimRight(sub, "/") + "/"
		if !strings.HasPrefix(fsub, prefix) {
			return "", fmt.Errorf("path %q outside workspace %q", full, root)
		}
		return strings.TrimPrefix(fsub, prefix), nil
	}
	return filepath.Rel(root, full)
}

func walkWorkspaceDir(root string, fn fs.WalkDirFunc) error {
	if !remote.IsSSHPath(root) {
		return remote.WalkDir(root, fn)
	}
	info, err := remote.Lstat(root)
	if err != nil {
		err = fn(root, nil, err)
	} else {
		err = walkSSHTree(root, fs.FileInfoToDirEntry(info), fn)
	}
	if errors.Is(err, fs.SkipDir) || errors.Is(err, fs.SkipAll) {
		return nil
	}
	return err
}

func walkSSHTree(cur string, d fs.DirEntry, fn fs.WalkDirFunc) error {
	if err := fn(cur, d, nil); err != nil || !d.IsDir() {
		if errors.Is(err, fs.SkipDir) && d.IsDir() {
			err = nil
		}
		return err
	}
	ents, err := remote.ReadDir(cur)
	if err != nil {
		err = fn(cur, d, err)
		if err != nil {
			if errors.Is(err, fs.SkipDir) {
				err = nil
			}
			return err
		}
	}
	for _, e := range ents {
		if err := walkSSHTree(joinWorkspacePath(cur, e.Name()), e, fn); err != nil {
			if errors.Is(err, fs.SkipDir) {
				break
			}
			return err
		}
	}
	return nil
}

func loadDiskWorkspaceLazyInner(root string, filter *scanExcludes) (*workspace, error) {
	if isWorkspaceFile(root) {
		return loadCompositeWorkspace(root, filter)
	}
	abs, err := resolveWorkspaceRoot(root)
	if err != nil {
		return nil, fmt.Errorf("workspace path: %w", err)
	}

	info, err := remote.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", abs, err)
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("workspace %s is not a directory", abs)
	}

	w := &workspace{
		Root:       abs,
		Lazy:       true,
		ByPath:     map[string]*fileMeta{},
		scanFilter: filter,
	}
	started := time.Now()

	if filter == nil || filter.useGitignore {
		w.ignored = loadIgnoredPaths(abs)
	}

	entries, err := remote.ReadDir(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", abs, err)
	}

	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			if skipDir(name) {
				continue
			}
			// Custom scan excludes hide the dir row entirely.
			if filter != nil && filter.excludedByScan(name, true) {
				continue
			}
			dirs = append(dirs, name)
			node := &fileNode{
				Path:    name,
				Name:    name,
				Dir:     true,
				Loaded:  false,
				Ignored: pathIgnored(w.ignored, name),
			}
			w.Tree = append(w.Tree, node)
		} else {
			if strings.HasPrefix(name, ".") && name != ".gitignore" && name != ".env.example" {
				continue
			}
			if skipExt(name) {
				continue
			}
			if filter != nil && filter.excludedByScan(name, false) {
				continue
			}
			entryInfo, err := entry.Info()
			if err != nil || entryInfo.Mode()&os.ModeSymlink != 0 {
				continue
			}
			w.addFile(name, name, entryInfo.Size())
			meta := w.ByPath[name]
			if pathIgnored(w.ignored, name) {
				meta.Ignored = true
			}
			node := &fileNode{
				Path:    name,
				Name:    name,
				Dir:     false,
				Loaded:  true,
				Ignored: pathIgnored(w.ignored, name),
				Meta:    meta,
			}
			w.Tree = append(w.Tree, node)
		}
	}

	for path := range loadIgnoredDirsFiltered(abs, dirs, filter) {
		if w.ignored == nil {
			w.ignored = map[string]bool{}
		}
		w.ignored[path] = true
	}
	if len(w.ignored) > 0 {
		w.markIgnored(w.ignored)
	}

	sort.Slice(w.Files, func(i, j int) bool {
		return strings.ToLower(w.Files[i].Path) < strings.ToLower(w.Files[j].Path)
	})
	sortTree(w.Tree)

	w.ScanMillis = time.Since(started).Milliseconds()
	return w, nil
}

// loadDiskWorkspaceInner body: see the wrappers above. Custom scan
// excludes hide files and pruned dirs at walk time; hard skips always win.
func loadDiskWorkspaceInner(root string, limit int, filter *scanExcludes) (*workspace, error) {
	return loadDiskWorkspaceInnerContext(context.Background(), root, limit, filter, nil)
}

func loadDiskWorkspaceInnerContext(ctx context.Context, root string, limit int, filter *scanExcludes, progress func(files int)) (*workspace, error) {
	// A composite is always lazy, so the file limit does not apply.
	if isWorkspaceFile(root) {
		return loadCompositeWorkspace(root, filter)
	}
	if limit <= 0 {
		limit = MaxWorkspaceFiles
	}

	abs, err := resolveWorkspaceRoot(root)
	if err != nil {
		return nil, fmt.Errorf("workspace path: %w", err)
	}

	info, err := remote.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", abs, err)
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("workspace %s is not a directory", abs)
	}

	w := &workspace{Root: abs, ByPath: map[string]*fileMeta{}, Limit: limit, scanFilter: filter}
	dirs := make([]string, 0, maxIgnoreCandidates)
	started := time.Now()

	err = walkWorkspaceDir(abs, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}

			return nil //nolint:nilerr // keep scanning around one unreadable entry
		}

		if path == abs {
			return nil
		}

		rel, err := relWorkspacePath(abs, path)
		if err != nil {
			return nil //nolint:nilerr // a path outside the root is not listed
		}

		rel = filepath.ToSlash(rel)
		name := entry.Name()

		if entry.IsDir() {
			if len(dirs) < maxIgnoreCandidates {
				dirs = append(dirs, rel)
			}

			if skipDir(name) || strings.Count(rel, "/") >= maxTreeDepth {
				return fs.SkipDir
			}
			// Custom scan excludes prune the walk: an excluded dir is
			// never entered and never reaches Files/Tree except by
			// explicit open. Invalid patterns never abort the scan;
			// they were dropped at compile time.
			if filter != nil && filter.excludedByScan(rel, true) {
				return fs.SkipDir
			}

			return nil
		}

		if strings.HasPrefix(name, ".") && name != ".gitignore" && name != ".env.example" {
			return nil
		}

		if skipExt(name) {
			return nil
		}

		if filter != nil && filter.excludedByScan(rel, false) {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return nil //nolint:nilerr // one unreadable entry must not hide the workspace
		}

		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}

		// Stop before adding the file that trips the limit, so a scan that
		// ends exactly at the limit is not reported as truncated.
		if len(w.Files) >= limit {
			w.Truncated = true
			w.TruncatedNote = truncatedNote(limit)

			return fs.SkipAll
		}

		w.addFile(rel, name, info.Size())
		if progress != nil && len(w.Files)%32 == 0 {
			progress(len(w.Files))
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", abs, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if progress != nil {
		progress(len(w.Files))
	}

	w.ScanMillis = time.Since(started).Milliseconds()
	w.finish()

	// useGitignore=false skips git entirely (offline/fast); otherwise the
	// dimmed/expandable gitignored rows are layered under custom excludes.
	var ignored map[string]bool
	if filter == nil || filter.useGitignore {
		ignored = loadIgnoredPaths(abs)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for path := range loadIgnoredDirs(abs, dirs) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if ignored == nil {
				ignored = map[string]bool{}
			}

			ignored[path] = true
		}
	}

	if len(ignored) > 0 {
		w.scanIgnoredDirs(abs, ignored)
		w.finish()
		w.markIgnored(ignored)
	}

	return w, nil
}

// scanIgnoredDirs descends into ignored directories the main pass skipped
// (such as dist or temp) and adds their files, so an ignored folder expands
// like a normal one. Every file is listed, dotfiles and binaries included;
// symlinks stay out, and the walk stops at the file budget. Version-control metadata (.git, .hg, .svn) is never descended into.
// A directory with no files adds nothing here, so addIgnoredDirs
// still keeps one placeholder row for it.
func (w *workspace) scanIgnoredDirs(root string, ignored map[string]bool) {
	if len(ignored) == 0 {
		return
	}

	if len(w.Files) >= w.Limit {
		w.Truncated = true
		w.TruncatedNote = truncatedNote(w.Limit)

		return
	}

	existing := treeNodePaths(w.Tree)

	paths := make([]string, 0, len(ignored))
	for path := range ignored {
		paths = append(paths, path)
	}

	sort.Slice(paths, func(i, j int) bool {
		di := strings.Count(paths[i], "/")
		dj := strings.Count(paths[j], "/")

		if di != dj {
			return di < dj
		}

		return paths[i] < paths[j]
	})

	var walked []string

	for _, path := range paths {
		if existing[path] {
			continue
		}

		covered := false

		for _, parent := range walked {
			if path == parent || strings.HasPrefix(path, parent+"/") {
				covered = true

				break
			}
		}

		if covered {
			continue
		}

		info, err := remote.Stat(joinWorkspacePath(root, path))
		if err != nil || !info.IsDir() {
			continue
		}

		// Custom scan excludes hide entirely: an excluded dir is never
		// expanded, even when gitignore would keep it dimmed.
		if w.scanFilter != nil && w.scanFilter.excludedByScan(path, true) {
			continue
		}

		w.walkIgnoredDir(root, path)
		walked = append(walked, path)

		if w.Truncated {
			return
		}
	}
}

// walkIgnoredDir adds the files under one ignored directory. The
// whole subtree is git ignored, so every subdirectory is descended into; only
// version-control metadata and the depth cap stop the descent.
func (w *workspace) walkIgnoredDir(root, dir string) {
	base := joinWorkspacePath(root, dir)

	_ = walkWorkspaceDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}

			return nil //nolint:nilerr // keep scanning around one unreadable entry
		}

		if path == base {
			return nil
		}

		rel, err := relWorkspacePath(root, path)
		if err != nil {
			return nil //nolint:nilerr // a path outside the root is not listed
		}

		rel = filepath.ToSlash(rel)
		name := entry.Name()

		if entry.IsDir() {
			switch name {
			case ".git", ".hg", ".svn":
				return fs.SkipDir
			}

			if strings.Count(rel, "/") >= maxTreeDepth {
				return fs.SkipDir
			}
			// Custom scan excludes win over gitignore expansion: an
			// excluded dir under an ignored parent stays hidden.
			if w.scanFilter != nil && w.scanFilter.excludedByScan(rel, true) {
				return fs.SkipDir
			}

			return nil
		}

		if w.scanFilter != nil && w.scanFilter.excludedByScan(rel, false) {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return nil //nolint:nilerr // one unreadable entry must not hide the workspace
		}

		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}

		// Stop before adding the file that trips the limit, so a scan that
		// ends exactly at the limit is not reported as truncated.
		if len(w.Files) >= w.Limit {
			w.Truncated = true
			w.TruncatedNote = truncatedNote(w.Limit)

			return fs.SkipAll
		}

		w.addFile(rel, name, info.Size())

		return nil
	})
}

// loadIgnoredDirs asks git which scanned directories match .gitignore. One
// check-ignore call covers skipped folders, empty folders, and folders whose
// files git does not list because they have no content.
func loadIgnoredDirs(root string, dirs []string) map[string]bool {
	if len(dirs) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()

	input := strings.Join(dirs, "\x00") + "\x00"
	raw, err := gitBytesStdin(ctx, root, input, "check-ignore", "--no-index", "--stdin", "-z")
	if err != nil {
		return nil
	}

	ignored := map[string]bool{}
	for _, path := range strings.Split(string(raw), "\x00") {
		path = strings.TrimSpace(path)
		path = strings.TrimSuffix(path, "/")
		if path != "" {
			ignored[path] = true
		}
	}

	return ignored
}

// loadIgnoredDirsFiltered skips git entirely when the filter disables
// gitignore integration (offline/fast); otherwise it delegates.
func loadIgnoredDirsFiltered(root string, dirs []string, filter *scanExcludes) map[string]bool {
	if filter != nil && !filter.useGitignore {
		return nil
	}
	return loadIgnoredDirs(root, dirs)
}

// applyScanExcludesToWorkspace attaches the app's compiled excludes to the
// workspace and post-filters files scanned before the settings loaded.
// Walk-time pruning covers new scans; this covers the startup scan that
// ran before EnableSession.
func (a *App) applyScanExcludesToWorkspace() {
	if a.ws == nil {
		return
	}
	a.ws.scanFilter = a.scanFilter
	a.scanHidden = a.countScanHidden(a.settings.Excludes.Scan)
	a.ws.applyScanFilter()
}

// setScanExcludes installs one excludes block: it updates the stored
// settings, recompiles, refilters the workspace in place, and persists.
func (a *App) setScanExcludes(e excludeSettings) {
	e.Scan = cleanGlobList(e.Scan)
	e.Search = cleanGlobList(e.Search)
	a.settings.Excludes = e
	a.scanFilter = compileScanExcludes(e)
	a.applyScanExcludesToWorkspace()
	a.persistSettings()
}

// applyScanFilter drops custom-scan-excluded files from Files/ByPath and
// rebuilds the tree. Invalid patterns were dropped at compile time, so
// this never aborts: worst case it removes nothing.
func (w *workspace) applyScanFilter() {
	filter := w.scanFilter
	if w == nil || filter == nil || filter.scan == nil {
		return
	}
	if w.composite() {
		w.pruneExcluded()
		return
	}
	kept := w.Files[:0]
	for _, meta := range w.Files {
		if meta == nil {
			continue
		}
		if filter.excludedByScan(meta.Path, false) {
			delete(w.ByPath, meta.Path)
			continue
		}
		kept = append(kept, meta)
	}
	w.Files = kept
	w.finish()
	if len(w.ignored) > 0 {
		w.markIgnored(w.ignored)
	}
}

// loadIgnoredPaths reads the paths git says are ignored. A directory entry is
// returned without its trailing slash, so a parent match covers its children.
// A non-repository or a failed git call yields nil and the tree stays as it is.
func loadIgnoredPaths(root string) map[string]bool {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()

	raw, err := gitBytes(ctx, root, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil
	}

	ignored := map[string]bool{}

	for _, path := range strings.Split(string(raw), "\x00") {
		path = strings.TrimSpace(path)
		path = strings.TrimSuffix(path, "/")
		if path != "" {
			ignored[path] = true
		}
	}

	return ignored
}

// markIgnored sets the ignored flag on file metadata and every tree node whose
// path is listed or sits under a listed directory. Skipped directories that
// git ignores are added as dim, empty rows so they stay visible.
func (w *workspace) markIgnored(ignored map[string]bool) {
	for _, meta := range w.Files {
		meta.Ignored = pathIgnored(ignored, meta.Path)
	}

	markTreeIgnored(w.Tree, ignored)
	w.addIgnoredDirs(ignored)
}

func markTreeIgnored(nodes []*fileNode, ignored map[string]bool) {
	for _, node := range nodes {
		node.Ignored = pathIgnored(ignored, node.Path)
		markTreeIgnored(node.Children, ignored)
	}
}

// addIgnoredDirs adds an empty row for an ignored directory with no scannable
// content, such as an empty folder or one whose files are all filtered out.
// Directories whose contents were scanned already have tree nodes and are left
// alone, so they expand like normal folders.
func (w *workspace) addIgnoredDirs(ignored map[string]bool) {
	if w.Sample || len(ignored) == 0 {
		return
	}

	paths := make([]string, 0, len(ignored))

	for path := range ignored {
		paths = append(paths, path)
	}

	sort.Slice(paths, func(i, j int) bool {
		di := strings.Count(paths[i], "/")
		dj := strings.Count(paths[j], "/")

		if di != dj {
			return di < dj
		}

		return paths[i] < paths[j]
	})

	existing := treeNodePaths(w.Tree)
	root := &fileNode{Dir: true, Children: w.Tree}
	added := 0

	for _, path := range paths {
		if added >= maxIgnoredDirs {
			break
		}

		if existing[path] {
			continue
		}

		info, err := remote.Stat(joinWorkspacePath(w.Root, path))
		if err != nil || !info.IsDir() {
			continue
		}

		parent := ensureTreeNode(root, dirName(path), existing, ignored)
		if parent == nil {
			continue
		}

		node := &fileNode{Path: path, Name: baseName(path), Dir: true, Ignored: true}
		parent.Children = append(parent.Children, node)
		existing[path] = true
		added++
	}

	if added > 0 {
		sortTree(root.Children)
		w.Tree = root.Children
	}
}

// ensureTreeNode finds or creates a directory below root.
func ensureTreeNode(root *fileNode, path string, existing map[string]bool, ignored map[string]bool) *fileNode {
	if path == "" || path == "." {
		return root
	}

	if node := findTreeNode(root.Children, path); node != nil {
		return node
	}

	parent := ensureTreeNode(root, dirName(path), existing, ignored)
	if parent == nil {
		return nil
	}

	node := &fileNode{Path: path, Name: baseName(path), Dir: true, Ignored: ignored[path]}
	parent.Children = append(parent.Children, node)
	existing[path] = true

	return node
}

func findTreeNode(nodes []*fileNode, path string) *fileNode {
	for _, node := range nodes {
		if node.Path == path {
			return node
		}

		if node.Dir && strings.HasPrefix(path, node.Path+"/") {
			if found := findTreeNode(node.Children, path); found != nil {
				return found
			}
		}
	}

	return nil
}

func treeNodePaths(nodes []*fileNode) map[string]bool {
	out := map[string]bool{}
	var walk func([]*fileNode)

	walk = func(list []*fileNode) {
		for _, node := range list {
			out[node.Path] = true
			walk(node.Children)
		}
	}

	walk(nodes)

	return out
}

// pathIgnored walks the parent chain so a listed ignored directory covers all
// of its children without a prefix scan over every pattern.
func pathIgnored(ignored map[string]bool, path string) bool {
	if ignored == nil || path == "" {
		return false
	}

	for {
		if ignored[path] {
			return true
		}

		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			return false
		}

		path = path[:i]
	}
}

// truncatedNote is the explanation shown when the scan stopped at its file
// limit. The wording is stable so the UI and tests read the same sentence.
func truncatedNote(limit int) string {
	return fmt.Sprintf(
		"Scan stopped at the limit of %d files. The explorer, quick open, and search only show the first %d files; raise the limit to scan the whole repository.",
		limit,
		limit,
	)
}

// ScanBudget is the short budget sentence for the explorer, or "" when the
// scan saw the whole workspace.
func (w *workspace) ScanBudget() string {
	if !w.Truncated {
		return ""
	}

	limit := w.Limit
	if limit <= 0 {
		limit = MaxWorkspaceFiles
	}

	return fmt.Sprintf("Showing the first %d files...", limit)
}

// addFile appends one scanned file.
func (w *workspace) addFile(path, name string, size int64) {
	dir := ""
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		dir = path[:i]
	}

	meta := &fileMeta{
		Path:     path,
		Name:     name,
		Dir:      dir,
		Size:     size,
		Lang:     languageOf(path),
		Big:      size > maxFileBytes,
		Large:    size > maxEditableBytes,
		TooLarge: size > maxLargeFileBytes,
	}

	w.Files = append(w.Files, meta)
	w.ByPath[path] = meta
	w.Bytes += size
}

// ensureFile registers a file into the workspace on demand using addFile if it
// exists on disk or in the sample, adding it to ByPath and Files, and returns its
// metadata. An absolute path registers as an external file in ByPath only.
func (w *workspace) ensureFile(path string) (*fileMeta, error) {
	if w == nil {
		return nil, errors.New("nil workspace")
	}
	if w.ByPath == nil {
		w.ByPath = map[string]*fileMeta{}
	}
	if meta := w.ByPath[path]; meta != nil {
		return meta, nil
	}

	if remote.IsSSHPath(path) {
		return w.ensureExternalFile(path)
	}

	clean := filepath.Clean(filepath.FromSlash(path))
	if filepath.IsAbs(clean) {
		return w.ensureExternalFile(clean)
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("path escapes workspace: %s", path)
	}
	if w.composite() {
		if _, _, _, ok := w.Locate(path); !ok {
			return nil, fmt.Errorf("path is not in a workspace folder: %s", path)
		}
	}

	name := filepath.Base(clean)
	var size int64

	if w.Sample {
		sub, err := fs.Sub(owncode.SampleFiles, "testdata/sample")
		if err != nil {
			return nil, err
		}
		info, err := fs.Stat(sub, filepath.ToSlash(clean))
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%s is a directory", path)
		}
		size = info.Size()
	} else {
		abs := w.Abs(filepath.ToSlash(clean))
		info, err := remote.Stat(abs)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%s is a directory", path)
		}
		size = info.Size()
	}

	normPath := filepath.ToSlash(clean)
	w.addFile(normPath, name, size)
	if normPath != path {
		w.ByPath[path] = w.ByPath[normPath]
	}
	if !w.Lazy && len(w.Tree) > 0 {
		w.finish()
	}

	return w.ByPath[normPath], nil
}

// ensureExternalFile registers one absolute file outside the scanned root. It
// lives in ByPath so tabs and the palette can read it, but it never joins the
// workspace Files list or tree.
func (w *workspace) ensureExternalFile(path string) (*fileMeta, error) {
	key := filepath.ToSlash(filepath.Clean(path))
	name := filepath.Base(path)
	dir := filepath.ToSlash(filepath.Dir(path))
	if target, sub, ok := remote.ParseSSHPath(path); ok {
		key = "ssh://" + target + sub
		name = pathpkg.Base(sub)
		dir = "ssh://" + target + pathpkg.Dir(sub)
	}
	if w.ByPath == nil {
		w.ByPath = map[string]*fileMeta{}
	}
	if meta := w.ByPath[key]; meta != nil {
		return meta, nil
	}

	info, err := remote.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}

	meta := &fileMeta{
		Path:     key,
		Name:     name,
		Dir:      dir,
		Size:     info.Size(),
		Lang:     languageOf(key),
		Big:      info.Size() > maxFileBytes,
		Large:    info.Size() > maxEditableBytes,
		TooLarge: info.Size() > maxLargeFileBytes,
	}
	w.ByPath[key] = meta

	return meta, nil
}

// finish sorts the files, builds the tree, and counts lines only for files
// small enough to open.
func (w *workspace) finish() {
	sort.Slice(w.Files, func(i, j int) bool {
		return strings.ToLower(w.Files[i].Path) < strings.ToLower(w.Files[j].Path)
	})

	root := &fileNode{Dir: true, Loaded: true}

	for _, meta := range w.Files {
		parts := strings.Split(meta.Path, "/")
		cur := root

		for i, part := range parts {
			child := findChild(cur.Children, part)
			if child == nil {
				path := strings.Join(parts[:i+1], "/")
				child = &fileNode{Path: path, Name: part, Dir: i < len(parts)-1, Loaded: true}
				cur.Children = append(cur.Children, child)
			}

			if i == len(parts)-1 {
				child.Meta = meta
			}

			cur = child
		}
	}

	sortTree(root.Children)
	w.Tree = root.Children
}

// loadChildren reads the immediate directory entries from disk for an unloaded folder.
func (n *fileNode) loadChildren(root string) error {
	if !n.Dir || n.Loaded {
		return nil
	}

	dir := joinWorkspacePath(root, n.Path)
	entries, err := remote.ReadDir(dir)
	if err != nil {
		n.Loaded = true
		return err
	}

	for _, entry := range entries {
		name := entry.Name()
		rel := childRelPath(n.Path, name)

		if entry.IsDir() {
			if !n.Ignored && skipDir(name) {
				continue
			}
			if strings.Count(rel, "/") >= maxTreeDepth {
				continue
			}
			child := findChild(n.Children, name)
			if child == nil {
				child = &fileNode{
					Path:    rel,
					Name:    name,
					Dir:     true,
					Loaded:  false,
					Ignored: n.Ignored,
				}
				n.Children = append(n.Children, child)
			}
		} else {
			if !n.Ignored && unlisted(name) {
				continue
			}
			info, err := entry.Info()
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			child := findChild(n.Children, name)
			if child == nil {
				child = &fileNode{
					Path:    rel,
					Name:    name,
					Dir:     false,
					Loaded:  true,
					Ignored: n.Ignored,
				}
				n.Children = append(n.Children, child)
			}
		}
	}

	sortTree(n.Children)
	n.Loaded = true
	return nil
}

// LoadChildren loads the immediate directory entries from disk for an unloaded folder.
func (n *fileNode) LoadChildren(root string) error {
	return n.loadChildren(root)
}

// childRelPath joins a parent relative path with a child name.
func childRelPath(parent, name string) string {
	if parent == "" || parent == "." {
		return name
	}
	return parent + "/" + name
}

// LoadDir loads the immediate entries for directory at path if not already loaded,
// populating tree node children, w.Files, and w.ByPath.
//
// Off-render-path: by-path opens and tests only. WalkTree and onToggleDir
// must enqueue through requestDirLoad instead of calling this inline, so the
// page loop never blocks on disk I/O.
func (w *workspace) LoadDir(path string) error {
	return w.loadDir(path)
}

func (w *workspace) loadDir(path string) error {
	if w.Sample || w.Root == "" {
		return nil
	}

	node := findTreeNode(w.Tree, path)
	if node == nil {
		parts := strings.Split(path, "/")
		cur := ""
		for _, part := range parts {
			if cur == "" {
				cur = part
			} else {
				cur = cur + "/" + part
			}
			n := findTreeNode(w.Tree, cur)
			if n != nil && n.Dir && !n.Loaded {
				if err := w.loadNode(n); err != nil {
					return err
				}
			}
		}
		node = findTreeNode(w.Tree, path)
	}

	if node == nil || !node.Dir || node.Loaded {
		return nil
	}

	return w.loadNode(node)
}

// loadNode reads the immediate entries of node from disk, populating its children
// and adding new files to w.Files and w.ByPath.
//
// Off-render-path: by-path opens and tests only. The render loop uses the
// async dir loader (requestDirLoad/receiveDirLoads/insertNodeChildren) so an
// expand never blocks on ReadDir.
func (w *workspace) loadNode(node *fileNode) error {
	if !node.Dir || node.Loaded {
		return nil
	}

	node.Loaded = true
	dir := w.Abs(node.Path)
	entries, err := remote.ReadDir(dir)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		name := entry.Name()
		rel := childRelPath(node.Path, name)

		if entry.IsDir() {
			if !node.Ignored && skipDir(name) {
				continue
			}
			if w.treeDepth(rel) >= maxTreeDepth {
				continue
			}
			// Custom scan excludes hide the dir row entirely, even on
			// lazy expansion.
			if w.scanFilter != nil && w.scanFilter.excludedByScan(w.relInRoot(rel), true) {
				continue
			}
			child := findChild(node.Children, name)
			if child == nil {
				child = &fileNode{
					Path:    rel,
					Name:    name,
					Dir:     true,
					Loaded:  false,
					Ignored: node.Ignored || pathIgnored(w.ignored, rel),
				}
				node.Children = append(node.Children, child)
			}
		} else {
			if !node.Ignored && unlisted(name) {
				continue
			}
			if w.scanFilter != nil && w.scanFilter.excludedByScan(w.relInRoot(rel), false) {
				continue
			}
			info, err := entry.Info()
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if w.ByPath[rel] == nil {
				w.addFile(rel, name, info.Size())
			}
			meta := w.ByPath[rel]
			if node.Ignored || pathIgnored(w.ignored, rel) {
				meta.Ignored = true
			}
			child := findChild(node.Children, name)
			if child == nil {
				child = &fileNode{
					Path:    rel,
					Name:    name,
					Dir:     false,
					Loaded:  true,
					Ignored: meta.Ignored,
					Meta:    meta,
				}
				node.Children = append(node.Children, child)
			} else {
				child.Meta = meta
				child.Ignored = meta.Ignored
			}
		}
	}

	sortTree(node.Children)
	sortFiles(w.Files)

	return nil
}

// ensureFileLoaded loads ancestor directories if needed so w.ByPath[path] is ready.
//
// Off-render-path: by-path opens only. Never call from walkTree/onToggleDir.
func (w *workspace) ensureFileLoaded(path string) {
	if w.Sample || w.Root == "" || remote.IsSSHPath(path) || filepath.IsAbs(filepath.FromSlash(path)) {
		return
	}
	dir := dirName(path)
	if dir != "" {
		_ = w.loadDir(dir)
	}
}

// findChild returns the child with a name.
func findChild(children []*fileNode, name string) *fileNode {
	for _, child := range children {
		if child.Name == name {
			return child
		}
	}

	return nil
}

// sortTree puts directories before files and sorts each group by name.
func sortTree(nodes []*fileNode) {
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Dir != nodes[j].Dir {
			return nodes[i].Dir
		}

		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})

	for _, node := range nodes {
		sortTree(node.Children)
	}
}

// skipDir reports whether a directory is outside the code view.
func skipDir(name string) bool {
	switch name {
	case ".git", ".hg", ".svn", ".cache", ".idea", ".next", ".nuxt", ".venv",
		"__pycache__", "build", "coverage", "dist", "node_modules", "target",
		"temp", "tmp", "vendor":
		return true
	}

	return strings.HasPrefix(name, ".") && name != ".github"
}

// unlisted reports whether a file is left out of the tree. Inside an ignored
// folder nothing is: the folder shows what is really on disk.
func unlisted(name string) bool {
	return strings.HasPrefix(name, ".") && name != ".gitignore" && name != ".env.example" || skipExt(name)
}

// skipExt reports whether a file is binary or an archive. Supported images
// (PNG, JPEG, GIF, SVG) are deliberately absent: they are scanned and opened
// as image documents instead of being rejected as binary files.
func skipExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".7z", ".a", ".apk", ".avi", ".bmp", ".bz2", ".class", ".db", ".dll",
		".dylib", ".exe", ".gz", ".ico", ".jar", ".m4a", ".mkv", ".mov", ".mp3",
		".mp4", ".o", ".ogg", ".otf", ".pdf", ".so", ".sqlite", ".tar", ".tgz",
		".ttf", ".wav", ".webm", ".webp", ".woff", ".woff2", ".xz", ".zip":
		return true
	}

	return false
}

// readDocLines reads one file as display lines up to maxLargeFileBytes (50 MB).
// Files over maxEditableBytes (4 MB) or maxEditableLines (100,000) open in
// read-only Large File Mode (largeReadOnly == true) without truncation.
func (w *workspace) readDocLines(path string) ([]string, map[int][]int, bool, bool, error) {
	meta := w.ByPath[path]
	if meta == nil {
		return nil, nil, false, false, fmt.Errorf("no file %s", path)
	}

	if meta.Size > maxLargeFileBytes {
		return nil, nil, false, false, fmt.Errorf("%s is larger than %d MB", path, maxLargeFileBytesMB)
	}

	raw, err := w.readFile(path)
	if err != nil {
		return nil, nil, false, false, err
	}

	if int64(len(raw)) > maxLargeFileBytes {
		return nil, nil, false, false, fmt.Errorf("%s is larger than %d MB", path, maxLargeFileBytesMB)
	}

	text, enc, eol, ok := decodeText(raw)
	if !ok {
		return nil, nil, false, false, errBinaryFile
	}

	text = strings.TrimSuffix(text, "\n")
	meta.Encoding, meta.EOL = enc, eol

	var lines []string
	if text != "" {
		lines = strings.Split(text, "\n")
	}

	largeReadOnly := int64(len(raw)) > maxEditableBytes || meta.Size > maxEditableBytes || len(lines) > maxEditableLines
	if largeReadOnly && len(lines) > 4096 {
		meta.Indent = detectIndent(lines[:4096])
	} else {
		meta.Indent = detectIndent(lines)
	}

	tabs := tabMapOf(lines)

	for i, line := range lines {
		lines[i] = expandTabs(line)
		if len(lines[i]) > maxLineBytes {
			return nil, nil, false, false, fmt.Errorf(
				"line %d is %s, over the %d KB line limit",
				i+1, humanSize(int64(len(lines[i]))), maxLineKB,
			)
		}
	}

	meta.Lines = len(lines)

	return lines, tabs, false, largeReadOnly, nil
}

// diskPath maps a workspace path to the filesystem path behind it. Absolute
// paths are external files and name themselves; relative paths stay under the
// scanned root.
func (w *workspace) diskPath(path string) (string, error) {
	if remote.IsSSHPath(path) {
		return path, nil
	}
	clean := filepath.Clean(filepath.FromSlash(path))
	if filepath.IsAbs(clean) {
		return clean, nil
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace: %s", path)
	}
	if w.composite() {
		// Locate sees the raw path: ".." must not cross into another root.
		if _, _, _, ok := w.Locate(path); !ok {
			return "", fmt.Errorf("path is not in a workspace folder: %s", path)
		}
		return w.Abs(path), nil
	}

	return joinWorkspacePath(w.Root, clean), nil
}

// readFile returns the bytes of one scanned file.
func (w *workspace) readFile(path string) ([]byte, error) {
	if remote.IsSSHPath(path) {
		return remote.ReadFile(path)
	}
	clean := filepath.Clean(filepath.FromSlash(path))
	if w.Sample && !filepath.IsAbs(clean) {
		sub, err := fs.Sub(owncode.SampleFiles, "testdata/sample")
		if err != nil {
			return nil, err
		}

		return fs.ReadFile(sub, path)
	}

	target, err := w.diskPath(path)
	if err != nil {
		return nil, err
	}

	return remote.ReadFile(target) //nolint:gosec // absolute paths are explicit external files; relative paths are checked against the scanned root above
}

// ReadFile returns the bytes of one workspace file, handling sample files automatically.
func (w *workspace) ReadFile(path string) ([]byte, error) {
	return w.readFile(path)
}

// isBinary reports whether the first block contains a NUL byte.
func isBinary(raw []byte) bool {
	const probe = 8192

	if len(raw) > probe {
		raw = raw[:probe]
	}

	for _, b := range raw {
		if b == 0 {
			return true
		}
	}

	return false
}

// fileDoc is one opened file: its lines, tokens, and outline. Image files
// carry Image instead of text lines.
type fileDoc struct {
	Path          string
	Lang          string
	ByteSize      int64
	Lines         []string
	Tokens        [][]segment
	Outline       []symbolRow
	Preview       []previewRow
	PreviewLine   []int
	Truncated     bool
	LargeReadOnly bool
	Binary        bool
	Err           string
	Encoding      string
	EOL           string
	Indent        string
	// Tabs maps a source line to the display columns where its tabs began
	// (tab_cells.go). Nil when the file has none or the lines were replaced.
	Tabs map[int][]int
	Wrap *wrapPlan
	// Folded maps a collapsed region's first line to its text, so an edit
	// can tell whether the fold still applies. Fold view state is cached
	// below and rebuilt when Lines or the fold set change.
	Folded       map[int]string
	foldGen      int
	foldView     *foldHidden
	foldViewGen  int
	regs         map[int]int
	regsKeyLines int
	regsKeyPtr   *string
	Syntax       *syntaxCache
	// ServerFolds are the regions a language server reported; they apply while
	// the line count is still serverFoldN (lsp_polish.go).
	ServerFolds map[int]int
	// mm caches the minimap density of the lines (minimap.go).
	mm          []minimapLine
	mmKeyLines  int
	mmKeyPtr    *string
	serverFoldN int
	Image       *imageDoc
}

// CanEdit reports whether the document can enter edit mode. Large read-only
// files (> 4 MB or > 100,000 lines) and truncated/binary/image/error docs
// cannot be edited.
func (d *fileDoc) CanEdit() bool {
	return d != nil && d.Err == "" && !d.Binary && d.Image == nil && !d.LargeReadOnly && !d.Truncated
}

// docRowSegments returns syntax segments for line, falling back to plain text
// when LargeReadOnly files skip syntax tokenization.
func docRowSegments(doc *fileDoc, line int) []segment {
	if doc == nil {
		return nil
	}

	if line >= 0 && line < len(doc.Tokens) {
		return doc.Tokens[line]
	}

	if line >= 0 && line < len(doc.Lines) {
		return []segment{{Text: doc.Lines[line], Class: classPlain}}
	}

	return nil
}

// tokenizeLines highlights lines using the document's incremental token cache.
func (d *fileDoc) tokenizeLines(lines []string) [][]segment {
	if d.Syntax == nil || d.Syntax.lang != d.Lang {
		d.Syntax = newSyntaxCache(d.Lang)
	}

	return d.Syntax.tokenize(lines)
}

// openDoc reads and tokenizes one file.
func (w *workspace) openDoc(path string) *fileDoc {
	if w.ByPath[path] == nil {
		w.ensureFileLoaded(path)
	}
	meta := w.ByPath[path]
	if meta == nil {
		return &fileDoc{Path: path, Err: "This file is not in the workspace."}
	}

	if !w.Sample || filepath.IsAbs(filepath.FromSlash(path)) {
		if target, err := w.diskPath(path); err == nil {
			if info, statErr := remote.Stat(target); statErr == nil {
				meta.Size = info.Size()
				meta.Big = meta.Size > maxFileBytes
				meta.Large = meta.Size > maxEditableBytes
				meta.TooLarge = meta.Size > maxLargeFileBytes
			}
		}
	}

	doc := &fileDoc{Path: path, Lang: meta.Lang, ByteSize: meta.Size}

	// Listed inside an ignored folder: say it is binary without reading it.
	if meta.Ignored && skipExt(path) {
		doc.Err, doc.Binary = errBinaryFile.Error(), true
		return doc
	}

	// Images bypass readLines: the text size cap and binary probe would
	// reject every valid encoded image.
	if isImagePath(path) {
		return w.openImageDoc(doc, path)
	}

	lines, tabs, truncated, largeReadOnly, err := w.readDocLines(path)
	if err != nil {
		doc.Err = err.Error()
		if errors.Is(err, errBinaryFile) {
			doc.Binary = true
		}

		return doc
	}

	doc.Lines = lines
	doc.Tabs = tabs
	doc.Truncated = truncated
	doc.LargeReadOnly = largeReadOnly
	doc.Encoding = meta.Encoding
	doc.EOL = meta.EOL
	doc.Indent = meta.Indent
	if !largeReadOnly {
		doc.Tokens = doc.tokenizeLines(lines)
		doc.Outline = outline(doc.Lang, lines)
	}

	return doc
}

// baseName returns the last path element.
func baseName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}

	return path
}

// dirName returns everything before the last slash.
func dirName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[:i]
	}

	return ""
}

// humanSize formats a byte count for the details panel.
func humanSize(size int64) string {
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/byteMB)
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/byteKB)
	default:
		return fmt.Sprintf("%d B", size)
	}
}
