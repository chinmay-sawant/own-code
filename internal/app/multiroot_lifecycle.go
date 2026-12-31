package app

// Opening, changing and saving a multi-root workspace.
//
// Private stores (drafts, undo, local history) of a composite are the stores of
// each member folder, exactly where opening that folder alone puts them, keyed
// by the folder-relative path. Nothing is migrated or copied when a folder
// joins, leaves, is renamed or reordered, and nothing lands in the project.
// Sessions are keyed by the manifest path.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

const (
	workspaceMode   = "workspace"
	workspacePrefix = "workspace-"
)

// multiLifecycle is the App's multi-root lifecycle state.
type multiLifecycle struct {
	// stage is the palette question being answered.
	stage string
	// away holds the tabs of unavailable roots, per group, so saving the
	// session does not forget them.
	away [2][]string
	// converting keeps shells running while a folder becomes a workspace.
	converting bool
}

// privateHome is where a folder's private stores live. ok is false when the
// folder cannot be read now or is not local; real and session are still the
// names it would use.
func privateHome(dir string) (real, session string, ok bool) {
	real, ok = dir, !remote.IsSSHPath(dir) && !remote.IsRemotePath(dir)
	if ok {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			real = r
		} else {
			ok = false
		}
	}
	session, err := defaultSessionPath(real)
	if err != nil {
		return real, "", false
	}
	return real, session, ok
}

func workspaceCommandCatalog() []paletteRow {
	row := func(verb, name, detail string) paletteRow {
		return paletteRow{Cmd: workspacePrefix + verb, Name: "Workspace: " + name, Dir: detail}
	}
	return []paletteRow{
		row("open", "Open Workspace…", "Open a "+multiroot.Suffix+" file"),
		row("add", "Add Folder…", "Show another folder beside this one"),
		row("remove", "Remove Folder…", "Take a folder out of the workspace; nothing is deleted"),
		row("up", "Move Folder Up…", "Reorder the workspace folders"),
		row("saveas", "Save Workspace As…", "Write the folder list to a new file"),
		row("recent", "Reopen Recent…", "Open a recent workspace or project"),
	}
}

// workspaceRows are the choices for the current question.
func (a *App) workspaceRows() []paletteRow {
	query := strings.TrimSpace(a.paletteQuery)
	stage := a.multiLife.stage
	var rows []paletteRow
	pick := func(i int, name, detail string) {
		rows = append(rows, paletteRow{Cmd: workspacePrefix + "pick:" + strconv.Itoa(i), Name: name, Dir: detail})
	}
	switch stage {
	case "open", "add", "saveas":
		verb := map[string]string{"open": "Open workspace file", "add": "Add folder", "saveas": "Save workspace as"}[stage]
		detail := "Type a path"
		if query != "" {
			detail = a.typedPath(query)
		}
		return []paletteRow{{Cmd: workspacePrefix + "go", Name: verb, Dir: detail}}
	case "remove", "up":
		for i, r := range a.ws.Roots() {
			if strings.Contains(strings.ToLower(r.Name+" "+r.Dir), strings.ToLower(query)) {
				pick(i, r.Name, r.Dir)
			}
		}
	case "recent":
		for i, root := range a.recentRoots {
			if strings.Contains(strings.ToLower(root), strings.ToLower(query)) {
				pick(i, recentName(root), root)
			}
		}
	}
	return rows
}

func recentName(root string) string {
	if multiroot.IsManifestPath(root) {
		base := filepath.Base(root)
		return base[:len(base)-len(multiroot.Suffix)] + " (workspace)"
	}
	return filepath.Base(root)
}

// typedPath resolves typed input: "~" is the home folder and a relative path
// starts beside the open folder or workspace file.
func (a *App) typedPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || remote.IsSSHPath(raw) {
		return raw
	}
	home, _ := os.UserHomeDir()
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		return filepath.Join(home, strings.TrimPrefix(raw, "~"))
	}
	p := filepath.FromSlash(raw)
	if !filepath.IsAbs(p) {
		base := home
		if !a.ws.Sample {
			base = filepath.Dir(a.ws.Root)
		}
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

func (a *App) workspaceNotice(ctx context.Context, kind, msg string) error {
	a.showToast(kind, "Workspace", msg)
	a.refresh()
	return a.page.Redraw(ctx)
}

func (a *App) workspaceAsk(ctx context.Context, stage string) error {
	a.resetPalette()
	a.showPalette(workspaceMode)
	a.multiLife.stage = stage
	a.paletteNote, a.paletteBusy = "", false
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		return err
	}
	return a.focusAfterLayout(ctx, "palette")
}

