package app

// Undo history per file. The edit buffer lives only while a file is being
// edited, so leaving a tab used to throw its undo and redo records away. They
// are now parked per path when the buffer folds back into the document and
// handed back when the file is edited again, so Ctrl+Z still works after a
// tab switch. The records only fit the exact text they were made against, so
// a parked history is dropped when the file's text changed in between (an
// outside edit, a reload, a replace, a merge).

// undoParkLimit bounds how many files keep a parked history. The oldest goes
// first.
const undoParkLimit = 24

// parkedUndo is one file's history and the text it applies to.
type parkedUndo struct {
	text string
	undo []editRecord
	redo []editRecord
}

type undoPark struct {
	byPath map[string]*parkedUndo
	order  []string // oldest first
}

// parkUndo saves the live history of the file being edited.
func (a *App) parkUndo() {
	if a.edit == nil || (len(a.editUndo) == 0 && len(a.editRedo) == 0) {
		if a.edit != nil {
			a.dropParkedUndo(a.edit.Path)
		}

		return
	}

	path := a.edit.Path

	if a.undoPark.byPath == nil {
		a.undoPark.byPath = map[string]*parkedUndo{}
	}

	a.dropParkedUndo(path)

	a.undoPark.byPath[path] = &parkedUndo{
		text: a.edit.Text(),
		undo: append([]editRecord(nil), a.editUndo...),
		redo: append([]editRecord(nil), a.editRedo...),
	}
	a.undoPark.order = append(a.undoPark.order, path)

	for len(a.undoPark.order) > undoParkLimit {
		delete(a.undoPark.byPath, a.undoPark.order[0])
		a.undoPark.order = a.undoPark.order[1:]
	}
}

// restoreUndo gives the parked history back to a freshly opened buffer when
// its text still matches. It reports whether it did.
func (a *App) restoreUndo() bool {
	a.editUndo, a.editRedo = nil, nil

	if a.edit == nil {
		return false
	}

	parked := a.undoPark.byPath[a.edit.Path]
	if parked == nil {
		return false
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

// dropParkedUndo forgets one file's parked history.
func (a *App) dropParkedUndo(path string) {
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
