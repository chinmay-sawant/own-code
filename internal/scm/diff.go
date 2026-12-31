// Package scm provides unified diff parsing, hunk range accounting,
// word-level diff emphasis, and tab-expanded line formatting.
package scm

import (
	"github.com/chinmay-sawant/own-code/internal/filelimit"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/syntax"
)

const (
	TabWidth  = 4
	TabSpaces = "    "

	RowHunk   = "hunk"
	RowCtx    = "ctx"
	RowAdd    = "add"
	RowDel    = "del"
	RowMeta   = "meta"
	RowExpand = "expand"

	diffLinesPerFileEstimate = 8
	markRangeParts           = 2

	// One file diff may hold both sides of a full rewrite of the largest
	// editable file (4 MiB, 100,000 lines), plus hunk headers.
	DefaultMaxDiffBytes = 2*filelimit.EditBytes + 64<<10
	DefaultMaxDiffLines = 2 * filelimit.EditLines
	DefaultMaxLineBytes = filelimit.LineBytes

	// Past either of these a diff renders with reduced detail: no word
	// emphasis, and syntax colors for visible rows only.
	ReducedDiffBytes = 512 << 10
	ReducedDiffLines = 20000
)

// DiffBudget bounds the rendered size of a parsed file diff before word-level
// emphasis is skipped and Oversized is set.
type DiffBudget struct {
	MaxBytes int
	MaxLines int
	MaxLine  int
}

// DefaultDiffBudget covers two inputs at the editor's file size limits.
var DefaultDiffBudget = DiffBudget{
	MaxBytes: DefaultMaxDiffBytes,
	MaxLines: DefaultMaxDiffLines,
	MaxLine:  DefaultMaxLineBytes,
}

// ChangeSet is the pending diff the Source Control view shows.
type ChangeSet struct {
	Files      []ChangedFile
	Staged     []ChangedFile
	Unstaged   []ChangedFile
	Conflicts  []ChangedFile
	Branch     string
	Sample     bool
	Note       string
	EmptyTitle string
}

// Totals sums the additions and deletions across a change set.
func (c ChangeSet) Totals() (int, int) {
	add, del := 0, 0

	for _, file := range c.Files {
		add += file.Add
		del += file.Del
	}

	return add, del
}

// ChangedFile is one file in a diff, with its hunks already parsed.
type ChangedFile struct {
	Path          string
	OldPath       string
	Status        string
	Add           int
	Del           int
	Hunks         []Hunk
	Binary        bool
	TotalLines    int
	Unmerged      bool
	ConflictCode  string
	Conflicts     int
	DiffBytes     int
	DiffLines     int
	DiffMaxLine   int
	Oversized     bool
	DiffTruncated bool
}

// Hunk is one `@@` block from a unified diff.
type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Header   string
	Lines    []DiffLine
	OldNext  int
	NewNext  int
}

// DiffLine is one context, added, or deleted line.
type DiffLine struct {
	Kind   byte
	OldNo  int
	NewNo  int
	Text   string
	Emph   bool
	EmphAt int
	EmphTo int
	// Pad is the bytes tab expansion added, so budgets count source bytes.
	Pad int
}

// ParseDiff turns unified diff text into files and hunks using DefaultDiffBudget.
func ParseDiff(text string) []ChangedFile {
	return ParseDiffWithBudget(text, DefaultDiffBudget)
}

