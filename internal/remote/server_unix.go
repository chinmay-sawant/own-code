//go:build !windows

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
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// hostProc is one process the client started on the host.
type hostProc struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	pty   *os.File
	mu    sync.Mutex
}

func (p *hostProc) kill() {
	if p.cmd == nil || p.cmd.Process == nil {
		return
	}
	// Kill the whole group so shells and their children go too.
	if err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = p.cmd.Process.Kill()
	}
}

func (s *server) procStart(f *Frame) {
	var a procArgs
	if err := json.Unmarshal(f.Args, &a); err != nil || len(a.Argv) == 0 {
		s.reply(f.ID, nil, nil, fmt.Errorf("remote: bad proc.start: %v", err))
		return
	}
	if a.Argv[0] == "" {
		a.Argv[0] = hostShell()
	}
	cmd := exec.Command(a.Argv[0], a.Argv[1:]...) //nolint:gosec // the client is the user's own UI process
	cmd.Dir = a.Dir
	cmd.Env = append(append([]string(nil), hostEnv()...), a.Env...)
	hp := &hostProc{cmd: cmd}

	var stdout, stderr io.ReadCloser
	if a.PTY {
		cols, rows := a.Cols, a.Rows
		if cols <= 0 {
			cols = 80
		}
		if rows <= 0 {
			rows = 24
		}
		fh, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
		if err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		hp.pty = fh
		hp.stdin = fh
		stdout = fh
	} else {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		var err error
		if !a.NoStdin {
			if hp.stdin, err = cmd.StdinPipe(); err != nil {
				s.reply(f.ID, nil, nil, err)
				return
			}
		}
		if stdout, err = cmd.StdoutPipe(); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		if a.Merge {
			cmd.Stderr = cmd.Stdout
		} else if stderr, err = cmd.StderrPipe(); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		if err = cmd.Start(); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
	}
	s.mu.Lock()
	s.procs[f.ID] = hp
	s.mu.Unlock()
	_ = s.c.write(&Frame{ID: f.ID, Args: mustArgs(map[string]any{"pid": cmd.Process.Pid, "exe": cmd.Path})})

	var wg sync.WaitGroup
	pump := func(r io.Reader, stream int) {
		defer wg.Done()
		buf := make([]byte, chunkBytes)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				b := make([]byte, n)
				copy(b, buf[:n])
				_ = s.c.write(&Frame{ID: f.ID, Op: OpProcOut, Args: mustArgs(procOut{Stream: stream}), Body: b})
			}
			if err != nil {
				return
			}
		}
	}
	wg.Add(1)
	go pump(stdout, 1)
	if stderr != nil {
		wg.Add(1)
		go pump(stderr, 2)
	}
	go func() {
		wg.Wait()
		werr := cmd.Wait()
		exit := 0
		msg := ""
		var ee *exec.ExitError
		switch {
		case errors.As(werr, &ee):
			exit = ee.ExitCode()
			if exit < 0 {
				exit = 137
			}
		case werr != nil:
			exit, msg = -1, werr.Error()
		}
		if hp.pty != nil {
			_ = hp.pty.Close()
		}
		s.mu.Lock()
		delete(s.procs, f.ID)
		s.mu.Unlock()
		_ = s.c.write(&Frame{ID: f.ID, Fin: true, Args: mustArgs(procExit{Exit: exit, Msg: msg})})
	}()
}

func (s *server) procControl(f *Frame) {
	s.mu.Lock()
	hp := s.procs[f.ID]
	s.mu.Unlock()
	if hp == nil {
		return
	}
	switch f.Op {
	case OpProcIn:
		if hp.stdin != nil {
			hp.mu.Lock()
			_, _ = hp.stdin.Write(f.Body)
			hp.mu.Unlock()
		}
	case OpProcCloseIn:
		if hp.stdin != nil && hp.pty == nil {
			_ = hp.stdin.Close()
		}
	case OpProcResize:
		var a resizeArgs
		if json.Unmarshal(f.Args, &a) == nil && hp.pty != nil {
			_ = pty.Setsize(hp.pty, &pty.Winsize{Cols: uint16(a.Cols), Rows: uint16(a.Rows)})
		}
	case OpProcKill:
		hp.kill()
	}
}

var (
	envOnce  sync.Once
	envCache []string
)

// hostEnv is the environment processes start with: the user's login-shell
// environment, so tools installed by profile scripts (nvm, cargo, go) are on
// PATH even though wsl.exe --exec started the host without a shell. Falls
// back to the host's own environment if the shell cannot report one.
func hostEnv() []string {
	envOnce.Do(func() {
		envCache = os.Environ()
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, shell, "-lic", "env -0") //nolint:gosec // the user's own login shell
		cmd.Stdin = nil
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		out, err := cmd.Output()
		if err != nil && len(out) == 0 {
			return
		}
		var env []string
		for _, kv := range bytes.Split(out, []byte{0}) {
			if i := bytes.IndexByte(kv, '='); i > 0 && !strings.ContainsAny(string(kv[:i]), " \n") {
				env = append(env, string(kv))
			}
		}
		if len(env) > 0 {
			envCache = env
		}
	})
	return envCache
}

// hostShell is the user's login shell as the host environment names it.
func hostShell() string {
	for _, kv := range hostEnv() {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok && v != "" {
			return v
		}
	}
	if _, err := exec.LookPath("bash"); err == nil {
		return "bash"
	}
	return "/bin/sh"
}
