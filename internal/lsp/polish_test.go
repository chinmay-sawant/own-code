package lsp

import (
	"encoding/json"
	"testing"
)

func TestDecodeSemanticTokensRelativeEncoding(t *testing.T) {
	legend := SemanticLegend{TokenTypes: []string{"namespace", "function", "variable"}, TokenModifiers: []string{"declaration", "readonly"}}
	// line 0: "package" at 0 len 7 (namespace); then on the same line start +8 len 4 (function, declaration)
	// line 2: start 3 len 1 (variable, declaration+readonly)
	data := []uint32{0, 0, 7, 0, 0, 0, 8, 4, 1, 1, 2, 3, 1, 2, 3}

	got := DecodeSemanticTokens(data, legend)
	if len(got) != 3 {
		t.Fatalf("tokens = %+v", got)
	}

	if got[0].Line != 0 || got[0].Start != 0 || got[0].Length != 7 || got[0].Type != "namespace" {
		t.Fatalf("first = %+v", got[0])
	}

	if got[1].Line != 0 || got[1].Start != 8 || got[1].Type != "function" || len(got[1].Modifiers) != 1 || got[1].Modifiers[0] != "declaration" {
		t.Fatalf("second = %+v", got[1])
	}

	if got[2].Line != 2 || got[2].Start != 3 || len(got[2].Modifiers) != 2 {
		t.Fatalf("third = %+v", got[2])
	}
}

func TestPolishCapabilities(t *testing.T) {
	c := &Client{}
	c.Result.Capabilities = json.RawMessage(`{"semanticTokensProvider":{"legend":{"tokenTypes":["class"],"tokenModifiers":[]},"full":true},"inlayHintProvider":true,"foldingRangeProvider":{}}`)

	if !c.SupportsSemanticTokens() || !c.SupportsInlayHints() || !c.SupportsFoldingRanges() {
		t.Fatal("capabilities not detected")
	}

	if legend := c.SemanticLegend(); len(legend.TokenTypes) != 1 || legend.TokenTypes[0] != "class" {
		t.Fatalf("legend = %+v", legend)
	}

	none := &Client{}
	none.Result.Capabilities = json.RawMessage(`{"semanticTokensProvider":{"legend":{},"range":true}}`)

	if none.SupportsSemanticTokens() || none.SupportsInlayHints() || none.SupportsFoldingRanges() {
		t.Fatal("a range-only provider must not count as full support")
	}
}

func TestInlayHintLabelShapes(t *testing.T) {
	var hints []InlayHint

	raw := `[{"position":{"line":1,"character":4},"label":"x:","kind":2,"paddingRight":true},
	{"position":{"line":2,"character":0},"label":[{"value":": "},{"value":"int"}],"kind":1}]`
	if err := json.Unmarshal([]byte(raw), &hints); err != nil {
		t.Fatal(err)
	}

	if len(hints) != 2 || hints[0].Label != "x:" || !hints[0].PaddingRight || hints[1].Label != ": int" || hints[1].Kind != 1 {
		t.Fatalf("hints = %+v", hints)
	}
}