// ParseDiffWithBudget turns unified diff text into files and hunks, measuring
// each file against budget before running word emphasis.
func ParseDiffWithBudget(text string, budget DiffBudget) []ChangedFile {
	lines := strings.Split(text, "\n")
	files := make([]ChangedFile, 0, len(lines)/diffLinesPerFileEstimate)
	var current *ChangedFile
	var active *Hunk

	flush := func() {
		if current == nil {
			return
		}

		captureHunkEnd(active, current)
		files = append(files, *current)
		current = nil
		active = nil
	}

	for li, line := range lines {
		if li == len(lines)-1 && line == "" {
			break
		}

		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()

			oldPath, newPath := parseDiffGitPaths(strings.TrimPrefix(line, "diff --git "))
			current = &ChangedFile{Path: newPath, OldPath: oldPath, Status: "M"}
		case current == nil:
			continue
		case strings.HasPrefix(line, "new file mode"):
			current.Status = "A"
		case strings.HasPrefix(line, "deleted file mode"):
			current.Status = "D"
		case strings.HasPrefix(line, "rename from "):
			current.OldPath = strings.TrimPrefix(line, "rename from ")
			current.Status = "R"
		case strings.HasPrefix(line, "rename to "):
			current.Path = strings.TrimPrefix(line, "rename to ")
			current.Status = "R"
		case strings.HasPrefix(line, "Binary files ") || strings.HasPrefix(line, "GIT binary patch"):
			current.Binary = true
		case strings.HasPrefix(line, "--- "):
			path := parseDiffPath(strings.TrimPrefix(line, "--- "))
			if path == "" {
				continue
			}

			if current.OldPath == "" {
				current.OldPath = path
			}
		case strings.HasPrefix(line, "+++ "):
			path := parseDiffPath(strings.TrimPrefix(line, "+++ "))
			if path != "" && current.Status != "D" {
				current.Path = path
			}
		case strings.HasPrefix(line, "@@ "):
			captureHunkEnd(active, current)
			active = ParseHunkHeader(line)
		case active != nil && strings.HasPrefix(line, "\\"):
			continue
		case active != nil && len(line) > 0 && (line[0] == '+' || line[0] == '-' || line[0] == ' '):
			AddDiffLine(active, line[0], line[1:])
		}
	}

	flush()

	for i := range files {
		CountHunkLines(&files[i])
		MeasureDiff(&files[i], budget)
		if !files[i].Oversized {
			ApplyEmphasis(&files[i])
		}
	}

	return files
}

// MeasureDiff records the text size the diff pane would render and marks a
// file over budget.
func MeasureDiff(file *ChangedFile, budget DiffBudget) {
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
	file.Oversized = (budget.MaxBytes > 0 && bytes > budget.MaxBytes) ||
		(budget.MaxLines > 0 && lines > budget.MaxLines) ||
		(budget.MaxLine > 0 && longest > budget.MaxLine)
}

func captureHunkEnd(active *Hunk, file *ChangedFile) {
	if active == nil || file == nil {
		return
	}

	file.Hunks = append(file.Hunks, *active)
}

func parseDiffGitPaths(rest string) (string, string) {
	rest = strings.TrimSpace(rest)

	if i := strings.Index(rest, " b/"); i >= 0 {
		oldPath := strings.TrimPrefix(rest[:i], "a/")
		newPath := strings.TrimPrefix(rest[i+1:], "b/")

		return oldPath, newPath
	}

	if i := strings.Index(rest, " "); i >= 0 {
		return parseDiffPath(rest[:i]), parseDiffPath(rest[i+1:])
	}

	return "", parseDiffPath(rest)
}

func parseDiffPath(path string) string {
	path = strings.TrimSpace(path)

	if path == "" || path == "/dev/null" {
		return ""
	}

	if i := strings.IndexByte(path, '\t'); i >= 0 {
		path = path[:i]
	}

	path = strings.Trim(path, "\"")

	if strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "b/") {
		path = path[2:]
	}

	return path
}

// ParseHunkHeader reads `@@ -1,2 +3,4 @@ func name`.
func ParseHunkHeader(line string) *Hunk {
	rest, ok := strings.CutPrefix(line, "@@ -")
	if !ok {
		return nil
	}

	h := &Hunk{OldCount: 1, NewCount: 1}

	h.OldStart, rest = parseHunkNumber(rest)

	if strings.HasPrefix(rest, ",") {
		h.OldCount, rest = parseHunkNumber(rest[1:])
	}

	rest, ok = strings.CutPrefix(rest, " +")
	if !ok {
		return h
	}

	h.NewStart, rest = parseHunkNumber(rest)

	if strings.HasPrefix(rest, ",") {
		h.NewCount, rest = parseHunkNumber(rest[1:])
	}

	if tail, ok := strings.CutPrefix(rest, " @@"); ok {
		h.Header = strings.TrimSpace(tail)
	}

	h.OldNext, h.NewNext = h.OldStart, h.NewStart

	return h
}

