package app

import "strings"

// Tab cells. Files are shown with every tab expanded to tabWidth spaces, so
// once a document is loaded a tab and four spaces look the same. The whitespace
// view needs the difference, so each document remembers where its tabs were:
// Tabs maps a source line to the display columns where its tabs begin. Lines
// without a tab have no entry, so a file indented with spaces costs nothing.

// tabStartsOf returns the display column of each tab in one raw line.
func tabStartsOf(raw string) []int {
	if !strings.ContainsRune(raw, '\t') {
		return nil
	}

	var out []int

	col := 0

	for _, r := range strings.TrimSuffix(raw, "\r") {
		if r == '\t' {
			out = append(out, col)
			col += tabWidth

			continue
		}

		col++
	}

	return out
}

// tabMapOf builds the line to tab-start map for raw (unexpanded) lines, or nil
// when no line has a tab.
func tabMapOf(raw []string) map[int][]int {
	var out map[int][]int

	for i, line := range raw {
		starts := tabStartsOf(line)
		if starts == nil {
			continue
		}

		if out == nil {
			out = map[int][]int{}
		}

		out[i] = starts
	}

	return out
}

// tabCellAt reports whether display column col is the first cell of a tab
// (head) or one of the cells it fills after that (tail). starts is sorted.
func tabCellAt(starts []int, col int) (head, tail bool) {
	for _, start := range starts {
		switch {
		case col == start:
			return true, false
		case col > start && col < start+tabWidth:
			return false, true
		case start > col:
			return false, false
		}
	}

	return false, false
}
