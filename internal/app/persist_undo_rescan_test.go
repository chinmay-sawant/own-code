package app

import "testing"

// A full rescan replaces the workspace; persistent undo must come with it.
func TestPersistentUndoSurvivesRescan(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.go", "package a\n")
	ws, err := loadDiskWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	next, err := loadDiskWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	ws.undo = &persistUndo{}
	a := &App{ws: ws}
	a.installRescan(next, workspaceDelta{})
	if a.ws.undo != ws.undo {
		t.Fatal("persistent undo dropped by rescan")
	}
}
