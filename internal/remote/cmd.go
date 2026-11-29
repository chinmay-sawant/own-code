package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
)

// Cmd is os/exec.Cmd that runs on the host owning its working directory.
// The embedded *exec.Cmd carries the fields (Dir, Env, Stdin, Stdout, Stderr,
// SysProcAttr); a Dir under \\wsl$\<distro> sends the command to that
// distro's host instead, with Env appended to the host's environment (the
// Windows environment means nothing in Linux). Everything else runs locally.
type Cmd struct {
	*exec.Cmd
	ctx context.Context

	rp          *remoteProc
	closeOnDone []io.Closer
}

// Command is the host-aware exec.Command.
func Command(name string, args ...string) *Cmd {
	return &Cmd{Cmd: exec.Command(name, args...)} //nolint:gosec // callers pass fixed binaries
}

// CommandContext is the host-aware exec.CommandContext.
func CommandContext(ctx context.Context, name string, args ...string) *Cmd {
	return &Cmd{Cmd: exec.CommandContext(ctx, name, args...), ctx: ctx} //nolint:gosec // callers pass fixed binaries
}

// ExitCode reports the exit status carried by err from either a local or a
// host process. ok is false when err is not an exit status.
func ExitCode(err error) (code int, ok bool) {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), true
	}
	var re *ExitError
	if errors.As(err, &re) {
		return re.Code, true
	}
	return 0, false
}

// ExitError is a non-zero exit of a host process.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

type remoteProc struct {
	cl   *Client
	id   uint64
	call *call
	pty  bool

	done    chan struct{}
	mu      sync.Mutex
	exit    procExit
	err     error
	stopCtx func()
}

// route finds the host for this command: the one owning Dir, or for a
// `git -C <dir>` style invocation the one owning the -C argument.
func (c *Cmd) route() (*Client, string, bool) {
	if cl, dir, ok := routeDir(c.Dir); ok {
		return cl, dir, true
	}
	if c.Dir != "" {
		return nil, "", false
	}
	for i := 1; i+1 < len(c.Args) && i < 4; i++ {
		if c.Args[i] == "-C" {
			return routeDir(c.Args[i+1])
		}
	}
	return nil, "", false
}

// hostEnvExtra drops the entries a caller copied from the Windows
// environment (the usual append(os.Environ(), ...) idiom): Windows PATH and
// friends must not replace the host's. Only genuinely added variables go over.
func hostEnvExtra(env []string) []string {
	if env == nil {
		return nil
	}
	local := map[string]bool{}
	for _, kv := range os.Environ() {
		local[kv] = true
	}
	var out []string
	for _, kv := range env {
		if !local[kv] {
			out = append(out, kv)
		}
	}
	return out
}

// IsRemote reports whether Start sent the command to a host. It is only
// meaningful after Start.
func (c *Cmd) IsRemote() bool { return c.rp != nil }

// Start begins the command locally or on the owning host.
func (c *Cmd) Start() error {
	cl, dir, ok := c.route()
	if !ok {
		return c.Cmd.Start()
	}
	if c.Cmd.Err != nil && c.Cmd.Path == c.Cmd.Args[0] {
		// A bare name that the Windows PATH lacks is fine on the host.
		c.Cmd.Err = nil
	}
	argv := make([]string, len(c.Args))
	for i, a := range c.Args {
		argv[i] = argToHost(cl, a)
	}
	return c.startRemote(cl, procArgs{Argv: argv, Dir: dir, Env: hostEnvExtra(c.Env), NoStdin: c.Stdin == nil})
}

func (c *Cmd) startRemote(cl *Client, pa procArgs) error {
	merge := c.Stdout != nil && c.Stdout == c.Stderr
	pa.Merge = merge
	id, call, err := cl.start(OpProcStart, pa, nil)
	if err != nil {
		return err
	}
	ack, ok := <-call.ch
	if !ok {
		return ErrClosed
	}
	if ack.Err != "" {
		return &exec.Error{Name: pa.Argv[0], Err: remoteErr(ack)}
	}
	rp := &remoteProc{cl: cl, id: id, call: call, done: make(chan struct{})}
	c.rp = rp
	if c.ctx != nil {
		rp.stopCtx = waitCtx(c.ctx, func() { _ = cl.send(id, OpProcKill, nil, nil) })
	}
	if c.Stdin != nil {
		go func() {
			buf := make([]byte, chunkBytes)
			for {
				n, err := c.Stdin.Read(buf)
				if n > 0 {
					b := append([]byte(nil), buf[:n]...)
					if cl.send(id, OpProcIn, nil, b) != nil {
						return
					}
				}
				if err != nil {
					_ = cl.send(id, OpProcCloseIn, nil, nil)
					return
				}
			}
		}()
	}
	go rp.pump(c.Stdout, c.Stderr, c.closeOnDone)
	return nil
}

