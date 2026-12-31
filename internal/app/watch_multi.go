package app

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/fsnotify/fsnotify"
)

// startMultiWatcher watches the local roots of a composite with one watcher:
// each root plus its loaded folders. It reports changed folders and files
// only. Git metadata is not watched, and WSL and ssh roots get no events
// (dirty files there are still polled by pollExternalChanges).
func (a *App) startMultiWatcher(ctx context.Context) error {
	var local []string
	for _, r := range a.ws.Roots() {
		if r.Err == "" && !remote.IsSSHPath(r.Dir) && !remote.IsRemotePath(r.Dir) {
			local = append(local, r.Dir)
		}
	}
	if len(local) == 0 {
		return nil
	}
	watcher, err := remote.NewWatcher(local[0], watchEventBuffer)
	if err != nil {
		return NewWatchError(WatchOpStartup, a.ws.Root, err)
	}
	watchCtx, cancel := context.WithCancel(ctx)
	a.watch = watcher
	a.watchCancel = cancel
	a.watchUpdates = make(chan watchUpdate, 1)
	a.watchErr = nil
	// The reader starts before any Add (see StartWatcher).
	go a.multiWatchLoop(watchCtx, watcher, a.ws)

	// One root failing to watch must not stop the others.
	for _, dir := range local {
		if err := watcher.Add(dir); err != nil {
			a.watchErr = NewWatchError(WatchOpAdd, dir, err)
			a.watchNote = "Some workspace folders are not watched."
		}
	}
	for _, r := range a.ws.Roots() {
		if node := a.ws.rootNode(string(r.ID)); node != nil && r.Err == "" {
			a.watchLoadedDirs(watcher, node.Children)
		}
	}
	return nil
}

func (a *App) watchLoadedDirs(watcher *remote.Watcher, nodes []*fileNode) {
	for _, n := range nodes {
		if n.Dir && n.Loaded && len(n.Children) > 0 {
			if dir := a.ws.Abs(n.Path); !remote.IsSSHPath(dir) && !remote.IsRemotePath(dir) {
				_ = watcher.Add(dir)
			}
			a.watchLoadedDirs(watcher, n.Children)
		}
	}
}

// multiWatchLoop debounces events into workspace paths. ws is used only
// through PathFor and relInRoot, which read immutable state.
func (a *App) multiWatchLoop(ctx context.Context, watcher *remote.Watcher, ws *workspace) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()

	dirs, files := map[string]bool{}, map[string]bool{}
	var failure *AppError

	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}
			if isWatchIgnored(event.Name) || isGitMetadataChange(event.Name) {
				continue
			}
			a.testsFileChanged(event.Name)
			path, ok := ws.PathFor(event.Name)
			if !ok {
				continue
			}
			files[path] = true
			// A root removed or renamed reloads itself and gets marked.
			if ws.relInRoot(path) == "" {
				dirs[path] = true
			} else if parent, ok := ws.PathFor(filepath.Dir(event.Name)); ok {
				dirs[parent] = true
			}
			timer.Reset(watchDebounce)
		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				failure = NewWatchError(WatchOpOverflow, ws.Root, err)
			} else {
				failure = NewWatchError(WatchOpEvents, ws.Root, err)
			}
			timer.Reset(watchDebounce)
		case <-timer.C:
			update := watchUpdate{Err: failure}
			for d := range dirs {
				update.Dirs = append(update.Dirs, d)
			}
			for f := range files {
				update.Files = append(update.Files, f)
			}
			select {
			case a.watchUpdates <- update:
				dirs, files, failure = map[string]bool{}, map[string]bool{}, nil
				if a.page != nil {
					a.page.WantFrameIn(0)
				}
			default:
				// The UI has not taken the last update; keep and retry.
				timer.Reset(watchDebounce)
			}
		}
	}
}

// reloadChangedDocs rereads open, unedited files that changed on disk. Single
// folder workspaces get this from the git change list instead.
func (a *App) reloadChangedDocs(paths []string) {
	changed := map[string]bool{}
	for _, p := range paths {
		changed[p] = true
	}
	for _, path := range a.groupPaths() {
		if !changed[path] || a.dirty[path] || (a.editing && a.editPath() == path) {
			continue
		}
		if a.ws.ByPath[path] != nil {
			a.docs[path] = a.ws.openDoc(path)
			a.invalidateBlame(path)
		}
	}
	a.refresh()
}
