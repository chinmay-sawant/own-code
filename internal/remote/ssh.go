package remote

import (
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	sshScheme           = "ssh://"
	defaultSSHRemoteBin = "own-code"
	sshRemoteBinEnv     = "OWNCODE_SSH_REMOTE_BIN"
)

var (
	sshDisabled atomic.Bool //nolint:gochecknoglobals // toggled by EnableSSH

	// DialSSH starts a remote host over SSH for target ([user@]host[:port]).
	// Tests replace it with an in-process pipe; the default launches ssh.
	DialSSH = launchSSH //nolint:gochecknoglobals // test hook

	// sshBinary is the ssh executable name or path. Tests may override it or
	// place a fake ssh in PATH.
	sshBinary = "ssh" //nolint:gochecknoglobals // test hook
)

// EnableSSH enables or disables routing for ssh:// paths. SSH routing is
// enabled by default.
func EnableSSH(on bool) {
	sshDisabled.Store(!on)
}

// SSHEnabled reports whether ssh:// path routing is enabled.
func SSHEnabled() bool {
	return !sshDisabled.Load()
}

// IsSSHPath reports whether p is a valid ssh://[user@]host[:port]/... path.
func IsSSHPath(p string) bool {
	_, _, ok := ParseSSHPath(p)
	return ok
}

// ParseSSHPath parses paths of the form ssh://[user@]host[:port]/abs/path,
// returning the canonical [user@]host[:port] target and normalized POSIX remote
// path. Malformed targets, control characters, whitespace in targets, and
// flag-injection forms (such as leading '-') are rejected.
func ParseSSHPath(p string) (target, remotePath string, ok bool) {
	if len(p) < len(sshScheme) || !strings.EqualFold(p[:len(sshScheme)], sshScheme) {
		return "", "", false
	}
	if hasUnsafeControl(p) {
		return "", "", false
	}
	rest := p[len(sshScheme):]
	if rest == "" {
		return "", "", false
	}
	var rawTarget, rawSub string
	if sep := strings.IndexAny(rest, `/\`); sep >= 0 {
		rawTarget = rest[:sep]
		rawSub = rest[sep:]
	} else {
		rawTarget = rest
		rawSub = "/"
	}
	_, _, _, canonical, ok := parseSSHTarget(rawTarget)
	if !ok {
		return "", "", false
	}
	return canonical, normalizeSSHRemotePath(rawSub), true
}

func hasUnsafeControl(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}

func normalizeSSHRemotePath(rawSub string) string {
	slash := strings.ReplaceAll(rawSub, `\`, "/")
	cleaned := path.Clean("/" + slash)
	if cleaned == "" || cleaned[0] != '/' {
		return "/"
	}
	return cleaned
}

func parseSSHTarget(target string) (user, host, port, canonical string, ok bool) {
	if target == "" || hasUnsafeControl(target) {
		return "", "", "", "", false
	}
	for _, r := range target {
		if unicode.IsSpace(r) {
			return "", "", "", "", false
		}
	}
	if strings.ContainsAny(target, `/\?#`) {
		return "", "", "", "", false
	}

	hostPort := target
	if at := strings.IndexByte(target, '@'); at >= 0 {
		user = target[:at]
		hostPort = target[at+1:]
		if !isValidSSHUser(user) {
			return "", "", "", "", false
		}
	}
	if hostPort == "" {
		return "", "", "", "", false
	}

	bracketedIP := false
	if strings.HasPrefix(hostPort, "[") {
		end := strings.IndexByte(hostPort, ']')
		if end <= 1 {
			return "", "", "", "", false
		}
		ipStr := hostPort[1:end]
		if _, err := netip.ParseAddr(ipStr); err != nil {
			return "", "", "", "", false
		}
		if hasUnsafeZoneChars(ipStr) {
			return "", "", "", "", false
		}
		host = ipStr
		bracketedIP = true
		after := hostPort[end+1:]
		if after != "" {
			if !strings.HasPrefix(after, ":") {
				return "", "", "", "", false
			}
			port = after[1:]
			if !isValidSSHPort(port) {
				return "", "", "", "", false
			}
		}
	} else {
		if colon := strings.IndexByte(hostPort, ':'); colon >= 0 {
			if strings.IndexByte(hostPort[colon+1:], ':') >= 0 {
				return "", "", "", "", false
			}
			host = hostPort[:colon]
			port = hostPort[colon+1:]
			if !isValidSSHPort(port) {
				return "", "", "", "", false
			}
		} else {
			host = hostPort
		}
		if !isValidSSHHost(host) {
			return "", "", "", "", false
		}
	}

	hostPart := host
	if bracketedIP {
		hostPart = "[" + host + "]"
	}
	if user != "" {
		canonical = user + "@" + hostPart
	} else {
		canonical = hostPart
	}
	if port != "" {
		canonical += ":" + port
	}
	return user, host, port, canonical, true
}

