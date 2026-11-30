package lsp

import (
	"encoding/json"
	"testing"
)

func TestParseTextEdits(t *testing.T) {
	for _, raw := range []string{``, `null`} {
		edits, err := ParseTextEdits(json.RawMessage(raw))
		if err != nil || edits != nil {
			t.Fatalf("%q: edits %v err %v, want nothing", raw, edits, err)
		}
	}

	edits, err := ParseTextEdits(json.RawMessage(`[
		{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":3}},"newText":"abc"},
		{"range":{"start":{"line":2,"character":1},"end":{"line":2,"character":1}},"newText":"\n"}]`))
	if err != nil || len(edits) != 2 || edits[0].NewText != "abc" || edits[1].Range.Start.Line != 2 {
		t.Fatalf("edits = %+v, err %v", edits, err)
	}

	// An empty array is a valid "already formatted" answer.
	if edits, err = ParseTextEdits(json.RawMessage(`[]`)); err != nil || len(edits) != 0 {
		t.Fatalf("empty array: %v, %v", edits, err)
	}

	if _, err = ParseTextEdits(json.RawMessage(`{"not":"an array"}`)); err == nil {
		t.Fatal("a malformed reply was accepted")
	}
}

func TestFormattingCapabilities(t *testing.T) {
	cases := []struct {
		caps     string
		doc, rng bool
	}{
		{`{}`, false, false},
		{`{"documentFormattingProvider":true}`, true, false},
		{`{"documentFormattingProvider":false,"documentRangeFormattingProvider":true}`, false, true},
		// gopls style: an options object counts as supported.
		{`{"documentFormattingProvider":{"workDoneProgress":true},"documentRangeFormattingProvider":{}}`, true, true},
		{`{"documentFormattingProvider":null}`, false, false},
	}

	for _, c := range cases {
		client := &Client{}
		client.Result.Capabilities = json.RawMessage(c.caps)

		if got := client.SupportsFormatting(); got != c.doc {
			t.Errorf("%s: SupportsFormatting = %v, want %v", c.caps, got, c.doc)
		}

		if got := client.SupportsRangeFormatting(); got != c.rng {
			t.Errorf("%s: SupportsRangeFormatting = %v, want %v", c.caps, got, c.rng)
		}
	}
}

func TestFormattingOptionsWireFormat(t *testing.T) {
	raw, err := json.Marshal(FormattingOptions{TabSize: 4, InsertSpaces: false})
	if err != nil || string(raw) != `{"tabSize":4,"insertSpaces":false}` {
		t.Fatalf("options = %s, %v", raw, err)
	}
}
