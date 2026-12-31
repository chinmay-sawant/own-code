package app

import (
	"context"
	"strconv"
	"strings"
)

// Context menu ids of the line-level rows. The rest is the same
// "<hunk>-<oldNo>-<newNo>" the hunk rows use.
const (
	contextMenuStageLineID   = contextMenuIDPrefix + "stage-line:"
	contextMenuUnstageLineID = contextMenuIDPrefix + "unstage-line:"
)

// lineTarget names the changed line (or the paired delete and add of a split
// row) a line-level stage addresses. Numbers are worktree numbers for added
// lines and HEAD numbers for deleted lines; zero means the side is absent.
type lineTarget struct {
	OldNo int
	NewNo int
	// DelText is the deleted line's text, a tie-break when index and HEAD
	// numbering differ because part of the file is already staged.
	DelText string
	// AddText is the added line's text. Unstaging matches by it, because
	// the index numbers lines differently from the worktree.
	AddText string
}

// rawHunk is one @@ block of a -U0 patch.
type rawHunk struct {
	OldStart, OldCount int
	NewStart, NewCount int
	Lines              []string
}

// splitRawPatch separates the file header from its hunks.
func splitRawPatch(raw string) (header []string, hunks []rawHunk) {
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	var cur *rawHunk

	for _, line := range lines {
		if strings.HasPrefix(line, "@@ ") {
			parsed := parseHunkHeader(line)
			if parsed == nil {
				continue
			}

			hunks = append(hunks, rawHunk{OldStart: parsed.OldStart, OldCount: parsed.OldCount, NewStart: parsed.NewStart, NewCount: parsed.NewCount})
			cur = &hunks[len(hunks)-1]

			continue
		}

		if cur == nil {
			header = append(header, line)

			continue
		}

		cur.Lines = append(cur.Lines, line)
	}

	return header, hunks
}

// lineSelectPatch builds a one-hunk patch that moves only the target lines.
// forward stages (git apply --cached); reverse unstages (--reverse). Lines of
// the same raw hunk that stay behind become context or are dropped, so the
// patch always applies to the side it targets.
func lineSelectPatch(raw string, target lineTarget, reverse bool) (string, bool) {
	header, hunks := splitRawPatch(raw)
	if len(header) == 0 {
		return "", false
	}

	for _, h := range hunks {
		if patch, ok := lineSelectInHunk(header, h, target, reverse); ok {
			return patch, true
		}
	}

	return "", false
}

func lineSelectInHunk(header []string, h rawHunk, target lineTarget, reverse bool) (string, bool) {
	type item struct {
		text     string
		kind     byte
		selected bool
	}

	var items []item

	oldCur, newCur := h.OldStart, h.NewStart
	if h.OldCount == 0 {
		oldCur++
	}

	if h.NewCount == 0 {
		newCur++
	}

	textMatch, addMatch := -1, -1

	for _, line := range h.Lines {
		if line == "" {
			continue
		}

		kind := line[0]
		it := item{text: line, kind: kind}

		switch kind {
		case '-':
			if target.OldNo > 0 && oldCur == target.OldNo {
				it.selected = true
			}

			if textMatch < 0 && target.DelText != "" && line[1:] == target.DelText {
				textMatch = len(items)
			}

			oldCur++
		case '+':
			if !reverse && target.NewNo > 0 && newCur == target.NewNo {
				it.selected = true
			}

			if reverse && addMatch < 0 && target.AddText != "" && line[1:] == target.AddText {
				addMatch = len(items)
			}

			newCur++
		case '\\':
			// "\ No newline at end of file" follows the line before it.
			if n := len(items); n > 0 {
				it.selected = items[n-1].selected
				it.kind = items[n-1].kind
			}
		}

		items = append(items, it)
	}

	found := false

	for _, it := range items {
		found = found || it.selected
	}

	if !found && addMatch >= 0 {
		items[addMatch].selected = true
		found = true
	}

	if !found && target.NewNo == 0 && textMatch >= 0 {
		items[textMatch].selected = true
		found = true
	}

	if !found {
		return "", false
	}

	effOld, effNew := h.OldStart, h.NewStart
	if h.OldCount == 0 {
		effOld++
	}

	if h.NewCount == 0 {
		effNew++
	}

	var body []string

	oc, nc := 0, 0
	lastKept := false

	for _, it := range items {
		before := len(body)

		switch it.kind {
		case '-':
			switch {
			case it.selected:
				body = append(body, it.text)
				oc++
			case !reverse:
				// Stays in the index: context on both sides.
				body = append(body, " "+it.text[1:])
				oc++
				nc++
			}
		case '+':
			switch {
			case it.selected:
				body = append(body, it.text)
				nc++
			case reverse:
				body = append(body, " "+it.text[1:])
				oc++
				nc++
			}
		case '\\':
			// The "no newline" marker stays only with a line that was kept.
			if lastKept {
				body = append(body, it.text)
			}

		default:
			body = append(body, it.text)
		}

		if it.kind != '\\' {
			lastKept = len(body) > before
		}
	}

	oldStart, newStart := effOld, effNew
	if oc == 0 {
		oldStart--
	}

	if nc == 0 {
		newStart--
	}

	var b strings.Builder

	for _, line := range header {
		b.WriteString(line)
		b.WriteByte('\n')
	}

	b.WriteString("@@ -" + strconv.Itoa(oldStart) + "," + strconv.Itoa(oc) + " +" + strconv.Itoa(newStart) + "," + strconv.Itoa(nc) + " @@\n")

	for _, line := range body {
		b.WriteString(line)
		b.WriteByte('\n')
	}

	return b.String(), true
}