func parseHunkNumber(s string) (int, string) {
	i := 0

	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}

	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0, s[i:]
	}

	return n, s[i:]
}

// AddDiffLine appends one hunk line and advances the old and new counters.
func AddDiffLine(h *Hunk, kind byte, text string) {
	oldNo, newNo := h.OldNext, h.NewNext
	expanded := ExpandTabs(text)
	pad := max(len(expanded)-len(text), 0)

	switch kind {
	case '+':
		h.Lines = append(h.Lines, DiffLine{Kind: '+', NewNo: newNo, Text: expanded, Pad: pad})
		h.NewNext++
	case '-':
		h.Lines = append(h.Lines, DiffLine{Kind: '-', OldNo: oldNo, Text: expanded, Pad: pad})
		h.OldNext++
	default:
		h.Lines = append(h.Lines, DiffLine{Kind: ' ', OldNo: oldNo, NewNo: newNo, Text: expanded, Pad: pad})
		h.OldNext++
		h.NewNext++
	}
}

// CountHunkLines fills Add and Del for one file.
func CountHunkLines(file *ChangedFile) {
	for _, h := range file.Hunks {
		for _, line := range h.Lines {
			switch line.Kind {
			case '+':
				file.Add++
			case '-':
				file.Del++
			}
		}
	}
}

// ApplyEmphasis pairs each run of deletions with the following additions and
// marks the changed middle, which is the word-level highlight. A measured file
// past the reduced-detail size is left unpaired.
func ApplyEmphasis(file *ChangedFile) {
	if Reduced(file.DiffBytes, file.DiffLines) {
		return
	}

	for hi := range file.Hunks {
		h := &file.Hunks[hi]
		i := 0

		for i < len(h.Lines) {
			if h.Lines[i].Kind != '-' {
				i++

				continue
			}

			delStart := i
			for i < len(h.Lines) && h.Lines[i].Kind == '-' {
				i++
			}

			addStart := i
			for i < len(h.Lines) && h.Lines[i].Kind == '+' {
				i++
			}

			pairs := min(addStart-delStart, i-addStart)
			for k := range pairs {
				EmphasizePair(&h.Lines[delStart+k], &h.Lines[addStart+k])
			}
		}
	}
}

// EmphasizePair marks the differing middle of one deleted and one added line.
func EmphasizePair(del, add *DiffLine) {
	a := []rune(del.Text)
	b := []rune(add.Text)

	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}

	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}

	startA, endA := pre, len(a)-suf
	startB, endB := pre, len(b)-suf

	if startA == endA && startB == endB {
		return
	}

	if startA < len(a) && startA > 0 && edit.IsWordRune(a[startA-1]) && edit.IsWordRune(a[startA]) {
		for startA > 0 && edit.IsWordRune(a[startA-1]) {
			startA--
		}

		startB = startA
	}

	for endA < len(a) && endA > startA && edit.IsWordRune(a[endA-1]) && edit.IsWordRune(a[endA]) {
		endA++
	}

	for endB < len(b) && endB > startB && edit.IsWordRune(b[endB-1]) && edit.IsWordRune(b[endB]) {
		endB++
	}

	if endA > startA {
		del.Emph, del.EmphAt, del.EmphTo = true, startA, endA
	}

	if endB > startB {
		add.Emph, add.EmphAt, add.EmphTo = true, startB, endB
	}
}

