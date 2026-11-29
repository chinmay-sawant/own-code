package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"

	"github.com/fsnotify/fsnotify"
)

// Serve runs the host protocol on r/w until r closes. It is what
// `own-code -wsl-host` runs inside WSL; the same loop serves the tests over
// an in-memory pipe. Nothing else may write to w.
func Serve(r io.Reader, w io.Writer) error {
	s := &server{
		c:       newCodec(r, w),
		procs:   map[uint64]*hostProc{},
		watches: map[uint64]*hostWatch{},
	}
	defer s.shutdown()
	home, _ := os.UserHomeDir()
	if err := s.c.write(&Frame{Op: OpHello, Fin: true, Args: mustArgs(HelloReply{
		Version: ProtocolVersion, OS: runtime.GOOS, Home: home, Distro: os.Getenv("WSL_DISTRO_NAME"),
	})}); err != nil {
		return err
	}
	for {
		f, err := s.c.read()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		s.dispatch(f)
	}
}

type server struct {
	c       *codec
	mu      sync.Mutex
	procs   map[uint64]*hostProc
	watches map[uint64]*hostWatch
}

func (s *server) shutdown() {
	s.mu.Lock()
	procs := make([]*hostProc, 0, len(s.procs))
	for _, p := range s.procs {
		procs = append(procs, p)
	}
	watches := make([]*hostWatch, 0, len(s.watches))
	for _, w := range s.watches {
		watches = append(watches, w)
	}
	s.mu.Unlock()
	for _, p := range procs {
		p.kill()
	}
	for _, w := range watches {
		_ = w.w.Close()
	}
}

func (s *server) reply(id uint64, v any, body []byte, err error) {
	f := &Frame{ID: id, Fin: true, Body: body}
	if err != nil {
		f.Err, f.Code = err.Error(), errCode(err)
	} else if v != nil {
		f.Args = mustArgs(v)
	}
	_ = s.c.write(f)
}

func errCode(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return CodeNotExist
	case errors.Is(err, fs.ErrExist):
		return CodeExist
	case errors.Is(err, fs.ErrPermission):
		return CodePermission
	case errors.Is(err, syscall.ENOTEMPTY):
		return CodeNotEmpty
	}
	return ""
}

func statOf(name string, info fs.FileInfo, full string) FileStat {
	st := FileStat{
		Name: name, Size: info.Size(), Mode: uint32(info.Mode()),
		ModNano: info.ModTime().UnixNano(), Dir: info.IsDir(),
		Link: info.Mode()&fs.ModeSymlink != 0,
	}
	if st.Link && full != "" {
		if t, err := os.Stat(full); err == nil && t.IsDir() {
			st.LinkDir = true
		}
	}
	return st
}

func (s *server) dispatch(f *Frame) {
	switch f.Op {
	case OpProcIn, OpProcCloseIn, OpProcResize, OpProcKill:
		s.procControl(f)
		return
	case OpProcStart:
		s.procStart(f)
		return
	case OpWatchStart:
		s.watchStart(f)
		return
	}
	go s.unary(f)
}

