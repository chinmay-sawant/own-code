package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"
	"syscall"
	"time"
)

// ErrClosed reports a call on a connection whose host has gone away.
var ErrClosed = errors.New("remote: host connection closed")

// Client is one connection to a host. It is safe for concurrent use.
type Client struct {
	c      *codec
	closer func() error
	Hello  HelloReply
	// Distro is the WSL distro this host serves.
	Distro string
	// SSHTarget is the [user@]host[:port] target when connected over SSH.
	SSHTarget string

	uiMu   sync.Mutex
	uiHost string

	mu      sync.Mutex
	nextID  uint64
	calls   map[uint64]*call
	closed  bool
	readErr error
	done    chan struct{}
}

// call collects the frames for one request id.
type call struct {
	ch chan *Frame
}

const callBuffer = 256

// NewClient speaks the protocol over r/w and waits for the host's hello.
// closer, if set, runs on Close (it kills the wsl.exe child).
func NewClient(r io.Reader, w io.Writer, closer func() error) (*Client, error) {
	cl := &Client{
		c: newCodec(r, w), closer: closer,
		calls: map[uint64]*call{}, done: make(chan struct{}),
	}
	first, err := cl.c.read()
	if err != nil {
		return nil, fmt.Errorf("remote: reading hello: %w", err)
	}
	if first.Op != OpHello {
		return nil, fmt.Errorf("remote: expected hello, got %q", first.Op)
	}
	if err := json.Unmarshal(first.Args, &cl.Hello); err != nil {
		return nil, err
	}
	if cl.Hello.Version != ProtocolVersion {
		return nil, fmt.Errorf("remote: host speaks protocol %d, UI speaks %d; update the Linux own-code binary", cl.Hello.Version, ProtocolVersion)
	}
	go cl.readLoop()
	return cl, nil
}

func (cl *Client) readLoop() {
	defer close(cl.done)
	for {
		f, err := cl.c.read()
		if err != nil {
			cl.mu.Lock()
			cl.closed = true
			cl.readErr = err
			for id, c := range cl.calls {
				close(c.ch)
				delete(cl.calls, id)
			}
			cl.mu.Unlock()
			return
		}
		cl.mu.Lock()
		c := cl.calls[f.ID]
		cl.mu.Unlock()
		if c == nil {
			continue
		}
		c.ch <- f
		if f.Fin {
			cl.mu.Lock()
			delete(cl.calls, f.ID)
			cl.mu.Unlock()
			close(c.ch)
		}
	}
}

// Done is closed when the connection ends.
func (cl *Client) Done() <-chan struct{} { return cl.done }

// Alive reports whether the host connection is still usable.
func (cl *Client) Alive() bool {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	return !cl.closed
}

// Close ends the connection and the host process.
func (cl *Client) Close() error {
	cl.mu.Lock()
	cl.closed = true
	cl.mu.Unlock()
	if cl.closer != nil {
		return cl.closer()
	}
	return nil
}

func (cl *Client) start(op string, args any, body []byte) (uint64, *call, error) {
	cl.mu.Lock()
	if cl.closed {
		cl.mu.Unlock()
		return 0, nil, ErrClosed
	}
	cl.nextID++
	id := cl.nextID
	c := &call{ch: make(chan *Frame, callBuffer)}
	cl.calls[id] = c
	cl.mu.Unlock()
	f := &Frame{ID: id, Op: op, Body: body}
	if args != nil {
		f.Args = mustArgs(args)
	}
	if err := cl.c.write(f); err != nil {
		cl.mu.Lock()
		delete(cl.calls, id)
		cl.mu.Unlock()
		return 0, nil, fmt.Errorf("%w: %v", ErrClosed, err)
	}
	return id, c, nil
}

func (cl *Client) send(id uint64, op string, args any, body []byte) error {
	f := &Frame{ID: id, Op: op, Body: body}
	if args != nil {
		f.Args = mustArgs(args)
	}
	return cl.c.write(f)
}

// callUnary runs one request and returns its reply frame.
func (cl *Client) callUnary(op string, args any, body []byte) (*Frame, error) {
	_, c, err := cl.start(op, args, body)
	if err != nil {
		return nil, err
	}
	f, ok := <-c.ch
	if !ok {
		return nil, ErrClosed
	}
	if f.Err != "" {
		return nil, remoteErr(f)
	}
	return f, nil
}

type hostError struct {
	msg  string
	code string
}

func (e *hostError) Error() string { return e.msg }

func (e *hostError) Is(target error) bool {
	switch e.code {
	case CodeNotExist:
		return target == fs.ErrNotExist
	case CodeExist:
		return target == fs.ErrExist
	case CodePermission:
		return target == fs.ErrPermission
	case CodeNotEmpty:
		return target == syscall.ENOTEMPTY
	}
	return false
}

func remoteErr(f *Frame) error { return &hostError{msg: f.Err, code: f.Code} }

