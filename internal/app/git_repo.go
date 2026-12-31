package app

// Which Git repository Source Control acts on.
//
// A single-folder workspace has one repository, its root, and nothing here
// changes it. In a multi-root workspace Source Control is bound to one work
// tree (the "active repository"): a nested repository or a linked worktree is
// its own work tree. It changes only when the user enters Source Control with a
// file of another repository focused, or picks one in the palette. File-scoped
// reads (blame, file history) use the repository that owns the file.
//
// The change lists hold workspace paths ("<rootID>/..."); git gets paths
// relative to the work tree.

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

const (
	paletteCmdRepoPfx    = "git-repo:"
	paletteCmdRepoFollow = "git-repo-follow"
)

// scmRepo is one work tree, spelled the way the workspace spells its folders.
type scmRepo struct {
	dir  string
	name string
}

type scmState struct {
	// workspace is the manifest repo belongs to; another workspace voids it.
	workspace string
	repo      scmRepo
	// pinned keeps an explicit pick when Source Control is entered again.
	pinned bool
	// hiddenStaged counts staged files outside every workspace folder.
	hiddenStaged int
	// drafts keeps each repository's unsent commit message.
	drafts map[string]string
}

// findRepo returns the innermost work tree holding a workspace path. It only
// stats ".git", so a linked worktree (where it is a file) counts too.
func findRepo(ws *workspace, path string) (scmRepo, bool) {
	rootDir, rel, _, ok := ws.Locate(path)
	if !ok {
		return scmRepo{}, false
	}
	hasGit := func(dir string) bool {
		_, err := remote.Stat(joinWorkspacePath(dir, ".git"))
		return err == nil
	}
	for rel != "" && rel != "." {
		if dir := joinWorkspacePath(rootDir, rel); hasGit(dir) {
			return scmRepo{dir: dir, name: repoName(ws, dir)}, true
		}
		rel = dirName(rel)
	}
	for dir := rootDir; ; {
		if hasGit(dir) {
			return scmRepo{dir: dir, name: repoName(ws, dir)}, true
		}
		parent := filepath.Dir(dir)
		if parent == dir || remote.IsSSHPath(dir) {
			return scmRepo{}, false
		}
		dir = parent
	}
}

// repoName is the folder's display name, plus the path of a nested repository.
func repoName(ws *workspace, dir string) string {
	path, ok := ws.PathFor(dir)
	if !ok {
		return baseName(dir)
	}
	id, rel, _ := strings.Cut(path, "/")
	for _, root := range ws.Roots() {
		if string(root.ID) != id {
			continue
		}
		if rel == "" {
			return root.Name
		}
		return root.Name + "/" + rel
	}
	return baseName(dir)
}

// boundRepo is the active repository of a multi-root workspace, or zero.
func (a *App) boundRepo() scmRepo {
	if !a.ws.composite() || a.scm.workspace != a.ws.Root {
		return scmRepo{}
	}
	return a.scm.repo
}

// gitDir is the directory every Source Control command runs in. It is empty in
// a multi-root workspace without a repository, which git refuses.
func (a *App) gitDir() string {
	if !a.ws.composite() {
		return a.ws.Root
	}
	return a.boundRepo().dir
}

// gitDestination names the repository a mutation goes to; "" when there is
// only one to choose from.
func (a *App) gitDestination() string { return a.boundRepo().name }

// inRepo appends the destination to a title or message.
func (a *App) inRepo(text string) string {
	if name := a.gitDestination(); name != "" {
		return text + " [" + name + "]"
	}
	return text
}

// wsFull is the disk path of a changed file.
func (a *App) wsFull(path string) string {
	if a.ws.composite() {
		return a.ws.Abs(path)
	}
	return filepath.Join(a.ws.Root, filepath.FromSlash(path))
}

// relToRepo turns a workspace path into the path git knows in dir.
func relToRepo(ws *workspace, dir, path string) string {
	if !ws.composite() {
		return path
	}
	prefix := strings.TrimSuffix(filepath.ToSlash(dir), "/") + "/"
	if rel, ok := strings.CutPrefix(filepath.ToSlash(ws.Abs(path)), prefix); ok {
		return rel
	}
	return path
}