// workspaceCommand runs one "workspace-" palette command.
func (a *App) workspaceCommand(ctx context.Context, cmd string) error {
	cmd = strings.TrimPrefix(cmd, workspacePrefix)
	switch cmd {
	case "open", "add", "saveas", "recent":
		return a.workspaceAsk(ctx, cmd)
	case "remove", "up":
		if !a.ws.composite() {
			return a.workspaceNotice(ctx, "info", "Only one folder is open.")
		}
		return a.workspaceAsk(ctx, cmd)
	}
	if !a.paletteOpen || a.paletteMode != workspaceMode {
		return nil
	}
	stage, query := a.multiLife.stage, strings.TrimSpace(a.paletteQuery)
	index := -1
	if n, ok := strings.CutPrefix(cmd, "pick:"); ok {
		index, _ = strconv.Atoi(n)
	} else if query == "" {
		return nil
	}
	a.resetPalette()
	_ = a.page.Form().Focus(ctx, "")
	var err error
	switch {
	case stage == "open":
		err = a.openWorkspaceFile(ctx, a.typedPath(query))
	case stage == "add":
		err = a.addFolder(ctx, a.typedPath(query))
	case stage == "saveas":
		err = a.saveWorkspaceAs(ctx, a.typedPath(query))
	case stage == "recent" && index >= 0 && index < len(a.recentRoots):
		err = a.switchProject(ctx, a.recentRoots[index])
	case index >= 0 && index < len(a.ws.Roots()):
		id := a.ws.Roots()[index].ID
		if stage == "up" {
			err = a.moveFolderUp(ctx, id)
		} else {
			err = a.removeFolder(ctx, id)
		}
	}
	if err != nil {
		return a.workspaceNotice(ctx, "error", err.Error())
	}
	a.refresh()
	return a.page.Redraw(ctx)
}

func (a *App) openWorkspaceFile(ctx context.Context, path string) error {
	if !isWorkspaceFile(path) {
		return fmt.Errorf("not a workspace file (%s): %s", multiroot.Suffix, path)
	}
	return a.switchProject(ctx, path)
}

// folderList is the open workspace as manifest folders.
func (a *App) folderList() []multiroot.Folder {
	var out []multiroot.Folder
	for _, r := range a.ws.Roots() {
		f := multiroot.Folder{ID: r.ID, Name: strings.TrimSuffix(r.Name, unavailableSuffix), Path: r.Dir}
		if !a.ws.composite() {
			f.ID = multiroot.NewID(f.Name, nil)
		}
		out = append(out, f)
	}
	return out
}

// untitledWorkspace names the private file of a workspace not saved yet.
func untitledWorkspace() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "ownframe", "code-view", "workspaces")
	if err := os.MkdirAll(dir, sessionDirMode); err != nil {
		return "", err
	}
	return filepath.Join(dir, "untitled-"+strings.ToLower(rand.Text()[:6])+multiroot.Suffix), nil
}

func (a *App) addFolder(ctx context.Context, dir string) error {
	if a.ws.Sample {
		return errors.New("open a folder first")
	}
	if blockedProjectRoot(dir) {
		return errors.New("drive roots can't be added; pick a folder inside it")
	}
	if a.ensureSSHHost(dir) {
		return nil
	}
	if info, err := remote.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("folder not found: %s", dir)
	}
	folders := a.folderList()
	taken := map[multiroot.RootID]bool{}
	for _, f := range folders {
		taken[f.ID] = true
	}
	name := baseName(dir)
	folders = append(folders, multiroot.Folder{ID: multiroot.NewID(name, taken), Name: name, Path: dir})
	roots := multiroot.NewRegistry(folders).Roots()
	if roots[len(roots)-1].Duplicate != "" {
		return errors.New("that folder is already in the workspace")
	}
	if a.ws.composite() {
		return a.applyFolders(ctx, a.ws.Root, folders, "")
	}
	manifest, err := untitledWorkspace()
	if err != nil {
		return err
	}
	return a.becomeWorkspace(ctx, manifest, folders)
}