func (rp *remoteProc) pump(stdout, stderr io.Writer, closers []io.Closer) {
	defer close(rp.done)
	defer func() {
		for _, cl := range closers {
			_ = cl.Close()
		}
	}()
	for f := range rp.call.ch {
		switch f.Op {
		case OpProcOut:
			var po procOut
			_ = json.Unmarshal(f.Args, &po)
			w := stdout
			if po.Stream == 2 {
				w = stderr
			}
			if w != nil {
				_, _ = w.Write(f.Body)
			}
		default:
			if f.Fin {
				_ = json.Unmarshal(f.Args, &rp.exit)
			}
		}
	}
	rp.mu.Lock()
	switch {
	case rp.exit.Msg != "":
		rp.err = errors.New(rp.exit.Msg)
	case rp.exit.Exit != 0:
		rp.err = &ExitError{Code: rp.exit.Exit}
	}
	rp.mu.Unlock()
}

// Wait waits for the command and its output copying to finish.
func (c *Cmd) Wait() error {
	if c.rp == nil {
		return c.Cmd.Wait()
	}
	<-c.rp.done
	if c.rp.stopCtx != nil {
		c.rp.stopCtx()
	}
	c.rp.mu.Lock()
	defer c.rp.mu.Unlock()
	if c.rp.err == nil && !c.rp.cl.Alive() && c.rp.exit == (procExit{}) {
		return ErrClosed
	}
	return c.rp.err
}

// Run starts the command and waits for it.
func (c *Cmd) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}

// Output runs the command and returns its standard output. Like exec, a
// failing command's standard error is not captured here.
func (c *Cmd) Output() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("remote: Stdout already set")
	}
	var out bytes.Buffer
	c.Stdout = &out
	err := c.Run()
	return out.Bytes(), err
}

// CombinedOutput runs the command and returns stdout and stderr together.
func (c *Cmd) CombinedOutput() ([]byte, error) {
	if c.Stdout != nil || c.Stderr != nil {
		return nil, errors.New("remote: Stdout or Stderr already set")
	}
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	return out.Bytes(), err
}

// Kill stops the command and its process group.
func (c *Cmd) Kill() error {
	if c.rp != nil {
		return c.rp.cl.send(c.rp.id, OpProcKill, nil, nil)
	}
	if c.Cmd.Process != nil {
		return c.Cmd.Process.Kill()
	}
	return nil
}

// StdinPipe, StdoutPipe and StderrPipe mirror exec's; for a host command the
// pipe is fed by the protocol. They must be called before Start.
func (c *Cmd) StdinPipe() (io.WriteCloser, error) {
	if _, _, ok := c.route(); ok {
		pr, pw := io.Pipe()
		c.Stdin = pr
		return pw, nil
	}
	return c.Cmd.StdinPipe()
}

// StdoutPipe returns a reader for the command's standard output.
func (c *Cmd) StdoutPipe() (io.ReadCloser, error) {
	if _, _, ok := c.route(); ok {
		pr, pw := io.Pipe()
		c.Stdout = pw
		c.closeOnDone = append(c.closeOnDone, pw)
		return pr, nil
	}
	return c.Cmd.StdoutPipe()
}

// StderrPipe returns a reader for the command's standard error.
func (c *Cmd) StderrPipe() (io.ReadCloser, error) {
	if _, _, ok := c.route(); ok {
		pr, pw := io.Pipe()
		c.Stderr = pw
		c.closeOnDone = append(c.closeOnDone, pw)
		return pr, nil
	}
	return c.Cmd.StderrPipe()
}
