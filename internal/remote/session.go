package remote

import (
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// hostStartTimeout bounds how long wsl.exe gets to boot a distro and start
// the host before the UI gives up and falls back to native access.
const hostStartTimeout = 45 * time.Second

// launch starts `wsl.exe -d <distro> --exec <own-code> -wsl-host`. --exec
// skips the distro's login shell so rc-file chatter cannot corrupt the
// binary protocol on stdout.
func launch(distro string) (*Client, error) {
	bin, ok := wsl.CompanionBin()
	if !ok {
		return nil, fmt.Errorf("%w: Linux own-code binary not found next to this executable (use -wsl-bin)", ErrNoHost)
	}
	launcher, err := exec.LookPath("wsl.exe")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoHost, err)
	}
	cmd := exec.Command(launcher, "-d", distro, "--exec", bin, "-wsl-host") //nolint:gosec // launcher from LookPath; distro and binary are the operator's own
	hideWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoHost, err)
	}
	var errMu sync.Mutex
	var errText string
	go func() {
		b, _ := io.ReadAll(io.LimitReader(errPipe, 1<<16))
		errMu.Lock()
		errText = strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", ""))
		errMu.Unlock()
	}()
	hostMsg := func() string {
		time.Sleep(100 * time.Millisecond) // let the stderr reader finish
		errMu.Lock()
		defer errMu.Unlock()
		if errText == "" {
			return ""
		}
		return ": " + errText
	}
	type result struct {
		cl  *Client
		err error
	}
	ch := make(chan result, 1)
	closer := func() error {
		_ = in.Close()
		t := time.AfterFunc(3*time.Second, func() { _ = cmd.Process.Kill() })
		err := cmd.Wait()
		t.Stop()
		return err
	}
	go func() {
		cl, err := NewClient(out, in, closer)
		ch <- result{cl, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			_ = cmd.Process.Kill()
			return nil, fmt.Errorf("%w: %v%s", ErrNoHost, r.err, hostMsg())
		}
		return r.cl, nil
	case <-time.After(hostStartTimeout):
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("%w: host did not start within %s", ErrNoHost, hostStartTimeout)
	}
}