func (a *App) repoRel(path string) string { return relToRepo(a.ws, a.gitDir(), path) }

func (a *App) repoRels(paths []string) []string {
	out := make([]string, len(paths))
	for i, path := range paths {
		out[i] = a.repoRel(path)
	}
	return out
}

// repoPaths maps git's work tree paths back into the workspace, dropping those
// outside every folder.
func (a *App) repoPaths(rels []string) []string {
	if !a.ws.composite() {
		return rels
	}
	var out []string
	for _, rel := range rels {
		if path, ok := a.ws.PathFor(joinWorkspacePath(a.gitDir(), rel)); ok {
			out = append(out, path)
		}
	}
	return out
}

// mapChanges rewrites a change set read from the active repository into
// workspace paths and labels the branch with the repository.
func (a *App) mapChanges(cs *changeSet) {
	if !a.ws.composite() {
		return
	}
	dir := a.gitDir()
	convert := func(files []changedFile) (out []changedFile, dropped int) {
		for _, file := range files {
			path, ok := a.ws.PathFor(joinWorkspacePath(dir, file.Path))
			if !ok {
				dropped++
				continue
			}
			file.Path = path
			if file.OldPath != "" {
				if old, ok := a.ws.PathFor(joinWorkspacePath(dir, file.OldPath)); ok {
					file.OldPath = old
				}
			}
			out = append(out, file)
		}
		return out, dropped
	}
	var outside int
	cs.Files, outside = convert(cs.Files)
	cs.Staged, a.scm.hiddenStaged = convert(cs.Staged)
	cs.Unstaged, _ = convert(cs.Unstaged)
	cs.Conflicts, _ = convert(cs.Conflicts)
	if outside > 0 {
		cs.Note = "Changes outside the workspace folders are not shown."
	}
	if name := a.gitDestination(); name != "" {
		cs.Branch = name + ": " + cs.Branch
	}
}

// outsideStaged blocks a commit that would include files the panel cannot show.
func (a *App) outsideStaged() bool {
	if !a.ws.composite() || a.scm.hiddenStaged == 0 {
		return false
	}
	a.commitDialogErr = "This repository has staged files outside the workspace folders. Add the repository folder to the workspace to review them."
	a.refresh()
	return true
}

// ensureRepo picks a repository when none is bound: the focused file's, else
// the first folder that has one.
func (a *App) ensureRepo() {
	if !a.ws.composite() {
		return
	}
	if repo := a.boundRepo(); repo.dir != "" {
		if _, ok := a.ws.PathFor(repo.dir); ok {
			return
		}
		// Above every folder: still valid while a folder lies inside it.
		for _, root := range a.ws.Roots() {
			if found, ok := findRepo(a.ws, string(root.ID)); ok && found.dir == repo.dir {
				return
			}
		}
	}
	if repo, ok := a.focusedRepo(); ok {
		a.bindRepo(repo)
		return
	}
	for _, root := range a.ws.Roots() {
		if repo, ok := findRepo(a.ws, string(root.ID)); ok && root.Err == "" {
			a.bindRepo(repo)
			return
		}
	}
	a.bindRepo(scmRepo{})
}

func (a *App) focusedRepo() (scmRepo, bool) {
	doc := a.activeDoc()
	if doc == nil {
		return scmRepo{}, false
	}
	return findRepo(a.ws, doc.Path)
}

