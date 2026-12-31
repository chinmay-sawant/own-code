package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

const recentProjectsMax = 10

func recentProjectsPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(base, "ownframe", "code-view", "recent-projects.json"), nil
}

func loadRecentProjects() []string {
	path, err := recentProjectsPath()
	if err != nil {
		return nil
	}

	data, err := os.ReadFile(path) //nolint:gosec // caller-owned config file under the user config dir.
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return nil
	}

	var roots []string

	if err := json.Unmarshal(data, &roots); err != nil {
		return nil
	}

	// Test temp dirs and deleted checkouts must not linger: keep only the
	// sample fixture and roots still on disk so a stale file can never push
	// live projects out of the capped list or reopen a missing folder.
	cleaned := cleanRecentProjects(roots)
	out := cleaned[:0]
	for _, root := range cleaned {
		if root == "sample" || (!blockedProjectRoot(root) && (isDir(root) || isWorkspaceFile(root))) {
			out = append(out, root)
		}
	}

	return out
}

func normalizeRecentRoot(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}

	if trimmed == "sample" {
		return "sample", true
	}

	if target, sub, ok := remote.ParseSSHPath(trimmed); ok {
		return "ssh://" + target + sub, true
	}
	if hasSSHScheme(trimmed) {
		return "", false
	}

	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", false
	}

	return filepath.Clean(abs), true
}

func cleanRecentProjects(roots []string) []string {
	out := make([]string, 0, len(roots))
	seen := map[string]struct{}{}

	for _, raw := range roots {
		norm, ok := normalizeRecentRoot(raw)
		if !ok {
			continue
		}

		if _, dup := seen[norm]; dup {
			continue
		}

		seen[norm] = struct{}{}
		out = append(out, norm)

		if len(out) >= recentProjectsMax {
			break
		}
	}

	return out
}

func rememberRecentProject(roots []string, root string) []string {
	norm, ok := normalizeRecentRoot(root)
	if !ok {
		return roots
	}

	out := []string{norm}

	for _, raw := range roots {
		existing, ok := normalizeRecentRoot(raw)
		if ok && existing == norm {
			continue
		}

		out = append(out, raw)

		if len(out) >= recentProjectsMax {
			break
		}
	}

	return out
}

// ResolveStartupRoot picks the project to open at launch. An explicit -root
// flag always wins. Otherwise the most recent project still on disk reopens,
// so a relaunch lands where the last session left off instead of forcing the
// user to browse back to it every time. The sample fixture reopens as "" and
// a missing or empty history falls back to the flag default.
func ResolveStartupRoot(explicit bool, root string) string {
	if explicit {
		return root
	}

	for _, recent := range loadRecentProjects() {
		if recent == "sample" {
			return ""
		}

		// A damaged or newer workspace file would stop the launch: skip it.
		if isWorkspaceFile(recent) {
			if _, err := multiroot.Load(recent); err != nil {
				continue
			}
		}

		if !blockedProjectRoot(recent) && (isDir(recent) || isWorkspaceFile(recent)) {
			return recent
		}
	}

	return root
}

func saveRecentProjects(roots []string) {
	path, err := recentProjectsPath()
	if err != nil {
		return
	}

	roots = cleanRecentProjects(roots)
	data, err := json.MarshalIndent(roots, "", "  ")
	if err != nil {
		return
	}

	data = append(data, '\n')

	dir := filepath.Dir(path)
	_ = os.MkdirAll(dir, sessionDirMode)

	tmp, err := os.CreateTemp(dir, ".recent-projects-*.tmp")
	if err != nil {
		return
	}

	name := tmp.Name()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)

		return
	}

	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)

		return
	}

	_ = os.Rename(name, path)
}
