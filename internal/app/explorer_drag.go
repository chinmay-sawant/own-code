package app

import (
	"context"
	"strings"

	"github.com/chinmay-sawant/ownframe"
)

// treeDragState tracks a drag that started on an explorer row. Dropping on a
// folder (or beside a file) moves the row, or the whole multi-select it
// belongs to; holding Ctrl at the drop copies instead.
type treeDragState struct {
	Path    string
	StartX  float64
	StartY  float64
	X       float64
	Y       float64
	Started bool
	Moved   bool
	// Target is the folder the drop lands in ("" is the workspace root).
	// Valid is false while the pointer is over nothing droppable.
	Target string
	Valid  bool
}

// treeRowAction splits a row button action into its kind and path.
func treeRowAction(action string) (kind, path string, ok bool) {
	for _, prefix := range []string{"dir:", "open:"} {
		if rest, found := strings.CutPrefix(action, prefix); found && rest != "" {
			return strings.TrimSuffix(prefix, ":"), rest, true
		}
	}

	return "", "", false
}

func (a *App) startTreeDrag(box ownframe.Box) bool {
	if a.mode != "explorer" || a.confirmOpen || a.settingsOpen || a.paletteOpen || a.menuOpen || a.explorerInput.Open {
		return false
	}

	if a.ws == nil || a.ws.Sample || !isTreeRowID(box.ID) {
		return false
	}

	_, path, ok := treeRowAction(box.Action)
	if !ok {
		return false
	}

	if _, found := a.lookupTreePath(path); !found || a.ws.rootNode(path) != nil {
		return false
	}

	a.explDrag = &treeDragState{Path: path}

	return true
}

func (a *App) captureTreeDragPress(box ownframe.Box, x, y float64) bool {
	drag := a.explDrag
	if drag == nil {
		return false
	}

	_, path, ok := treeRowAction(box.Action)
	if !ok || path != drag.Path {
		return false
	}

	sx, sy := a.page.Scroll().ScrollOffset()
	drag.StartX, drag.StartY = x+float64(sx), y+float64(sy)
	drag.X, drag.Y = drag.StartX, drag.StartY
	drag.Started = true

	return true
}

// moveTreeDrag follows the pointer and resolves the folder under it. It
// reports whether the highlighted target changed.
func (a *App) moveTreeDrag(dx, dy float64) bool {
	drag := a.explDrag
	if drag == nil || !drag.Started {
		return false
	}

	drag.X += dx
	drag.Y += dy

	if !drag.Moved && (absFloat(drag.X-drag.StartX) > 4 || absFloat(drag.Y-drag.StartY) > 4) {
		drag.Moved = true
	}

	if !drag.Moved {
		return false
	}

	prevTarget, prevValid := drag.Target, drag.Valid
	drag.Target, drag.Valid = a.treeDropTarget(drag.X, drag.Y)

	return drag.Target != prevTarget || drag.Valid != prevValid
}

// treeDropTarget maps a pointer position to the destination folder.
func (a *App) treeDropTarget(x, y float64) (string, bool) {
	boxes := a.page.Boxes()

	pane, ok := findBoxID(boxes, "tree-pane")
	if !ok || x < pane.X || x > pane.X+pane.W || y < pane.Y || y > pane.Y+pane.H {
		return "", false
	}

	for _, box := range boxes {
		if !isTreeRowID(box.ID) || x < box.X || x > box.X+box.W || y < box.Y || y > box.Y+box.H {
			continue
		}

		kind, path, found := treeRowAction(box.Action)
		if !found {
			continue
		}

		dest := path
		if kind == "open" {
			dest = dirName(path)
		}

		return dest, a.treeDropAllowed(dest)
	}

	// Empty space below the rows is the workspace root.
	return "", a.treeDropAllowed("")
}

// treeDropSources are the paths the drag carries.
func (a *App) treeDropSources() []string {
	if a.explDrag == nil {
		return nil
	}

	return a.copyTargets(a.explDrag.Path)
}

// treeDropAllowed rejects a folder inside one of the dragged folders.
func (a *App) treeDropAllowed(dest string) bool {
	// The top level of a composite is the folder list, not a folder.
	if dest == "" && a.ws.composite() {
		return false
	}

	for _, src := range a.treeDropSources() {
		if dest == src || (dest != "" && strings.HasPrefix(dest, src+"/")) {
			return false
		}
	}

	return true
}

// finishTreeDrag runs the drop. A drag that never moved is a click and does
// nothing here.
func (a *App) finishTreeDrag(ctx context.Context) error {
	drag := a.explDrag
	if drag == nil {
		return nil
	}

	srcs := a.treeDropSources()
	a.explDrag = nil

	if !drag.Moved || !drag.Valid || len(srcs) == 0 {
		a.refresh()

		return a.page.Redraw(ctx)
	}

	return a.dropTreeSources(ctx, srcs, drag.Target, a.ctrl)
}

// dropTreeSources moves (or copies) srcs into dest through the paste engine,
// then puts back whatever Copy or Cut had staged before the drag.
func (a *App) dropTreeSources(ctx context.Context, srcs []string, dest string, copyIt bool) error {
	if !copyIt {
		moves := false

		for _, src := range srcs {
			if dirName(src) != dest {
				moves = true
			}
		}

		if !moves {
			a.refresh()

			return a.page.Redraw(ctx)
		}
	}

	var prev *PendingCopy

	if staged := stagedCopy(); staged != nil {
		cp := *staged
		cp.SrcPaths = append([]string(nil), staged.SrcPaths...)
		prev = &cp
	}

	a.stageExplorerCopies(srcs, !copyIt)
	err := a.pasteTreeCopy(ctx, dest)

	if prev != nil {
		stageCopies(prev.SrcPaths, prev.IsCut)
	} else {
		clearStagedCopy()
	}

	return err
}