// bindRepo makes repo active and drops every piece of state read from the
// previous one. It does not read git; see useRepo.
func (a *App) bindRepo(repo scmRepo) {
	previous := a.boundRepo()
	if a.scm.workspace != a.ws.Root {
		a.scm = scmState{workspace: a.ws.Root}
	} else if previous.dir == repo.dir {
		return
	}
	if a.scm.drafts == nil {
		a.scm.drafts = map[string]string{}
	}
	a.endAmend(false)
	// The first bind keeps a draft restored with the session.
	if previous.dir != "" {
		a.scm.drafts[previous.dir] = a.commitDialogMsg
		a.commitDialogMsg = a.scm.drafts[repo.dir]
	}
	a.scm.repo = repo
	a.scm.hiddenStaged = 0

	a.historyToken++ // a page still loading belongs to the old repository
	a.historyRef, a.historyLabel, a.headBranch = "", "", ""
	a.historyScroll.DoneLoad()
	a.branches = nil
	a.branchLogs = newBranchLogCache(0)
	a.branchChanges, a.branchPath = changeSet{}, ""
	a.commits = commitLog{}
	a.commitOpen, a.commitFile, a.firstChangePending = "", "", ""
	a.commitRows, a.commitPreview = nil, nil
	a.commitDetails, a.commitKeys = map[string]*changedFile{}, nil
	a.commitErrors = map[string]string{}
	a.diffPath, a.diffSource = "", "working"
	a.selected = map[string]bool{}
	a.palx.compare = [2]string{}
	a.palx.stashes, a.palx.dynRoot = nil, ""
	if a.patchLoader != nil {
		a.patchLoader.Close()
		a.patchLoader = nil
	}
	if repo.dir != "" {
		a.patchLoader = NewCommitPatchLoader(repo.dir, maxCommitPatchCache)
	}
}

// useRepo switches repositories and reads the new one. It refuses while a
// dialog or an unsaved merge still targets the current repository.
func (a *App) useRepo(ctx context.Context, repo scmRepo) bool {
	if repo.dir == a.gitDir() {
		return true
	}
	if a.commitDialogOpen || a.confirmOpen || (a.mergeOpen && a.mergeDirty) {
		a.showToast("info", "Repository unchanged", "Finish or cancel the open action in "+a.gitDestination()+" first.")
		a.refresh()
		return false
	}
	if a.mergeOpen {
		a.leaveMergeMode()
		a.mode = "changes"
	}
	a.bindRepo(repo)
	a.ReloadChanges(ctx, false)
	return true
}

// useOwnerRepo switches to the repository that owns path before an action on
// that file. A single-folder workspace has nothing to switch.
func (a *App) useOwnerRepo(ctx context.Context, path string) bool {
	if !a.ws.composite() {
		return true
	}
	repo, ok := findRepo(a.ws, path)
	if !ok {
		a.showToast("info", "No Git repository", path+" is not in a Git repository.")
		a.refresh()
		return false
	}
	return a.useRepo(ctx, repo)
}

// followFocusedRepo runs when the user enters Source Control. A multi-root
// watcher does not watch Git metadata, so entering also reads the repository.
func (a *App) followFocusedRepo(ctx context.Context) {
	if !a.ws.composite() || a.commitDialogOpen || a.confirmOpen {
		return
	}
	if repo, ok := a.focusedRepo(); ok && repo.dir != a.gitDir() && (!a.scm.pinned || a.gitDir() == "") {
		a.useRepo(ctx, repo)
		return
	}
	a.ReloadChanges(ctx, false)
}

// repoPaletteRows offers the repositories of the folders and open files.
func (a *App) repoPaletteRows() []paletteRow {
	if !a.ws.composite() {
		return nil
	}
	var paths []string
	for _, root := range a.ws.Roots() {
		if root.Err == "" {
			paths = append(paths, string(root.ID))
		}
	}
	paths = append(paths, a.groupPaths()...)
	if path, ok := a.ws.PathFor(a.gitDir()); ok {
		paths = append(paths, path)
	}

	seen := map[string]bool{}
	var rows []paletteRow
	for _, path := range paths {
		repo, ok := findRepo(a.ws, path)
		if !ok || seen[repo.dir] {
			continue
		}
		seen[repo.dir] = true
		rows = append(rows, paletteRow{Cmd: paletteCmdRepoPfx + path, Name: "Git: Use Repository " + repo.name, Dir: repo.dir})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	if a.scm.pinned {
		rows = append(rows, paletteRow{Cmd: paletteCmdRepoFollow, Name: "Git: Follow the Focused File's Repository", Dir: "Undo the repository pick"})
	}
	return rows
}

func (a *App) pickRepo(ctx context.Context, path string) {
	if !a.useOwnerRepo(ctx, path) {
		return
	}
	a.scm.pinned = true
	a.mode = "changes"
	a.showToast("success", "Source Control repository", a.gitDestination())
}
