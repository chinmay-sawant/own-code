package lsp

import (
	"context"
	"encoding/json"
)

// textDocument/implementation and the call hierarchy requests.

// SupportsImplementation reports implementationProvider.
func (c *Client) SupportsImplementation() bool {
	return c.capabilityFlag("implementationProvider", "")
}

// SupportsCallHierarchy reports callHierarchyProvider.
func (c *Client) SupportsCallHierarchy() bool {
	return c.capabilityFlag("callHierarchyProvider", "")
}

// Implementation requests textDocument/implementation at pos.
func (c *Client) Implementation(ctx context.Context, uri string, pos Position) ([]Location, error) {
	return c.gotoLocations(ctx, "textDocument/implementation", uri, pos)
}

// CallHierarchyItem is one function or method of a call hierarchy. Data is
// opaque and must be sent back unchanged with incoming/outgoing requests.
type CallHierarchyItem struct {
	Name           string          `json:"name"`
	Kind           int             `json:"kind"`
	Tags           []int           `json:"tags,omitempty"`
	Detail         string          `json:"detail,omitempty"`
	URI            string          `json:"uri"`
	Range          Range           `json:"range"`
	SelectionRange Range           `json:"selectionRange"`
	Data           json.RawMessage `json:"data,omitempty"`
}

// CallHierarchyIncomingCall is one caller; FromRanges lie in From's file.
type CallHierarchyIncomingCall struct {
	From       CallHierarchyItem `json:"from"`
	FromRanges []Range           `json:"fromRanges"`
}

// CallHierarchyOutgoingCall is one callee; FromRanges lie in the file of the
// item that was asked about.
type CallHierarchyOutgoingCall struct {
	To         CallHierarchyItem `json:"to"`
	FromRanges []Range           `json:"fromRanges"`
}

type callHierarchyParams struct {
	Item CallHierarchyItem `json:"item"`
}

// PrepareCallHierarchy requests textDocument/prepareCallHierarchy at pos.
func (c *Client) PrepareCallHierarchy(ctx context.Context, uri string, pos Position) ([]CallHierarchyItem, error) {
	var items []CallHierarchyItem

	err := c.Call(ctx, "textDocument/prepareCallHierarchy", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     pos,
	}, &items)

	return items, err
}

// IncomingCalls requests callHierarchy/incomingCalls for item.
func (c *Client) IncomingCalls(ctx context.Context, item CallHierarchyItem) ([]CallHierarchyIncomingCall, error) {
	var calls []CallHierarchyIncomingCall

	err := c.Call(ctx, "callHierarchy/incomingCalls", callHierarchyParams{item}, &calls)

	return calls, err
}

// OutgoingCalls requests callHierarchy/outgoingCalls for item.
func (c *Client) OutgoingCalls(ctx context.Context, item CallHierarchyItem) ([]CallHierarchyOutgoingCall, error) {
	var calls []CallHierarchyOutgoingCall

	err := c.Call(ctx, "callHierarchy/outgoingCalls", callHierarchyParams{item}, &calls)

	return calls, err
}
