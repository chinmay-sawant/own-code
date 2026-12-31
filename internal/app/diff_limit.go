package app

import (
	"fmt"

	"github.com/chinmay-sawant/own-code/internal/scm"
)

// Each compared input may be as large as an editable file, so one file's diff
// may render twice that. A rewrite past it (a minified bundle) is skipped.
const (
	maxDiffBytes      = maxEditableBytes
	maxDiffLines      = maxEditableLines
	maxPatchDiffBytes = scm.DefaultMaxDiffBytes
	maxPatchDiffLines = scm.DefaultMaxDiffLines
)

// reducedDiff reports whether a file renders without word emphasis and with
// syntax colors on the visible rows only.
func reducedDiff(file changedFile) bool {
	return scm.Reduced(file.DiffBytes, file.DiffLines)
}

func reducedDiffNote(file changedFile) string {
	return fmt.Sprintf(
		"Reduced detail: large diff (%s, %d lines). Word highlights are off.",
		humanSize(int64(file.DiffBytes)), file.DiffLines,
	)
}

// measureDiff records the text size the diff pane would render and marks a
// file over the budget. It runs before word emphasis so an oversized diff
// does not pay for pairing that no row will use.
func measureDiff(file *changedFile) {
	bytes, lines, longest := 0, 0, 0

	for _, h := range file.Hunks {
		bytes += len(h.Header) + 1

		for _, line := range h.Lines {
			size := len(line.Text) - line.Pad
			bytes += size + 1
			lines++
			longest = max(longest, size)
		}
	}

	file.DiffBytes = bytes
	file.DiffLines = lines
	file.DiffMaxLine = longest
	file.Oversized = bytes > maxPatchDiffBytes || lines > maxPatchDiffLines || longest > maxLineBytes
}

// diffLimitNote is the row shown instead of a diff over the budget. The
// wording names the measured size so the limit is not a mystery.
func diffLimitNote(file changedFile) string {
	if file.DiffTruncated {
		return fmt.Sprintf(
			"Diff skipped: the patch stopped at the %d KB read limit.",
			maxCommitPatchBytes/byteKB,
		)
	}

	if file.DiffMaxLine > maxLineBytes {
		return fmt.Sprintf(
			"Diff skipped: one line is %s, over the %d KB line diff limit.",
			humanSize(int64(file.DiffMaxLine)), maxLineKB,
		)
	}

	return fmt.Sprintf(
		"Diff skipped: %s across %d lines, over the %s and %d line diff limit.",
		humanSize(int64(file.DiffBytes)), file.DiffLines, humanSize(maxPatchDiffBytes), maxPatchDiffLines,
	)
}