// ExpandTabs replaces tabs with four spaces and strips a trailing CR.
func ExpandTabs(text string) string {
	text = strings.TrimSuffix(text, "\r")

	if !strings.ContainsRune(text, '\t') {
		return text
	}

	var b strings.Builder
	b.Grow(len(text) + TabWidth)

	for _, r := range text {
		if r == '\t' {
			b.WriteString(TabSpaces)

			continue
		}

		b.WriteRune(r)
	}

	return b.String()
}

// Reduced reports whether a diff of this size renders with reduced detail.
func Reduced(bytes, lines int) bool {
	return bytes > ReducedDiffBytes || lines > ReducedDiffLines
}

// DiffSegments highlights one diff line and applies the word emphasis.
func DiffSegments(line DiffLine, lang string) []syntax.Segment {
	if line.Kind == '+' || line.Kind == '-' {
		if line.Emph {
			segs := syntax.HighlightLine(lang, line.Text)
			class := "em-d"
			if line.Kind == '+' {
				class = "em-a"
			}

			return syntax.ShiftAll(MarkRange(segs, line.EmphAt, line.EmphTo, class))
		}
	}

	return syntax.HighlightLine(lang, line.Text)
}

// MarkRange splits segments so the rune range [start,end) carries an extra
// class. It never rewrites text, so the template keeps escaping it.
func MarkRange(segs []syntax.Segment, start, end int, extra string) []syntax.Segment {
	if start >= end {
		return segs
	}

	out := make([]syntax.Segment, 0, len(segs)+markRangeParts)
	pos := 0

	for _, seg := range segs {
		runes := []rune(seg.Text)
		from, to := pos, pos+len(runes)
		pos = to

		if to <= start || from >= end {
			out = append(out, seg)

			continue
		}

		cut := func(a, b int) int {
			return max(a, min(b, len(runes)))
		}

		before := cut(0, start-from)
		middleEnd := cut(before, end-from)

		if before > 0 {
			out = append(out, syntax.Segment{Text: string(runes[:before]), Class: seg.Class})
		}

		if middleEnd > before {
			out = append(out, syntax.Segment{Text: string(runes[before:middleEnd]), Class: seg.Class + " " + extra})
		}

		if middleEnd < len(runes) {
			out = append(out, syntax.Segment{Text: string(runes[middleEnd:]), Class: seg.Class})
		}
	}

	return out
}

// ClipSegments keeps at most maxRunes runes and marks the cut with an ellipsis.
func ClipSegments(segs []syntax.Segment, maxRunes int) []syntax.Segment {
	if maxRunes < 1 {
		return nil
	}

	var (
		out   []syntax.Segment
		count int
	)

	for _, seg := range segs {
		runes := []rune(seg.Text)
		if count+len(runes) <= maxRunes {
			out = append(out, seg)
			count += len(runes)

			continue
		}

		take := maxRunes - count
		if take > 0 {
			out = append(out, syntax.Segment{Text: string(runes[:take]) + "…", Class: seg.Class})
		} else if len(out) > 0 {
			out[len(out)-1].Text += "…"
		}

		return out
	}

	return out
}

// HunkLabel renders a standard hunk range, with the enclosing symbol when
// git supplied one.
func HunkLabel(h Hunk) string {
	old := strconv.Itoa(h.OldStart)
	if h.OldCount != 1 {
		old += "," + strconv.Itoa(h.OldCount)
	}

	fresh := strconv.Itoa(h.NewStart)
	if h.NewCount != 1 {
		fresh += "," + strconv.Itoa(h.NewCount)
	}

	label := "@@ -" + old + " +" + fresh + " @@"
	if h.Header != "" {
		label += " " + h.Header
	}

	return label
}

// LineNo formats a line number, with zero shown as a blank gutter cell.
func LineNo(n int) string {
	if n <= 0 {
		return ""
	}

	return strconv.Itoa(n)
}

// FindFile returns the changed file with the given path.
func FindFile(files []ChangedFile, path string) *ChangedFile {
	for i := range files {
		if files[i].Path == path {
			return &files[i]
		}
	}

	return nil
}