func isSSHIdentChar(c byte, allowPlus bool) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	return c == '.' || c == '_' || c == '-' || (allowPlus && c == '+')
}

func isValidSSHUser(u string) bool {
	if u == "" || u[0] == '-' || u[0] == '.' {
		return false
	}
	for i := 0; i < len(u); i++ {
		if !isSSHIdentChar(u[i], true) {
			return false
		}
	}
	return true
}

func isValidSSHHost(h string) bool {
	if h == "" || h[0] == '-' || h[0] == '.' || h[len(h)-1] == '.' {
		return false
	}
	for i := 0; i < len(h); i++ {
		if !isSSHIdentChar(h[i], false) {
			return false
		}
	}
	return true
}

func hasUnsafeZoneChars(ipStr string) bool {
	pct := strings.IndexByte(ipStr, '%')
	if pct < 0 {
		return false
	}
	zone := ipStr[pct+1:]
	if zone == "" || zone[0] == '-' {
		return true
	}
	for i := 0; i < len(zone); i++ {
		if !isSSHIdentChar(zone[i], false) {
			return true
		}
	}
	return false
}

func isValidSSHPort(p string) bool {
	if p == "" || len(p) > 5 {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

func sshRemoteBin() (string, error) {
	bin := strings.TrimSpace(os.Getenv(sshRemoteBinEnv))
	if bin == "" {
		return defaultSSHRemoteBin, nil
	}
	if hasUnsafeControl(bin) || bin[0] == '-' {
		return "", fmt.Errorf("%w: invalid %s %q", ErrNoHost, sshRemoteBinEnv, bin)
	}
	for i := 0; i < len(bin); i++ {
		c := bin[i]
		if !isSSHIdentChar(c, true) && c != '/' && c != '@' {
			return "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'", nil
		}
	}
	return bin, nil
}

func sshArgs(target string) ([]string, error) {
	user, host, port, _, ok := parseSSHTarget(target)
	if !ok {
		return nil, fmt.Errorf("%w: invalid ssh target %q", ErrNoHost, target)
	}
	bin, err := sshRemoteBin()
	if err != nil {
		return nil, err
	}
	args := []string{"-T", "-o", "BatchMode=yes"}
	if port != "" {
		args = append(args, "-p", port)
	}
	dest := host
	if user != "" {
		dest = user + "@" + host
	}
	args = append(args, "--", dest, bin+" -remote-server")
	return args, nil
}

func sshSessionFor(target string) *session {
	key := "ssh:" + target
	regMu.Lock()
	defer regMu.Unlock()
	s := sessions[key]
	if s == nil {
		s = &session{distro: target}
		sessions[key] = s
	}
	return s
}

// ConnectSSH returns the live SSH host for target ([user@]host[:port]),
// starting one if needed.
func ConnectSSH(target string) (*Client, error) {
	_, _, _, canonical, ok := parseSSHTarget(target)
	if !ok {
		return nil, fmt.Errorf("%w: invalid ssh target %q", ErrNoHost, target)
	}
	s := sshSessionFor(canonical)
	return connectSession(s, func() (*Client, error) {
		return DialSSH(canonical)
	}, func(cl *Client) {
		cl.SSHTarget = canonical
	})
}

// RetrySSH clears a recorded SSH start failure so the next call dials again.
func RetrySSH(target string) {
	_, _, _, canonical, ok := parseSSHTarget(target)
	if !ok {
		return
	}
	s := sshSessionFor(canonical)
	s.mu.Lock()
	s.failErr = nil
	s.mu.Unlock()
}

// launchSSH starts `ssh -T -o BatchMode=yes [-p <port>] -- <destination> <remoteBin> -remote-server`
// and speaks the remote protocol over its stdin/stdout pipes.
func launchSSH(target string) (*Client, error) {
	args, err := sshArgs(target)
	if err != nil {
		return nil, err
	}
	launcher, err := exec.LookPath(sshBinary)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoHost, err)
	}
	cmd := exec.Command(launcher, args...) //nolint:gosec // launcher from LookPath; target and remoteBin validated and separated by --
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
		time.Sleep(100 * time.Millisecond)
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