func (a *App) saveWorkspaceAs(ctx context.Context, path string) error {
	if a.ws.Sample {
		return errors.New("open a folder first")
	}
	if remote.IsSSHPath(path) {
		return errors.New("a workspace file must be saved on this computer")
	}
	if !multiroot.IsManifestPath(path) {
		path += multiroot.Suffix
	}
	if _, err := os.Lstat(path); err == nil && path != a.ws.Root {
		return fmt.Errorf("file already exists: %s", path)
	}
	var err error
	if a.ws.composite() {
		err = a.applyFolders(ctx, path, a.folderList(), "")
	} else {
		err = a.becomeWorkspace(ctx, path, a.folderList())
	}
	if err == nil && a.ws.Root == path {
		a.showToast("success", "Workspace saved", path)
	}
	return err
}

func (a *App) moveFolderUp(ctx context.Context, id multiroot.RootID) error {
	folders := a.folderList()
	i := slices.IndexFunc(folders, func(f multiroot.Folder) bool { return f.ID == id })
	if i < 1 {
		return nil
	}
	folders[i-1], folders[i] = folders[i], folders[i-1]
	return a.applyFolders(ctx, a.ws.Root, folders, "")
}

// removeFolder asks Save, Don't Save or Cancel for the folder's unsaved files
// first. A failed save leaves the dialog up and the folder attached.
func (a *App) removeFolder(ctx context.Context, id multiroot.RootID) error {
	if !a.ws.composite() || len(a.ws.Roots()) < 2 {
		return errors.New("a workspace needs at least one folder")
	}
	under := func(path string) bool { return path == string(id) || strings.HasPrefix(path, string(id)+"/") }
	again := func(ctx context.Context) error {
		if err := a.removeFolder(ctx, id); err != nil {
			a.showToast("error", "Folder not removed", err.Error())
			a.refresh()
		}
		return nil
	}
	a.finishEdit()
	if a.mergeOpen && under(a.mergePath) {
		if a.requestMergeLeave(again) {
			return nil
		}
		a.closeMergeEditor()
	}
	var pending []tabRef
	for path := range a.dirty {
		if under(path) {
			pending = append(pending, tabRef{Path: path})
		}
	}
	if a.gateUnsavedDirty(pending, again) {
		return nil
	}
	folders := slices.DeleteFunc(a.folderList(), func(f multiroot.Folder) bool { return f.ID == id })
	return a.applyFolders(ctx, a.ws.Root, folders, id)
}

