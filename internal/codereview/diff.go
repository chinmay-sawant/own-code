// Package codereview reviews a set of Git changes with parallel, read-only
// reviewer subagents and turns their answers into findings linked to code.
package codereview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/sensitive"
)

// Scope selects which changes are reviewed.
type Scope string

const (
	// ScopeStaged is what the next commit would record.
	ScopeStaged Scope = "staged"
	// ScopeWorking is every uncommitted change, untracked files included.
	ScopeWorking Scope = "working"
	// ScopeCommitted is what changed between a base revision and HEAD.
	ScopeCommitted Scope = "committed"
)

// EmptyTree is Git's empty tree, the base of a repository's first commit.
const EmptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

const (
	maxFiles      = 200
	maxFileBytes  = 40 << 10
	maxTotalBytes = 160 << 10
	maxNewFile    = 256 << 10
)

// Git runs one git command in the reviewed repository.
type Git func(ctx context.Context, args ...string) ([]byte, error)

// FileDiff is one reviewable file.
type FileDiff struct {
	Path string
	// Patch is the diff with new-side line numbers, so reviewers can cite them.
	Patch string
	// Hash identifies the added and removed lines of this file.
	Hash      string
	Truncated bool
	// Lines counts the added and removed lines.
	Lines int
}

// Changes is what one review looks at.
type Changes struct {
	Files []FileDiff
	// Skipped lists files left out of the review, with the reason.
	Skipped []string
	// Note is extra context for the reviewers about where the diff comes from.
	Note string
}

// Collect reads the changes of scope. base is used by ScopeCommitted only.
func Collect(ctx context.Context, dir string, scope Scope, base string, git Git) (Changes, error) {
	return collect(ctx, dir, Selection{Scope: scope, Base: base}, git)
}

func collect(ctx context.Context, dir string, sel Selection, git Git) (Changes, error) {
	var out Changes
	scope := sel.Scope
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--relative"}
	switch scope {
	case ScopeStaged:
		args = append(args, "--cached")
	case ScopeCommitted:
		head := sel.Head
		if head == "" {
			head = "HEAD"
		}
		args = append(args, sel.Base, head)
	default:
		if _, err := git(ctx, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
			args = append(args, EmptyTree)
		} else {
			args = append(args, "HEAD")
		}
	}

	names, err := git(ctx, append(args[:len(args):len(args)], "--name-only", "-z")...)
	if err != nil {
		return out, fmt.Errorf("could not read the changed files: %w", err)
	}
	total := 0
	// add takes the plain diff of a file, and optionally one with the
	// surrounding code, which saves reviewers from reading it themselves.
	add := func(path, body string, wide ...string) {
		if len(out.Files) >= maxFiles || total >= maxTotalBytes {
			out.Skipped = append(out.Skipped, path+" (review size limit)")
			return
		}
		file := FileDiff{Path: path, Hash: hashChange(path, body), Lines: changedLines(body)}
		file.Patch = annotate(body)
		// Only while there is room: context must not push a file out.
		if len(wide) > 0 {
			if more := annotate(wide[0]); len(more) <= maxFileBytes && total+len(more) <= maxTotalBytes/2 {
				file.Patch = more
			}
		}
		if limit := min(maxFileBytes, maxTotalBytes-total); len(file.Patch) > limit {
			file.Patch = strings.ToValidUTF8(file.Patch[:limit], "") + "\n[diff truncated]"
			file.Truncated = true
		}
		total += len(file.Patch)
		out.Files = append(out.Files, file)
	}

	seen := map[string]bool{}
	for _, path := range strings.Split(string(names), "\x00") {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		if sensitive.Path(path) {
			out.Skipped = append(out.Skipped, path+" (sensitive, never sent)")
			continue
		}
		// One diff per file: matching a whole patch to the names by position
		// can put a sensitive file's lines under another name, for example
		// after a file turns into a symlink.
		patch, err := git(ctx, append(args[:len(args):len(args)], "--", ":(literal)"+path)...)
		if err != nil {
			return out, fmt.Errorf("could not read the diff of %s: %w", path, err)
		}
		if body := string(patch); strings.Contains(body, "\n@@") {
			wide, err := git(ctx, append(args[:len(args):len(args)], "--unified=20", "--function-context", "--", ":(literal)"+path)...)
			if err != nil {
				wide = patch
			}
			add(path, body, string(wide))
		} else {
			out.Skipped = append(out.Skipped, path+" (binary or no text change)")
		}
	}

	if scope != ScopeWorking {
		return out, nil
	}
	untracked, err := git(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return out, fmt.Errorf("could not list new files: %w", err)
	}
	for _, path := range strings.Split(string(untracked), "\x00") {
		switch {
		case path == "":
		case sensitive.Path(path):
			out.Skipped = append(out.Skipped, path+" (sensitive, never sent)")
		default:
			if body, ok := newFilePatch(filepath.Join(dir, filepath.FromSlash(path))); ok {
				add(path, body)
			} else {
				out.Skipped = append(out.Skipped, path+" (binary, empty, large or not a regular file)")
			}
		}
	}
	return out, nil
}

// newFilePatch shows an untracked file as all-added lines.
func newFilePatch(full string) (string, bool) {
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxNewFile {
		return "", false
	}
	f, err := os.Open(full)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxNewFile))
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return "", false
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	return fmt.Sprintf("new file\n@@ -0,0 +1,%d @@\n+%s", len(lines), strings.Join(lines, "\n+")), true
}

// changedLines counts the added and removed lines of one file's diff.
func changedLines(body string) int {
	n, inHunk := 0, false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "@@") {
			inHunk = true
		} else if inHunk && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) {
			n++
		}
	}
	return n
}

// hashChange ignores headers and context, so the same edit hashes the same
// whether it is read from the work tree, the index or a commit.
func hashChange(path, body string) string {
	h := sha256.New()
	h.Write([]byte(path))
	inHunk := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "@@") {
			inHunk = true
			continue
		}
		if inHunk && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) {
			h.Write([]byte{'\n'})
			h.Write([]byte(line))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func annotate(body string) string {
	var b strings.Builder
	line := 0
	for _, text := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		if strings.HasPrefix(text, "@@") {
			line = newStart(text)
			b.WriteString(text + "\n")
			continue
		}
		switch {
		case line == 0:
		case strings.HasPrefix(text, "-"):
			b.WriteString("      " + text + "\n")
		case strings.HasPrefix(text, `\`):
		default:
			fmt.Fprintf(&b, "%5d %s\n", line, text)
			line++
		}
	}
	return b.String()
}

// newStart reads the new-side start line of "@@ -a,b +c,d @@".
func newStart(header string) int {
	_, rest, ok := strings.Cut(header, " +")
	if !ok {
		return 0
	}
	end := strings.IndexAny(rest, ", ")
	if end < 0 {
		return 0
	}
	n, _ := strconv.Atoi(rest[:end])
	return max(n, 1)
}