func (s *server) unary(f *Frame) {
	var pa pathArgs
	if len(f.Args) > 0 && f.Op != OpRename && f.Op != OpLookPath && f.Op != OpWatchAdd && f.Op != OpWatchRemove && f.Op != OpWatchClose && f.Op != OpHistory {
		if err := json.Unmarshal(f.Args, &pa); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
	}
	switch f.Op {
	case OpRead:
		data, err := readCapped(pa.Path, pa.Max)
		s.reply(f.ID, nil, data, err)
	case OpWrite:
		perm := fs.FileMode(pa.Perm)
		if perm == 0 {
			perm = 0o644
		}
		s.reply(f.ID, nil, nil, os.WriteFile(pa.Path, f.Body, perm))
	case OpStat, OpLstat:
		var info fs.FileInfo
		var err error
		if f.Op == OpStat {
			info, err = os.Stat(pa.Path)
		} else {
			info, err = os.Lstat(pa.Path)
		}
		if err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		s.reply(f.ID, statOf(info.Name(), info, pa.Path), nil, nil)
	case OpReadDir:
		ents, err := os.ReadDir(pa.Path)
		if err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		out := make([]FileStat, 0, len(ents))
		for _, e := range ents {
			info, ierr := e.Info()
			if ierr != nil {
				// Raced with a delete; mirror os.ReadDir consumers that skip.
				continue
			}
			st := statOf(e.Name(), info, pa.Path+"/"+e.Name())
			st.Dir = e.IsDir()
			out = append(out, st)
		}
		s.reply(f.ID, out, nil, nil)
	case OpRename:
		var a twoPathArgs
		if err := json.Unmarshal(f.Args, &a); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		s.reply(f.ID, nil, nil, os.Rename(a.From, a.To))
	case OpRemove:
		s.reply(f.ID, nil, nil, os.Remove(pa.Path))
	case OpRemoveAll:
		s.reply(f.ID, nil, nil, os.RemoveAll(pa.Path))
	case OpMkdirAll:
		perm := fs.FileMode(pa.Perm)
		if perm == 0 {
			perm = 0o755
		}
		s.reply(f.ID, nil, nil, os.MkdirAll(pa.Path, perm))
	case OpEvalLinks:
		p, err := filepath.EvalSymlinks(pa.Path)
		s.reply(f.ID, pathArgs{Path: p}, nil, err)
	case OpChmod:
		s.reply(f.ID, nil, nil, os.Chmod(pa.Path, fs.FileMode(pa.Perm)))
	case OpLookPath:
		var a lookArgs
		if err := json.Unmarshal(f.Args, &a); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		p, err := exec.LookPath(a.Name)
		s.reply(f.ID, pathArgs{Path: p}, nil, err)
	case OpWatchAdd, OpWatchRemove, OpWatchClose:
		s.watchEdit(f)
	case OpHistory:
		s.history(f)
	default:
		s.reply(f.ID, nil, nil, fmt.Errorf("remote: unknown op %q", f.Op))
	}
}

func readCapped(path string, limit int64) ([]byte, error) {
	if limit <= 0 {
		return os.ReadFile(path)
	}
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	return io.ReadAll(io.LimitReader(fh, limit))
}

// hostWatch is one fsnotify watcher streamed to the client.
type hostWatch struct {
	w *fsnotify.Watcher
}

func (s *server) watchStart(f *Frame) {
	var a watchArgs
	_ = json.Unmarshal(f.Args, &a)
	var w *fsnotify.Watcher
	var err error
	if a.Buf > 0 {
		w, err = fsnotify.NewBufferedWatcher(uint(a.Buf))
	} else {
		w, err = fsnotify.NewWatcher()
	}
	if err != nil {
		s.reply(f.ID, nil, nil, err)
		return
	}
	hw := &hostWatch{w: w}
	s.mu.Lock()
	s.watches[f.ID] = hw
	s.mu.Unlock()
	_ = s.c.write(&Frame{ID: f.ID})
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.watches, f.ID)
			s.mu.Unlock()
			_ = s.c.write(&Frame{ID: f.ID, Fin: true})
		}()
		for {
			select {
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				_ = s.c.write(&Frame{ID: f.ID, Op: OpWatchEvent, Args: mustArgs(watchEvent{Path: ev.Name, Op: uint32(ev.Op)})})
			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				code := ""
				if errors.Is(err, fsnotify.ErrEventOverflow) {
					code = CodeOverflow
				}
				_ = s.c.write(&Frame{ID: f.ID, Op: OpWatchError, Err: err.Error(), Code: code})
			}
		}
	}()
}

func (s *server) watchEdit(f *Frame) {
	var a watchArgs
	if err := json.Unmarshal(f.Args, &a); err != nil {
		s.reply(f.ID, nil, nil, err)
		return
	}
	s.mu.Lock()
	hw := s.watches[a.Watch]
	s.mu.Unlock()
	if hw == nil {
		s.reply(f.ID, nil, nil, fsnotify.ErrClosed)
		return
	}
	var err error
	switch f.Op {
	case OpWatchAdd:
		err = hw.w.Add(a.Path)
	case OpWatchClose:
		err = hw.w.Close()
	default:
		err = hw.w.Remove(a.Path)
	}
	s.reply(f.ID, nil, nil, err)
}