// applyFolders saves the folder list to manifest and swaps the composite in
// place: tabs, buffers, undo and shells stay. Nothing is cancelled or closed
// unless the save succeeded. removed names the folder being taken out.
func (a *App) applyFolders(ctx context.Context, manifest string, folders []multiroot.Folder, removed multiroot.RootID) error {
	a.flushUndo()
	if removed != "" {
		for path := range a.undoPark.byPath {
			if strings.HasPrefix(path, string(removed)+"/") {
				a.checkpointUndo(path)
			}
		}
	}
	old := a.ws
	if err := multiroot.Save(manifest, multiroot.Manifest{Folders: folders}); err != nil {
		return err
	}
	next, delta, err := rescanDiskWorkspace(manifest, old, a.scanLimit)
	if err != nil {
		return err
	}
	had := map[multiroot.RootID]bool{}
	for _, r := range old.Roots() {
		had[r.ID] = true
	}

	a.StopWatcher()
	a.stopDirLoader()
	a.cancelAutoSave()
	a.resetWorkspaceSearch()
	if a.replaceApplyCancel != nil {
		a.replaceApplyCancel()
	}
	a.lspReset()
	a.revisions = revisionBrowser{}
	if removed != "" {
		a.forgetRoot(string(removed))
	}
	// Open tabs survive even where the new scan has not listed them.
	for _, path := range a.groupPaths() {
		if next.ByPath[path] == nil {
			next.ensureFileLoaded(path)
		}
		if meta := old.ByPath[path]; meta != nil && next.ByPath[path] == nil {
			next.ByPath[path] = meta
		}
	}
	a.installRescan(next, delta)
	a.watchNote = "" // the rescan counts would read as files lost
	a.applyScanExcludesToWorkspace()
	next.history, next.undo = nil, nil

	moved := manifest != old.Root
	if moved {
		a.recentRoots = rememberRecentProject(a.recentRoots, manifest)
		saveRecentProjects(a.recentRoots)
	}
	added := map[multiroot.RootID]bool{}
	for _, r := range next.Roots() {
		if !had[r.ID] {
			added[r.ID] = true
			a.folders[string(r.ID)] = r.Err == ""
		}
	}
	if a.sessionPath != "" {
		if moved {
			a.sessionPath, _ = defaultSessionPath(manifest)
			saved, err := loadSession(a.sessionPath)
			a.sessionReady, a.sessionLast = err == nil && saved.Version <= sessionVersion, ""
		}
		a.enableFileHistory()
		a.enablePersistUndo()
		if moved {
			if real, session, ok := privateHome(manifest); ok && a.recovery.files != nil {
				a.recovery.root, a.recovery.dir = real, session+".drafts"
			}
		}
		if len(added) > 0 && a.recovery.files != nil {
			a.loadDrafts(added)
		}
		a.persistSession()
	}
	a.startDirLoader()
	if err := a.StartWatcher(ctx); err != nil {
		a.setWatchError(err)
	}
	a.ReloadChanges(ctx, false)
	a.refresh()
	return nil
}

// forgetRoot closes a removed folder's tabs and drops its in-memory state. The
// folder and its private stores are not touched.
func (a *App) forgetRoot(id string) {
	under := func(path string) bool { return path == id || strings.HasPrefix(path, id+"/") }
	for g := max(a.groupCount(), len(a.groups), 2) - 1; g >= 0; g-- {
		for {
			// A group that empties can fold into another, so look again each time.
			i := slices.IndexFunc(a.groupTabs(g), under)
			if i < 0 {
				break
			}
			before := len(a.groupTabs(g))
			a.closeTabIn(g, i)
			if len(a.groupTabs(g)) == before && slices.IndexFunc(a.groupTabs(g), under) == i {
				break
			}
		}
	}
	// Folding a split can move tabs into a group already visited.
	for i := slices.IndexFunc(a.tabs, under); i >= 0; i = slices.IndexFunc(a.tabs, under) {
		a.closeTabIn(0, i)
	}
	for path := range a.docs {
		if under(path) {
			delete(a.docs, path)
			delete(a.diskBase, path)
			delete(a.extPrompted, path)
		}
	}
	for path := range a.folders {
		if under(path) {
			delete(a.folders, path)
		}
	}
	for path := range a.selected {
		if under(path) {
			delete(a.selected, path)
		}
	}
	for path := range a.wrapByFile {
		if under(path) {
			delete(a.wrapByFile, path)
		}
	}
	for path := range a.undoPark.byPath {
		if under(path) {
			a.dropParkedUndo(path)
		}
	}
	a.recent = slices.DeleteFunc(a.recent, under)
	a.nav = slices.DeleteFunc(a.nav, under)
	a.navAt = clampHistoryIndex(a.navAt, len(a.nav))
	a.closedTabs = slices.DeleteFunc(a.closedTabs, func(c closedTab) bool { return under(c.Path) })
	for g := range a.multiLife.away {
		a.multiLife.away[g] = slices.DeleteFunc(a.multiLife.away[g], under)
	}
}

// carriedDoc is an unsaved buffer on its way into a workspace.
type carriedDoc struct {
	text, encoding, eol string
	base                diskBaseline
	known, recovered    bool
}