// ReadFile reads a host file. max <= 0 reads everything.
func (cl *Client) ReadFile(path string, max int64) ([]byte, error) {
	f, err := cl.callUnary(OpRead, pathArgs{Path: path, Max: max}, nil)
	if err != nil {
		return nil, wrapPath("read", path, err)
	}
	return f.Body, nil
}

// WriteFile writes a host file.
func (cl *Client) WriteFile(path string, data []byte, perm fs.FileMode) error {
	_, err := cl.callUnary(OpWrite, pathArgs{Path: path, Perm: uint32(perm.Perm())}, data)
	return wrapPath("write", path, err)
}

// Stat and Lstat return host file info.
func (cl *Client) Stat(path string) (fs.FileInfo, error)  { return cl.stat(OpStat, path) }
func (cl *Client) Lstat(path string) (fs.FileInfo, error) { return cl.stat(OpLstat, path) }

func (cl *Client) stat(op, path string) (fs.FileInfo, error) {
	f, err := cl.callUnary(op, pathArgs{Path: path}, nil)
	if err != nil {
		return nil, wrapPath(op, path, err)
	}
	var st FileStat
	if err := json.Unmarshal(f.Args, &st); err != nil {
		return nil, err
	}
	return fileInfo{st}, nil
}

// ReadDir lists a host directory, sorted by name like os.ReadDir.
func (cl *Client) ReadDir(path string) ([]fs.DirEntry, error) {
	f, err := cl.callUnary(OpReadDir, pathArgs{Path: path}, nil)
	if err != nil {
		return nil, wrapPath("readdir", path, err)
	}
	var sts []FileStat
	if err := json.Unmarshal(f.Args, &sts); err != nil {
		return nil, err
	}
	out := make([]fs.DirEntry, len(sts))
	for i, st := range sts {
		out[i] = dirEntry{fileInfo{st}}
	}
	sortEntries(out)
	return out, nil
}

// Rename, Remove, RemoveAll and MkdirAll mirror the os functions.
func (cl *Client) Rename(from, to string) error {
	_, err := cl.callUnary(OpRename, twoPathArgs{From: from, To: to}, nil)
	return wrapPath("rename", from, err)
}

func (cl *Client) Remove(path string) error {
	_, err := cl.callUnary(OpRemove, pathArgs{Path: path}, nil)
	return wrapPath("remove", path, err)
}

func (cl *Client) RemoveAll(path string) error {
	_, err := cl.callUnary(OpRemoveAll, pathArgs{Path: path}, nil)
	return wrapPath("removeall", path, err)
}

func (cl *Client) MkdirAll(path string, perm fs.FileMode) error {
	_, err := cl.callUnary(OpMkdirAll, pathArgs{Path: path, Perm: uint32(perm.Perm())}, nil)
	return wrapPath("mkdir", path, err)
}

// LookPath resolves an executable on the host's PATH.
func (cl *Client) LookPath(name string) (string, error) {
	f, err := cl.callUnary(OpLookPath, lookArgs{Name: name}, nil)
	if err != nil {
		return "", err
	}
	var pa pathArgs
	if err := json.Unmarshal(f.Args, &pa); err != nil {
		return "", err
	}
	return pa.Path, nil
}

func wrapPath(op, path string, err error) error {
	if err == nil {
		return nil
	}
	var he *hostError
	if errors.As(err, &he) {
		// Use the sentinel itself so os.IsNotExist and friends, which only
		// compare, still recognize the error.
		var inner error = he
		switch he.code {
		case CodeNotExist:
			inner = fs.ErrNotExist
		case CodeExist:
			inner = fs.ErrExist
		case CodePermission:
			inner = fs.ErrPermission
		case CodeNotEmpty:
			inner = syscall.ENOTEMPTY
		}
		return &fs.PathError{Op: op, Path: path, Err: inner}
	}
	return err
}

// Ping measures one round trip.
func (cl *Client) Ping() (time.Duration, error) {
	t := time.Now()
	_, err := cl.callUnary(OpLookPath, lookArgs{Name: "sh"}, nil)
	var he *hostError
	if err != nil && !errors.As(err, &he) {
		return 0, err
	}
	return time.Since(t), nil
}

// waitCtx returns when the context ends, killing a process stream.
func waitCtx(ctx context.Context, stop func()) func() {
	if ctx == nil || ctx.Done() == nil {
		return func() {}
	}
	quit := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-quit:
		}
	}()
	return func() { close(quit) }
}

// EvalSymlinks resolves symlinks on the host.
func (cl *Client) EvalSymlinks(path string) (string, error) {
	f, err := cl.callUnary(OpEvalLinks, pathArgs{Path: path}, nil)
	if err != nil {
		return "", wrapPath("evalsymlinks", path, err)
	}
	var pa pathArgs
	if err := json.Unmarshal(f.Args, &pa); err != nil {
		return "", err
	}
	return pa.Path, nil
}

// Chmod changes a host file's mode.
func (cl *Client) Chmod(path string, mode fs.FileMode) error {
	_, err := cl.callUnary(OpChmod, pathArgs{Path: path, Perm: uint32(mode.Perm())}, nil)
	return wrapPath("chmod", path, err)
}
