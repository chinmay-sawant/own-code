package lsp

import (
	"context"
	"encoding/json"
	"fmt"
)

// This file holds the formatting requests: textDocument/formatting and
// textDocument/rangeFormatting. Both answer with TextEdits against the text
// the server holds, which ApplyEdits turns into the formatted text.

// FormattingOptions is the subset of the LSP options own-code sends: the
// file's indentation, so the server formats the way the editor indents.
type FormattingOptions struct {
	TabSize      int  `json:"tabSize"`
	InsertSpaces bool `json:"insertSpaces"`
}

// SupportsFormatting reports documentFormattingProvider.
func (c *Client) SupportsFormatting() bool {
	return c.capabilityFlag("documentFormattingProvider", "")
}

// SupportsRangeFormatting reports documentRangeFormattingProvider.
func (c *Client) SupportsRangeFormatting() bool {
	return c.capabilityFlag("documentRangeFormattingProvider", "")
}

// ParseTextEdits decodes a formatting reply: a TextEdit array, or null when
// the server has nothing to change.
func ParseTextEdits(raw json.RawMessage) ([]TextEdit, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	var edits []TextEdit
	if err := json.Unmarshal(raw, &edits); err != nil {
		return nil, fmt.Errorf("lsp: formatting reply: %w", err)
	}

	return edits, nil
}

// Formatting requests textDocument/formatting for the whole document.
func (c *Client) Formatting(ctx context.Context, uri string, opts FormattingOptions) ([]TextEdit, error) {
	p := map[string]any{
		"textDocument": TextDocumentIdentifier{URI: uri},
		"options":      opts,
	}

	var raw json.RawMessage
	if err := c.Call(ctx, "textDocument/formatting", p, &raw); err != nil {
		return nil, err
	}

	return ParseTextEdits(raw)
}

// RangeFormatting requests textDocument/rangeFormatting for r.
func (c *Client) RangeFormatting(ctx context.Context, uri string, r Range, opts FormattingOptions) ([]TextEdit, error) {
	p := map[string]any{
		"textDocument": TextDocumentIdentifier{URI: uri},
		"range":        r,
		"options":      opts,
	}

	var raw json.RawMessage
	if err := c.Call(ctx, "textDocument/rangeFormatting", p, &raw); err != nil {
		return nil, err
	}

	return ParseTextEdits(raw)
}