// becomeWorkspace reopens the single open folder as the first root of a new
// manifest, moving the layout and unsaved buffers to their prefixed paths.
// Undo, drafts and history follow by themselves: the folder's stores are shared.
func (a *App) becomeWorkspace(ctx context.Context, manifest string, folders []multiroot.Folder) error {
	if a.mergeOpen {
		return errors.New("close the merge editor first")
	}
	a.finishEdit()
	prefix := string(folders[0].ID) + "/"
	pre := func(path string) string {
		if path == "" || remote.IsSSHPath(path) || filepath.IsAbs(filepath.FromSlash(path)) {
			return path
		}
		return prefix + path
	}
	each := func(paths []string) []string {
		out := make([]string, len(paths))
		for i, p := range paths {
			out[i] = pre(p)
		}
		return out
	}
	state := a.sessionState()
	state.Root = manifest
	state.Tabs, state.Tabs2 = each(state.Tabs), each(state.Tabs2)
	state.Pinned, state.Pinned2 = each(state.Pinned), each(state.Pinned2)
	state.PreviewTab, state.PreviewTab2 = pre(state.PreviewTab), pre(state.PreviewTab2)
	state.Recents, state.Nav = each(state.Recents), each(state.Nav)
	for i := range state.ExtraGroups {
		state.ExtraGroups[i].Tabs = each(state.ExtraGroups[i].Tabs)
	}
	wraps := map[string]bool{}
	for path, on := range state.WrapByFile {
		wraps[pre(path)] = on
	}
	state.WrapByFile = wraps

	carried := map[string]carriedDoc{}
	for path := range a.dirty {
		doc := a.docs[path]
		if doc == nil {
			continue
		}
		base, known := a.diskBase[path]
		carried[path] = carriedDoc{docRawEditText(doc), doc.Encoding, doc.EOL, base, known, a.recovered(path)}
		a.checkpointUndo(path)
	}
	var expanded []string
	for path, open := range a.folders {
		if open {
			expanded = append(expanded, pre(path))
		}
	}

	if err := multiroot.Save(manifest, multiroot.Manifest{Folders: folders}); err != nil {
		return err
	}
	a.multiLife.converting = true
	err := a.switchProject(ctx, manifest)
	a.multiLife.converting = false
	if err != nil || a.ws.Root != manifest {
		return err
	}

	sort.Strings(expanded)
	for _, path := range expanded {
		_ = a.ws.loadDir(path)
		a.folders[path] = true
	}
	a.restoreState(state.sanitize(manifest))
	paths := make([]string, 0, len(carried))
	for path := range carried {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		a.reinstate(pre(path), carried[path])
	}
	a.persistSession()
	a.showToast("success", "Workspace created", recentName(manifest))
	a.refresh()
	return nil
}

// reinstate puts one unsaved buffer back.
func (a *App) reinstate(path string, c carriedDoc) {
	meta := a.ws.ByPath[path]
	if meta == nil {
		meta = &fileMeta{Path: path, Name: baseName(path), Dir: dirName(path), Lang: languageOf(path)}
		a.ws.ByPath[path] = meta
	}
	meta.Encoding, meta.EOL = c.encoding, c.eol
	doc := &fileDoc{Path: path, Lang: meta.Lang, Encoding: c.encoding, EOL: c.eol}
	foldBuffer(doc, edit.NewBuffer(path, []byte(c.text)))
	a.docs[path] = doc
	if !slices.Contains(a.groupPaths(), path) {
		a.tabs = append(a.tabs, path)
		a.syncLegacyGroup(0)
	}
	if a.diskBase == nil {
		a.diskBase = map[string]diskBaseline{}
	}
	if c.known {
		a.diskBase[path] = c.base
	} else {
		a.diskBase[path] = diskBaseline{stamp: mergeFileStamp{exists: true, size: -1}, sum: sha256.Sum256(nil)}
	}
	a.setDirty(path, true)
	if d := a.recovery.files[path]; d != nil {
		d.recovered = c.recovered
	}
}

// awayTabs are the saved tabs of roots that cannot be read now.
func (w *workspace) awayTabs(paths []string) []string {
	var out []string
	if w.composite() {
		for _, path := range paths {
			id, _, _ := strings.Cut(path, "/")
			if w.multi.unavailable[multiroot.RootID(id)] != "" && w.ByPath[path] == nil {
				out = append(out, path)
			}
		}
	}
	return out
}
