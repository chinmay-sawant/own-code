package remote

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// ErrNoHost reports that no host could be started for a distro: wsl.exe or
// the Linux companion binary is missing.
var ErrNoHost = errors.New("remote: no WSL host available")

// Enabled reports whether UI paths under \\wsl$ are routed to hosts. It is
// true only on Windows with -wsl on; every other build runs everything
// locally and never touches this package's routing.
func Enabled() bool { return enabled && wsl.Enabled() || forceEnabled }

var (
	enabled      = runtime.GOOS == "windows" //nolint:gochecknoglobals // fixed at init, flipped only by tests
	forceEnabled bool                        //nolint:gochecknoglobals // test hook
	// Dial starts a host for a distro. Tests replace it with an in-process
	// pipe; the default launches wsl.exe.
	Dial = launch //nolint:gochecknoglobals // test hook

	regMu    sync.Mutex
	sessions = map[string]*session{} //nolint:gochecknoglobals // one host per distro
)

type session struct {
	mu      sync.Mutex
	cl      *Client
	failAt  time.Time
	failErr error
	distro  string
}

// failBackoff stops every UI call from re-running wsl.exe while the host is
// unavailable; the call falls back to native UNC access in the meantime.
const failBackoff = 20 * time.Second

func sessionFor(distro string) *session {
	key := strings.ToLower(distro)
	regMu.Lock()
	defer regMu.Unlock()
	s := sessions[key]
	if s == nil {
		s = &session{distro: distro}
		sessions[key] = s
	}
	return s
}

func connectSession(s *session, dial func() (*Client, error), onConnect func(*Client)) (*Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cl != nil && s.cl.Alive() {
		return s.cl, nil
	}
	if s.cl != nil {
		_ = s.cl.Close()
		s.cl = nil
	}
	if s.failErr != nil && time.Since(s.failAt) < failBackoff {
		return nil, s.failErr
	}
	cl, err := dial()
	if err != nil {
		s.failAt, s.failErr = time.Now(), err
		return nil, err
	}
	if onConnect != nil {
		onConnect(cl)
	}
	s.failErr = nil
	s.cl = cl
	return cl, nil
}

// Connect returns the live host for a distro, starting one if needed.
func Connect(distro string) (*Client, error) {
	s := sessionFor(distro)
	return connectSession(s, func() (*Client, error) {
		return Dial(distro)
	}, func(cl *Client) {
		cl.Distro = distro
	})
}

// ConnectTarget connects to either an ssh:// path/target or a WSL path/distro.
func ConnectTarget(target string) (*Client, error) {
	if sshTarget, _, ok := ParseSSHPath(target); ok {
		return ConnectSSH(sshTarget)
	}
	if len(target) >= len(sshScheme) && strings.EqualFold(target[:len(sshScheme)], sshScheme) {
		return nil, fmt.Errorf("%w: invalid ssh target %q", ErrNoHost, target)
	}
	if distro, _, ok := wsl.ParseWSLRoot(target); ok {
		return Connect(distro)
	}
	if strings.ContainsAny(target, "@:[") {
		return ConnectSSH(target)
	}
	if Enabled() {
		return Connect(target)
	}
	return ConnectSSH(target)
}

// Retry clears a recorded start failure so the next call dials again.
func Retry(distro string) {
	s := sessionFor(distro)
	s.mu.Lock()
	s.failErr = nil
	s.mu.Unlock()
}

// CloseAll ends every host. The UI calls it on exit; hosts also exit by
// themselves when their stdin closes.
func CloseAll() {
	regMu.Lock()
	all := make([]*session, 0, len(sessions))
	for _, s := range sessions {
		all = append(all, s)
	}
	regMu.Unlock()
	for _, s := range all {
		s.mu.Lock()
		if s.cl != nil {
			_ = s.cl.Close()
			s.cl = nil
		}
		s.mu.Unlock()
	}
}

