package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/ownframe"
)

// The line-number context menu. Row ids are
// "code-view:gutter-<verb>:<group>:<line>" with a 1-based line.

const gutterMenuPrefix = contextMenuIDPrefix + "gutter-"

// gutterLineOf reads the pane and the 1-based line from the id of a gutter
// element.
func gutterLineOf(id string) (group, line int, ok bool) {
	name, rest, found := strings.Cut(id, "-")
	if !found {
		return 0, 0, false
	}
	parts := strings.Split(rest, "-")
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, 0, false
		}
		nums[i] = n
	}
	n := len(nums)
	switch {
	case name == "ln" && n == 2: // ln-<line0>-<start>
		return 0, nums[0] + 1, true
	case (name == "gln1" || name == "gln2" || name == "gln3" || name == "gln4") && n == 2:
		return int(name[3] - '1'), nums[0] + 1, true
	case name == "bp" && n == 1:
		return 0, nums[0], true
	case name == "bp2" && n == 1:
		return 1, nums[0], true
	case name == "bp" && n == 2: // bp-<pane>-<line>
		return nums[0] - 1, nums[1], true
	case name == "gutter" && n == 1:
		return 0, nums[0], true
	case (name == "fold" || name == "gfix" || name == "grun") && n == 1:
		return 0, nums[0] + 1, true
	case name == "fold2" && n == 1:
		return 1, nums[0] + 1, true
	case name == "fold" && n == 2:
		return nums[0] - 1, nums[1] + 1, true
	}
	return 0, 0, false
}

// gutterDoc returns the text document of one pane.
func (a *App) gutterDoc(group int) *fileDoc {
	if a.mode != "explorer" || group < 0 {
		return nil
	}
	doc := a.groupDoc(group)
	if doc == nil || doc.Err != "" || doc.Binary || doc.Image != nil {
		return nil
	}
	return doc
}

// gutterLines is the text of doc, from the edit buffer while one is live.
func (a *App) gutterLines(doc *fileDoc) []string {
	if a.editing && a.edit != nil && a.edit.Path == doc.Path {
		return strings.Split(a.edit.Text(), "\n")
	}
	return doc.Lines
}

// changedAt locates an added or modified line in the working-tree change of
// path: its hunk and, for a modified line, the HEAD line it replaced.
func (a *App) changedAt(path string, line int) (index, oldNo int, ok bool) {
	file := findFile(a.changes.Files, path)
	if file == nil || file.Binary || file.Oversized || file.Status == "U" || file.Status == "R" {
		return 0, 0, false
	}
	for hi, h := range file.Hunks {
		var dels []int
		adds := 0
		for _, l := range h.Lines {
			switch l.Kind {
			case '-':
				if adds > 0 {
					dels, adds = nil, 0
				}
				dels = append(dels, l.OldNo)
			case '+':
				if l.NewNo == line {
					if adds < len(dels) {
						oldNo = dels[adds]
					}
					return hi, oldNo, true
				}
				adds++
			default:
				dels, adds = nil, 0
			}
		}
	}
	return 0, 0, false
}

// gutterContextMenu returns rows for a right-click on an editor line number.
func (a *App) gutterContextMenu(id string) ([]contextMenuRow, bool) {
	group, line, ok := gutterLineOf(id)
	if !ok {
		return nil, false
	}
	doc := a.gutterDoc(group)
	if doc == nil || line < 1 || line > len(a.gutterLines(doc)) {
		return nil, false
	}
	target := strconv.Itoa(group) + ":" + strconv.Itoa(line)
	row := func(verb, label string, enabled bool) contextMenuRow {
		return contextMenuRow{ID: gutterMenuPrefix + verb + ":" + target, Label: label, Enabled: enabled}
	}
	sep := contextMenuRow{Label: "-"}

	bp := "Toggle Breakpoint"
	rows := []contextMenuRow{row("bp", bp, true)}
	rows[0].Hint = "F9"
	if testNameOnLine(doc.Path, a.gutterLines(doc), line-1) != "" {
		rows = append(rows, row("test-run", "Run Test", true))
		if testLangOf(doc.Path) == testLangGo {
			rows = append(rows, row("test-debug", "Debug Test", true))
		}
	}
	if a.lineDiagnostic(doc.Path, line) >= 0 && group == 0 {
		rows = append(rows, row("fix", "Quick Fix…", true))
	}
	blame := "Git Blame"
	if a.blameOn {
		blame = "Hide Git Blame"
	}
	onDisk := a.ws != nil && !a.ws.Sample && a.ws.Root != ""
	rows = append(rows, sep,
		row("copy", "Copy Line", true),
		row("blame", blame, true),
		row("history", "Line History…", onDisk))
	if _, _, changed := a.changedAt(doc.Path, line); changed {
		// Line numbers come from the file on disk.
		clean := !a.isDirty(doc.Path)
		rows = append(rows, sep,
			row("stage", "Stage Line", clean),
			row("revert", "Revert Change", clean))
	}
	return rows, true
}