// stageLines stages (or, with reverse, unstages) the addressed line.
func (a *App) stageLines(ctx context.Context, target lineTarget, reverse bool) error {
	if a.scmGuard() {
		return nil
	}

	verb, past := "stage", "staged"
	if reverse {
		verb, past = "unstage", "unstaged"
	}

	if a.diffSource != "working" {
		a.showToast("info", "Working tree only", "Line "+verb+" is available for working-tree changes.")
		a.refresh()

		return nil
	}

	file := findFile(a.changes.Files, a.diffPath)
	if file == nil || file.Binary || file.Oversized || file.Status == "U" || file.Status == "R" {
		a.showToast("info", "File-level only", "Use the file button for this file.")
		a.refresh()

		return nil
	}

	args := []string{"diff", "--no-color", "--no-ext-diff", "-U0", "--", a.repoRel(file.Path)}
	if reverse {
		args = []string{"diff", "--cached", "--no-color", "--no-ext-diff", "-U0", "--", a.repoRel(file.Path)}
	}

	raw, err := gitBytes(ctx, a.gitDir(), args...)
	if err != nil || len(raw) == 0 {
		a.showToast("info", "Nothing to "+verb, "This line has no "+map[bool]string{false: "unstaged", true: "staged"}[reverse]+" change.")
		a.refresh()

		return nil
	}

	patch, ok := lineSelectPatch(string(raw), target, reverse)
	if !ok {
		a.showToast("info", "Line not found", "The line is not part of the "+map[bool]string{false: "unstaged", true: "staged"}[reverse]+" diff.")
		a.refresh()

		return nil
	}

	apply := []string{"apply", "--cached", "--whitespace=nowarn", "--unidiff-zero"}
	if reverse {
		apply = append(apply, "--reverse")
	}

	if _, err := gitBytesStdin(ctx, a.gitDir(), patch, apply...); err != nil {
		a.showToast("error", "Line "+verb+" failed", err.Error())
		a.refreshAfterSCMMutation(ctx)
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Line "+past, a.inRepo(file.Path))
	a.refresh()

	return nil
}

// lineTargetFor resolves a menu row to the line numbers and deleted text.
func (a *App) lineTargetFor(index, oldNo, newNo int) (lineTarget, bool) {
	file := findFile(a.changes.Files, a.diffPath)
	if file == nil || index < 0 || index >= len(file.Hunks) {
		return lineTarget{}, false
	}

	t := lineTarget{}

	for _, line := range file.Hunks[index].Lines {
		switch {
		case line.Kind == '-' && oldNo > 0 && line.OldNo == oldNo:
			t.OldNo, t.DelText = oldNo, line.Text
		case line.Kind == '+' && newNo > 0 && line.NewNo == newNo:
			t.NewNo, t.AddText = newNo, line.Text
		}
	}

	return t, t.OldNo > 0 || t.NewNo > 0
}
