package app

import "github.com/chinmay-sawant/own-code/internal/undolog"

// Undo history per file. The edit buffer lives only while a file is being
// edited, so leaving a tab used to throw its undo and redo records away. They
// are now parked per path when the buffer folds back into the document and
// handed back when the file is edited again, so Ctrl+Z still works after a
// tab switch. The records only fit the exact text they were made against, so
// a parked history is dropped when the file's text changed in between (an
// outside edit, a reload, a replace, a merge). persist_undo.go keeps the same
// records on disk, so a file evicted from here or a restarted app gets them
// back.

// undoParkLimit bounds how many files keep a parked history. The oldest goes
// first.
const undoParkLimit = 24

// parkedUndo is one file's history and the text it applies to.
type parkedUndo struct {
	text  string
	saved string         // text at the last save
	at    undolog.Record // caret and selections, for persist_undo.go
	undo  []editRecord
	redo  []editRecord
}

type undoPark struct {
	byPath map[string]*parkedUndo
	order  []string // oldest first
}

// parkUndo saves the live history of the file being edited.
func (a *App) parkUndo() {
	if a.edit == nil || (len(a.editUndo) == 0 && len(a.editRedo) == 0) {
		if a.edit != nil && (a.undoLoad == nil || a.undoLoad.path != a.edit.Path) {
			a.dropParkedUndo(a.edit.Path)
		}

		return
	}

	path := a.edit.Path

	if a.undoPark.byPath == nil {
		a.undoPark.byPath = map[string]*parkedUndo{}
	}

	a.unparkUndo(path)

	a.undoPark.byPath[path] = &parkedUndo{
		text:  a.edit.Text(),
		saved: a.edit.Original,
		at:    a.selectionRecord(),
		undo:  append([]editRecord(nil), a.editUndo...),
		redo:  append([]editRecord(nil), a.editRedo...),
	}
	a.undoPark.order = append(a.undoPark.order, path)

	for len(a.undoPark.order) > undoParkLimit {
		delete(a.undoPark.byPath, a.undoPark.order[0])
		a.undoPark.order = a.undoPark.order[1:]
	}

	a.checkpointUndo(path)
}

// restoreUndo gives the parked or stored history back to a freshly opened
// buffer when its text still matches. It reports whether it did.
func (a *App) restoreUndo() bool {
	a.editUndo, a.editRedo = nil, nil

	if a.edit == nil {
		return false
	}

	parked := a.undoPark.byPath[a.edit.Path]
	if parked == nil {
		return a.hydrateUndo()
	}

	if parked.text != a.edit.Text() {
		a.dropParkedUndo(a.edit.Path)

		return false
	}

	a.editUndo = append([]editRecord(nil), parked.undo...)
	a.editRedo = append([]editRecord(nil), parked.redo...)
	a.resetEditRun()

	return true
}

// dropParkedUndo invalidates one file's history, in memory and on disk.
func (a *App) dropParkedUndo(path string) {
	if a.edit != nil && a.edit.Path == path {
		a.editUndo, a.editRedo = nil, nil
		a.resetEditRun()
	}

	a.unparkUndo(path)
	a.deletePersistUndo(path)
}

// unparkUndo forgets one file's parked copy.
func (a *App) unparkUndo(path string) {
	if _, ok := a.undoPark.byPath[path]; !ok {
		return
	}

	delete(a.undoPark.byPath, path)

	for i, p := range a.undoPark.order {
		if p == path {
			a.undoPark.order = append(a.undoPark.order[:i], a.undoPark.order[i+1:]...)

			break
		}
	}
}
