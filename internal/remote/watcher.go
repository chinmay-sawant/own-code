package remote

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/fsnotify/fsnotify"
)

// Watcher is the subset of *fsnotify.Watcher the app uses, implemented both
// by a plain local watcher and by one running inside a WSL host (inotify on
// ext4, which is what makes live updates work for Linux projects).
type Watcher struct {
	Events chan fsnotify.Event
	Errors chan error

	local *fsnotify.Watcher

	cl     *Client
	id     uint64
	call   *call
	once   sync.Once
	closed chan struct{}

	pmu   sync.Mutex
	paths map[string]bool
}

// NewWatcher creates a watcher for paths under root: a host watcher when
// root is a WSL path, a local fsnotify watcher otherwise. buf sizes the
// event queue like fsnotify.NewBufferedWatcher.
func NewWatcher(root string, buf int) (*Watcher, error) {
	cl, _, ok := routePath(root)
	if !ok {
		lw, err := fsnotify.NewBufferedWatcher(uint(buf))
		if err != nil {
			return nil, err
		}
		return &Watcher{Events: lw.Events, Errors: lw.Errors, local: lw}, nil
	}
	id, c, err := cl.start(OpWatchStart, watchArgs{Buf: buf}, nil)
	if err != nil {
		return nil, err
	}
	ack, okc := <-c.ch
	if !okc {
		return nil, ErrClosed
	}
	if ack.Err != "" {
		return nil, remoteErr(ack)
	}
	w := &Watcher{
		Events: make(chan fsnotify.Event, buf), Errors: make(chan error, 16),
		cl: cl, id: id, call: c, closed: make(chan struct{}),
	}
	go w.pump()
	return w, nil
}

func (w *Watcher) pump() {
	defer close(w.Events)
	defer close(w.Errors)
	for f := range w.call.ch {
		switch f.Op {
		case OpWatchEvent:
			var ev watchEvent
			if json.Unmarshal(f.Args, &ev) != nil {
				continue
			}
			select {
			case w.Events <- fsnotify.Event{Name: w.cl.UIPath(ev.Path), Op: fsnotify.Op(ev.Op)}:
			case <-w.closed:
				return
			}
		case OpWatchError:
			err := error(errors.New(f.Err))
			if f.Code == CodeOverflow {
				err = fsnotify.ErrEventOverflow
			}
			select {
			case w.Errors <- err:
			default:
			}
		}
	}
}

// Add starts watching a directory.
func (w *Watcher) Add(path string) error {
	if w.local != nil {
		return w.local.Add(path)
	}
	_, hp, ok := routePath(path)
	if !ok {
		return &hostError{msg: "remote: path is not on this watcher's host", code: CodeNotExist}
	}
	_, err := w.cl.callUnary(OpWatchAdd, watchArgs{Watch: w.id, Path: hp}, nil)
	if err == nil {
		w.pmu.Lock()
		if w.paths == nil {
			w.paths = map[string]bool{}
		}
		w.paths[path] = true
		w.pmu.Unlock()
	}
	return err
}

// Remove stops watching a directory.
func (w *Watcher) Remove(path string) error {
	if w.local != nil {
		return w.local.Remove(path)
	}
	_, hp, ok := routePath(path)
	if !ok {
		return nil
	}
	_, err := w.cl.callUnary(OpWatchRemove, watchArgs{Watch: w.id, Path: hp}, nil)
	w.pmu.Lock()
	delete(w.paths, path)
	w.pmu.Unlock()
	return err
}

// Close stops the watcher. It is safe to call twice.
func (w *Watcher) Close() error {
	if w.local != nil {
		return w.local.Close()
	}
	w.once.Do(func() {
		close(w.closed)
		_, _ = w.cl.callUnary(OpWatchClose, watchArgs{Watch: w.id}, nil)
	})
	return nil
}

// WatchList returns the directories being watched, in UI path form.
func (w *Watcher) WatchList() []string {
	if w.local != nil {
		return w.local.WatchList()
	}
	w.pmu.Lock()
	defer w.pmu.Unlock()
	out := make([]string, 0, len(w.paths))
	for p := range w.paths {
		out = append(out, p)
	}
	return out
}
