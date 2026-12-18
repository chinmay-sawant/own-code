package remote

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// PTY is an interactive shell running in a remote host (WSL or SSH) behind
// a pseudo-terminal. It satisfies the terminal package's session transport:
// Read returns the shell's output, Write sends keystrokes, Resize changes the
// window size.
type PTY struct {
	cl *Client
	id uint64

	pr *io.PipeReader
	pw *io.PipeWriter

	done chan struct{}
	mu   sync.Mutex
	exit procExit
	// Shell is the shell binary the host started, for the tab title.
	Shell string
}

// StartPTY runs argv on the host owning dir. An empty argv[0] means the
// host's $SHELL. env holds only variables to add to the host's environment.
func StartPTY(dir string, argv, env []string, cols, rows int) (*PTY, error) {
	cl, hostDir, ok := routeDir(dir)
	if !ok {
		return nil, ErrNoHost
	}
	id, c, err := cl.start(OpProcStart, procArgs{Argv: argv, Dir: hostDir, Env: env, PTY: true, Cols: cols, Rows: rows}, nil)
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
	var info struct {
		Exe string `json:"exe"`
	}
	_ = json.Unmarshal(ack.Args, &info)
	p := &PTY{cl: cl, id: id, done: make(chan struct{}), Shell: info.Exe}
	p.pr, p.pw = io.Pipe()
	go func() {
		defer close(p.done)
		defer func() { _ = p.pw.Close() }()
		for f := range c.ch {
			switch f.Op {
			case OpProcOut:
				_, _ = p.pw.Write(f.Body)
			default:
				if f.Fin {
					p.mu.Lock()
					_ = json.Unmarshal(f.Args, &p.exit)
					p.mu.Unlock()
				}
			}
		}
	}()
	return p, nil
}

// HostEnvExtra filters an environment built as append(os.Environ(), extra...)
// down to the entries that did not come from the Windows environment.
func HostEnvExtra(env []string) []string { return hostEnvExtra(env) }

func (p *PTY) Read(b []byte) (int, error) { return p.pr.Read(b) }

func (p *PTY) Write(b []byte) (int, error) {
	for off := 0; off < len(b); off += chunkBytes {
		end := min(off+chunkBytes, len(b))
		if err := p.cl.send(p.id, OpProcIn, nil, append([]byte(nil), b[off:end]...)); err != nil {
			return off, err
		}
	}
	return len(b), nil
}

// Resize sets the pseudo-terminal size.
func (p *PTY) Resize(cols, rows int) error {
	return p.cl.send(p.id, OpProcResize, resizeArgs{Cols: cols, Rows: rows}, nil)
}

// Close stops the shell and releases the stream.
func (p *PTY) Close() error {
	_ = p.cl.send(p.id, OpProcKill, nil, nil)
	return p.pr.Close()
}

// Kill terminates the shell's process group.
func (p *PTY) Kill() error { return p.cl.send(p.id, OpProcKill, nil, nil) }

// Wait blocks until the shell exited and returns its status as an error.
func (p *PTY) Wait() error {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.exit.Msg != "":
		return errors.New(p.exit.Msg)
	case p.exit.Exit != 0:
		return &ExitError{Code: p.exit.Exit}
	}
	return nil
}