// gutterMenuAction runs a row returned by gutterContextMenu.
func (a *App) gutterMenuAction(ctx context.Context, id string) (bool, error) {
	// MenuAction asks here first, so the Explorer tool rows are routed too.
	if handled, err := a.explorerToolAction(ctx, id); handled {
		return true, err
	}
	rest, ok := strings.CutPrefix(id, gutterMenuPrefix)
	if !ok {
		return false, nil
	}
	verb, target, _ := strings.Cut(rest, ":")
	g, l, _ := strings.Cut(target, ":")
	group, err := strconv.Atoi(g)
	if err != nil {
		return true, nil
	}
	line, err := strconv.Atoi(l)
	if err != nil {
		return true, nil
	}
	doc := a.gutterDoc(group)
	if doc == nil || line < 1 || line > len(a.gutterLines(doc)) {
		return true, a.redrawMenuAction(ctx)
	}
	text := a.gutterLines(doc)[line-1]

	switch verb {
	case "bp":
		a.toggleBreakpointAt(doc.Path, line)
	case "copy":
		if err := ownframe.Write(strings.TrimSuffix(text, "\r")); err != nil {
			a.showToast("error", "Cannot copy line", err.Error())
		} else {
			a.showToast("success", "Line copied", doc.Path+":"+strconv.Itoa(line))
		}
	case "blame":
		a.setFocusGroup(group)
		a.toggleBlame()
	case "history":
		a.showLineHistory(doc.Path, line)
	case "fix":
		err = a.quickFixLine(ctx, line)
	case "test-run":
		a.runTestOnLine(ctx, doc.Path, a.gutterLines(doc), line-1)
	case "test-debug":
		err = a.debugGutterTest(ctx, doc.Path, testFuncName(doc.Path, text))
	case "stage", "revert":
		err = a.gutterChange(ctx, verb, doc.Path, line)
	}
	if err != nil {
		return true, err
	}
	a.refresh()
	return true, a.redrawMenuAction(ctx)
}

// gutterChange stages one line or asks to revert its change block, through
// the same paths the diff view uses. Those read the diff view's file, so it
// is pointed at path for the call and put back after.
func (a *App) gutterChange(ctx context.Context, verb, path string, line int) error {
	if a.scmGuard() || !a.useOwnerRepo(ctx, path) || a.isDirty(path) {
		return nil
	}
	index, oldNo, ok := a.changedAt(path, line)
	if !ok {
		return nil
	}
	onFile := func(fn func() error) error {
		savedPath, savedSource := a.diffPath, a.diffSource
		a.diffPath, a.diffSource = path, "working"
		defer func() { a.diffPath, a.diffSource = savedPath, savedSource }()
		return fn()
	}
	return onFile(func() error {
		if verb == "stage" {
			target, found := a.lineTargetFor(index, oldNo, line)
			if !found {
				return nil
			}
			return a.stageLines(ctx, target, false)
		}
		err := a.revertClickedBlock(ctx, index, "revert-line-"+strconv.Itoa(index)+"-0-"+strconv.Itoa(line))
		if proceed := a.confirmProceed; err == nil && a.confirmOpen && a.confirmKind == confirmRevertHunk && proceed != nil {
			a.confirmProceed = func(ctx context.Context) error {
				return onFile(func() error { return proceed(ctx) })
			}
		}
		return err
	})
}
