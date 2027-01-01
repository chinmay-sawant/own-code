package lsp

import (
	"encoding/json"
	"testing"
)

// Opaque data must round-trip, or servers reject incomingCalls.
func TestCallHierarchyItemKeepsData(t *testing.T) {
	in := `{"name":"f","kind":12,"uri":"file:///a.go","range":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}},"selectionRange":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}},"data":{"k":1}}`

	var item CallHierarchyItem
	if err := json.Unmarshal([]byte(in), &item); err != nil {
		t.Fatal(err)
	}

	out, err := json.Marshal(callHierarchyParams{item})
	if err != nil {
		t.Fatal(err)
	}

	if want := `{"item":` + in + `}`; string(out) != want {
		t.Fatalf("got %s\nwant %s", out, want)
	}
}
