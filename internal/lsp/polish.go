package lsp

import (
	"context"
	"encoding/json"
)

// Semantic tokens, inlay hints and folding ranges: the editor-polish requests
// of LSP. All three are optional; a server advertises each as a capability.

// SemanticLegend maps token type and modifier indexes to names.
type SemanticLegend struct {
	TokenTypes     []string `json:"tokenTypes"`
	TokenModifiers []string `json:"tokenModifiers"`
}

// SemanticToken is one decoded token. Start and Length are UTF-16 code units
// on Line, as the protocol sends them.
type SemanticToken struct {
	Line      int
	Start     int
	Length    int
	Type      string
	Modifiers []string
}

// SupportsSemanticTokens reports a full-document semantic token provider.
func (c *Client) SupportsSemanticTokens() bool {
	if !c.capabilityFlag("semanticTokensProvider", "") {
		return false
	}

	var caps map[string]json.RawMessage
	if json.Unmarshal(c.Result.Capabilities, &caps) != nil {
		return false
	}

	var opts struct {
		Full json.RawMessage `json:"full"`
	}

	if json.Unmarshal(caps["semanticTokensProvider"], &opts) != nil {
		return false
	}

	full := string(opts.Full)

	return full != "" && full != "false" && full != "null"
}

// SemanticLegend reads the legend the server declared at initialize.
func (c *Client) SemanticLegend() SemanticLegend {
	var caps map[string]json.RawMessage
	if json.Unmarshal(c.Result.Capabilities, &caps) != nil {
		return SemanticLegend{}
	}

	var provider struct {
		Legend SemanticLegend `json:"legend"`
	}

	_ = json.Unmarshal(caps["semanticTokensProvider"], &provider)

	return provider.Legend
}

// DecodeSemanticTokens expands the relative integer encoding: groups of five
// (deltaLine, deltaStart, length, type, modifierBits).
func DecodeSemanticTokens(data []uint32, legend SemanticLegend) []SemanticToken {
	out := make([]SemanticToken, 0, len(data)/5)
	line, start := 0, 0

	for i := 0; i+4 < len(data); i += 5 {
		deltaLine, deltaStart := int(data[i]), int(data[i+1])
		if deltaLine > 0 {
			line += deltaLine
			start = deltaStart
		} else {
			start += deltaStart
		}

		tok := SemanticToken{Line: line, Start: start, Length: int(data[i+2])}

		if t := int(data[i+3]); t < len(legend.TokenTypes) {
			tok.Type = legend.TokenTypes[t]
		}

		for bit, name := range legend.TokenModifiers {
			if data[i+4]&(1<<uint(bit)) != 0 {
				tok.Modifiers = append(tok.Modifiers, name)
			}
		}

		out = append(out, tok)
	}

	return out
}

// SemanticTokens requests textDocument/semanticTokens/full and decodes it.
func (c *Client) SemanticTokens(ctx context.Context, uri string) ([]SemanticToken, error) {
	var res struct {
		Data []uint32 `json:"data"`
	}

	p := map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}
	if err := c.Call(ctx, "textDocument/semanticTokens/full", p, &res); err != nil {
		return nil, err
	}

	return DecodeSemanticTokens(res.Data, c.SemanticLegend()), nil
}

// InlayHint is one hint to draw in the text. Label is the joined label parts.
type InlayHint struct {
	Position     Position
	Label        string
	Kind         int // 1 type, 2 parameter
	PaddingLeft  bool
	PaddingRight bool
}

// UnmarshalJSON accepts a string label or an array of label parts.
func (h *InlayHint) UnmarshalJSON(data []byte) error {
	var raw struct {
		Position     Position        `json:"position"`
		Label        json.RawMessage `json:"label"`
		Kind         int             `json:"kind"`
		PaddingLeft  bool            `json:"paddingLeft"`
		PaddingRight bool            `json:"paddingRight"`
	}

	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	h.Position, h.Kind, h.PaddingLeft, h.PaddingRight = raw.Position, raw.Kind, raw.PaddingLeft, raw.PaddingRight

	var label string
	if json.Unmarshal(raw.Label, &label) == nil {
		h.Label = label

		return nil
	}

	var parts []struct {
		Value string `json:"value"`
	}

	if json.Unmarshal(raw.Label, &parts) == nil {
		for _, part := range parts {
			h.Label += part.Value
		}
	}

	return nil
}

// SupportsInlayHints reports inlayHintProvider.
func (c *Client) SupportsInlayHints() bool { return c.capabilityFlag("inlayHintProvider", "") }

// InlayHints requests textDocument/inlayHint for r.
func (c *Client) InlayHints(ctx context.Context, uri string, r Range) ([]InlayHint, error) {
	var hints []InlayHint

	p := map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}, "range": r}
	if err := c.Call(ctx, "textDocument/inlayHint", p, &hints); err != nil {
		return nil, err
	}

	return hints, nil
}

// FoldingRange is one server-provided region. EndLine is the last line of the
// region (zero-based, inclusive).
type FoldingRange struct {
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Kind      string `json:"kind,omitempty"`
}

// SupportsFoldingRanges reports foldingRangeProvider.
func (c *Client) SupportsFoldingRanges() bool { return c.capabilityFlag("foldingRangeProvider", "") }

// FoldingRanges requests textDocument/foldingRange.
func (c *Client) FoldingRanges(ctx context.Context, uri string) ([]FoldingRange, error) {
	var ranges []FoldingRange

	p := map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}
	if err := c.Call(ctx, "textDocument/foldingRange", p, &ranges); err != nil {
		return nil, err
	}

	return ranges, nil
}
