package app

// The recommended change of a review finding, shown as a diff in its own tab.
// It is a preview: nothing here writes to the workspace.

import (
	"io"
	"os"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/codereview"
	"github.com/chinmay-sawant/own-code/internal/sensitive"
)

const (
	diffSourceReview = "review"
	reviewFixContext = 3
	reviewFixMax     = 256 << 10
)

// reviewFixDiff builds the diff between the current lines of a finding and the
// recommended ones. current is the file now; exists is false for a new file.
func reviewFixDiff(path, current string, exists bool, f codereview.Finding) (changedFile, bool) {
	text := strings.ReplaceAll(f.Replacement, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return changedFile{}, false
	}
	next := strings.Split(strings.TrimRight(text, "\n"), "\n")
	var lines []string
	if current != "" {
		lines = strings.Split(strings.TrimRight(strings.ReplaceAll(current, "\r\n", "\n"), "\n"), "\n")
	}
	start, end := f.StartLine, f.EndLine
	switch {
	case start == 0 && end == 0:
		start, end = len(lines)+1, len(lines)
	case start < 1 || end < start || end > len(lines):
		return changedFile{}, false
	}
	old := lines[start-1 : end]
	// Lines the recommendation keeps are context, not a change.
	ops := lineDiff(old, next)
	first, last := 0, len(ops)
	for first < last && ops[first].kind == ' ' {
		first, start = first+1, start+1
	}
	for last > first && ops[last-1].kind == ' ' {
		last--
	}
	ops = ops[first:last]
	if len(ops) == 0 {
		return changedFile{}, false
	}
	from := max(start-1-reviewFixContext, 0)
	after, added, removed := start-1, 0, 0
	for _, op := range ops {
		switch op.kind {
		case '+':
			added++
		case '-':
			removed++
			after++
		default:
			after++
		}
	}
	to := min(after+reviewFixContext, len(lines))

	h := hunk{OldStart: from + 1, NewStart: from + 1}
	oldNo, newNo := from+1, from+1
	add := func(kind byte, text string) {
		line := diffLine{Kind: kind, Text: strings.ReplaceAll(text, "\t", "    ")}
		if kind != '+' {
			line.OldNo = oldNo
			oldNo++
			h.OldCount++
		}
		if kind != '-' {
			line.NewNo = newNo
			newNo++
			h.NewCount++
		}
		h.Lines = append(h.Lines, line)
	}
	for _, l := range lines[from : start-1] {
		add(' ', l)
	}
	for _, op := range ops {
		add(op.kind, op.text)
	}
	for _, l := range lines[after:to] {
		add(' ', l)
	}
	if h.OldCount == 0 {
		h.OldStart = 0
	}
	h.Header = "Recommended: " + f.Title
	status := "M"
	if !exists {
		status = "A"
	}
	return changedFile{Path: path, Status: status, Add: added, Del: removed, Hunks: []hunk{h}}, true
}

type lineOp struct {
	kind byte
	text string
}

// lineDiff is the shortest edit from old to next by longest common
// subsequence. Very large inputs show as one replaced block.
func lineDiff(old, next []string) []lineOp {
	var out []lineOp
	i, j := 0, 0
	if len(old)*len(next) <= 4_000_000 {
		// common[i][j] is the length shared by old[i:] and next[j:].
		common := make([][]int, len(old)+1)
		for x := range common {
			common[x] = make([]int, len(next)+1)
		}
		for x := len(old) - 1; x >= 0; x-- {
			for y := len(next) - 1; y >= 0; y-- {
				if old[x] == next[y] {
					common[x][y] = common[x+1][y+1] + 1
				} else {
					common[x][y] = max(common[x+1][y], common[x][y+1])
				}
			}
		}
		for i < len(old) && j < len(next) {
			switch {
			case old[i] == next[j]:
				out = append(out, lineOp{' ', old[i]})
				i, j = i+1, j+1
			case common[i+1][j] >= common[i][j+1]:
				out = append(out, lineOp{'-', old[i]})
				i++
			default:
				out = append(out, lineOp{'+', next[j]})
				j++
			}
		}
	}
	for ; i < len(old); i++ {
		out = append(out, lineOp{'-', old[i]})
	}
	for ; j < len(next); j++ {
		out = append(out, lineOp{'+', next[j]})
	}
	return out
}

// showReviewFix opens the recommended change of a finding as a diff.
func (a *App) showReviewFix(f codereview.Finding) bool {
	rel := f.FixPath
	if rel == "" {
		rel = f.Path
	}
	// The path comes from a model: stay in the workspace and away from secrets.
	if !safeReviewPath(rel) || sensitive.Path(rel) {
		return false
	}
	paths := a.repoPaths([]string{rel})
	if len(paths) == 0 {
		return false
	}
	path := paths[0]
	current, exists := "", false
	full := a.wsFull(path)
	if info, err := os.Lstat(full); err == nil {
		if !info.Mode().IsRegular() || info.Size() > reviewFixMax {
			return false
		}
		file, err := os.Open(full)
		if err != nil {
			return false
		}
		data, err := io.ReadAll(io.LimitReader(file, reviewFixMax))
		_ = file.Close()
		if err != nil {
			return false
		}
		current, exists = string(data), true
	}
	if sum, known := a.review.sums[path]; known && sum != a.reviewSum(path) {
		a.review.fixStale = true
		return false
	}
	change, ok := reviewFixDiff(path, current, exists, f)
	if !ok {
		return false
	}
	if a.mode == "merge" {
		a.leaveMergeMode()
	}
	a.review.fix = changeSet{Files: []changedFile{change}, Note: "Recommended by the code review. Not applied."}
	a.mode, a.diffSource = "changes", diffSourceReview
	a.changeNav, a.firstChangePending = changeNavigation{}, ""
	a.inlineCard = inlineCard{}
	a.resetScroll()
	a.rebuildDiffRows()
	a.jumpToFirstChangeNoRefresh(path)
	return true
}

func (a *App) reviewFixPath() string {
	if len(a.review.fix.Files) == 0 {
		return ""
	}
	return a.review.fix.Files[0].Path
}