// routePath maps a UI path to its host. ok is false for local paths and when
// the host cannot start, so callers fall back to the os package.
func routePath(p string) (*Client, string, bool) {
	if SSHEnabled() {
		if target, sub, ok := ParseSSHPath(p); ok {
			cl, err := ConnectSSH(target)
			if err != nil {
				return nil, "", false
			}
			return cl, sub, true
		}
	}
	if !Enabled() || len(p) < 5 {
		return nil, "", false
	}
	distro, sub, ok := wsl.ParseWSLRoot(p)
	if !ok {
		return nil, "", false
	}
	cl, err := Connect(distro)
	if err != nil {
		return nil, "", false
	}
	cl.noteUIHost(p)
	return cl, sub, true
}

func routeDir(dir string) (*Client, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	return routePath(dir)
}

// IsRemotePath reports whether p lives on a remote host (WSL or SSH) the UI
// is connected to (or can connect to).
func IsRemotePath(p string) bool {
	_, _, ok := routePath(p)
	return ok
}

// HostPath returns the in-distro path for a UI path.
func HostPath(p string) (string, bool) {
	_, sub, ok := routePath(p)
	return sub, ok
}

// UIPath maps a host path back to the UI form (ssh://... or \\wsl$\...) the UI uses.
func (cl *Client) UIPath(hostPath string) string {
	if cl.SSHTarget != "" {
		clean := path.Clean("/" + strings.ReplaceAll(hostPath, `\`, "/"))
		return sshScheme + cl.SSHTarget + clean
	}
	host := cl.uiHostName()
	return host + `\` + cl.Distro + strings.ReplaceAll(hostPath, "/", `\`)
}

func (cl *Client) noteUIHost(p string) {
	trim := strings.TrimLeft(p, `\/`)
	if i := strings.IndexAny(trim, `\/`); i > 0 {
		cl.uiMu.Lock()
		cl.uiHost = `\\` + trim[:i]
		cl.uiMu.Unlock()
	}
}

func (cl *Client) uiHostName() string {
	cl.uiMu.Lock()
	defer cl.uiMu.Unlock()
	if cl.uiHost == "" {
		return wsl.WSLDistrosRoot
	}
	return cl.uiHost
}

// argToHost rewrites an argument that is itself a UI path of this host.
func argToHost(cl *Client, arg string) string {
	if cl.SSHTarget != "" {
		if target, sub, ok := ParseSSHPath(arg); ok && target == cl.SSHTarget {
			return sub
		}
		return arg
	}
	if !strings.HasPrefix(arg, `\\`) && !strings.HasPrefix(arg, `//`) {
		return arg
	}
	distro, sub, ok := wsl.ParseWSLRoot(arg)
	if ok && strings.EqualFold(distro, cl.Distro) {
		return sub
	}
	return arg
}

// LookPath finds an executable, on the host owning dir when dir is a WSL
// path and locally otherwise.
func LookPath(dir, name string) (string, error) {
	if cl, _, ok := routeDir(dir); ok {
		return cl.LookPath(name)
	}
	return exec.LookPath(name)
}

// HomeDir returns the home directory of the host owning p, or the local one.
func HomeDir(p string) (string, error) {
	if cl, _, ok := routePath(p); ok {
		return cl.UIPath(cl.Hello.Home), nil
	}
	return os.UserHomeDir()
}

// SoleHostUIPath maps a host absolute path to its UI form when exactly one
// host is connected, which is how language servers report locations: the
// URI carries no distro. With several hosts live the mapping is ambiguous
// and ok is false.
func SoleHostUIPath(hostPath string) (string, bool) {
	regMu.Lock()
	defer regMu.Unlock()
	var found *Client
	for _, s := range sessions {
		s.mu.Lock()
		cl := s.cl
		s.mu.Unlock()
		if cl != nil && cl.Alive() {
			if found != nil {
				return "", false
			}
			found = cl
		}
	}
	if found == nil {
		return "", false
	}
	return found.UIPath(hostPath), true
}

// UIPathFor maps a host absolute path to the UI form for the host that owns
// uiDir. For a local uiDir the path is returned unchanged.
func UIPathFor(uiDir, hostPath string) string {
	if cl, _, ok := routePath(uiDir); ok {
		return cl.UIPath(hostPath)
	}
	return hostPath
}
