package codereview

// Choosing which diff to review: the app and any other caller go through here.

import (
	"context"
	"fmt"
	"strings"
)

// Selection names one diff. The zero value takes the staged changes, or every
// uncommitted change when nothing is staged.
type Selection struct {
	Scope Scope
	// Base and Head bound ScopeCommitted; an empty Head is HEAD.
	Base, Head string
	// Subject is the commit's subject when Head is one picked commit.
	Subject string
}

// Label says which diff this is.
func (s Selection) Label() string {
	switch {
	case s.Scope == ScopeStaged:
		return "staged changes"
	case s.Scope == ScopeWorking:
		return "uncommitted changes"
	case s.Head != "":
		return fmt.Sprintf("commit %s %s", Short(s.Head), s.Subject)
	}
	return "committed changes"
}

// Short abbreviates a commit hash for display.
func Short(hash string) string { return hash[:min(len(hash), 7)] }

// Commit is a commit that can be picked for review.
type Commit struct{ Hash, Parent, Subject string }

// Selection reviews exactly this commit, against its first parent.
func (c Commit) Selection() Selection {
	base := c.Parent
	if base == "" {
		base = EmptyTree
	}
	return Selection{Scope: ScopeCommitted, Base: base, Head: c.Hash, Subject: c.Subject}
}

// RecentCommits lists up to n commits reachable from HEAD, newest first. A
// repository without a commit is an error.
func RecentCommits(ctx context.Context, n int, git Git) ([]Commit, error) {
	out, err := git(ctx, "log", "--no-show-signature", fmt.Sprintf("--max-count=%d", n), "--format=%H%x00%P%x00%s", "HEAD", "--")
	if err != nil {
		return nil, fmt.Errorf("could not read the recent commits: %w", err)
	}
	var commits []Commit
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.SplitN(strings.TrimSuffix(line, "\r"), "\x00", 3); len(fields) == 3 {
			parent, _, _ := strings.Cut(fields[1], " ")
			commits = append(commits, Commit{Hash: fields[0], Parent: parent, Subject: fields[2]})
		}
	}
	return commits, nil
}

// CollectSelection reads the chosen diff and returns the selection with the
// automatic choice filled in.
func CollectSelection(ctx context.Context, dir string, sel Selection, git Git) (Selection, Changes, error) {
	if sel.Scope == "" {
		sel.Scope = ScopeStaged
		changes, err := collect(ctx, dir, sel, git)
		if err != nil || len(changes.Files) > 0 || len(changes.Skipped) > 0 {
			return sel, changes, err
		}
		sel.Scope = ScopeWorking
	}
	changes, err := collect(ctx, dir, sel, git)
	if sel.Scope == ScopeCommitted && sel.Head != "" {
		changes.Note = fmt.Sprintf("The diff is the past commit %s. The files you read are the current ones and may have changed since; report only problems that are still there.", Short(sel.Head))
	}
	return sel, changes, err
}
