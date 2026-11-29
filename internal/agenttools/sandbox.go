package agenttools

import (
	"os"
	"path/filepath"
)

// sandboxHidden lists per-user secret locations (relative to $HOME) that the
// sandbox masks with an empty tmpfs, so a sandboxed command cannot read them.
var sandboxHidden = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".netrc", ".npmrc", ".pypirc",
	".config/gcloud", ".config/gh", ".config/ownframe", ".local/share/own-code",
	".claude", ".cache/own-code",
}

// sandboxArgs builds the bubblewrap argument list that runs command with the
// whole filesystem read-only except the project (writable) and a private /tmp.
// The network is cut off, the process gets its own PID/IPC/UTS namespaces and
// dies with its parent. The project's private .own-code folder and the user's
// secret directories are masked. resolve returns the real path of an existing
// location on the machine that will run bwrap (the WSL host for a WSL project).
func sandboxArgs(root, home string, resolve func(string) (string, bool, bool), command string) []string {
	args := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--bind", root, root,
	}
	if state, isDir, ok := resolve(filepath.Join(root, ".own-code")); ok && isDir {
		args = append(args, "--tmpfs", state)
	}
	if home != "" {
		for _, rel := range sandboxHidden {
			// Mask the real location: a symlinked ~/.aws pointing at a
			// Windows profile must be hidden at its target.
			if p, isDir, ok := resolve(filepath.Join(home, rel)); ok && !within(root, p) {
				if isDir {
					args = append(args, "--tmpfs", p)
				} else {
					args = append(args, "--ro-bind", "/dev/null", p)
				}
			}
		}
	}
	args = append(args,
		"--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-net",
		"--die-with-parent", "--new-session",
		"--chdir", root,
		"--setenv", "HOME", "/tmp",
		"/bin/sh", "-c", command)
	return args
}

// localResolve returns the symlink-resolved path of an existing file or
// directory and whether it is a directory.
func localResolve(p string) (string, bool, bool) {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false, false
	}
	st, err := os.Stat(real)
	if err != nil {
		return "", false, false
	}
	return real, st.IsDir(), true
}
