package mcptools

import (
	"bytes"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Providers accept different parts of JSON Schema: OpenAI and Anthropic want a
// plain object at the top (no oneOf/anyOf/allOf), Gemini rejects or ignores many
// keywords, and OpenAI wants "properties" on objects and "items" on arrays. So a
// server's schema is rewritten into the small subset they all take, instead of
// being passed through. The server still validates the real one.

const (
	maxSchemaIn    = 256 * 1024
	maxSchemaOut   = 16 * 1024
	maxSchemaDepth = 8
	maxSchemaNodes = 500
	maxPropDesc    = 500
)

var propKey = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`) // Anthropic's rule

const emptySchema = `{"type":"object","properties":{}}`

type rewriter struct {
	defs  map[string]any
	nodes int
	desc  bool
	bad   bool // a required property cannot be expressed
}

// portableSchema returns the rewritten schema and its required top-level
// properties. ok is false when the tool could not be called through it.
func portableSchema(raw json.RawMessage) (schema json.RawMessage, required []string, ok bool) {
	var root map[string]any
	if len(raw) > maxSchemaIn || len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &root) != nil || root == nil {
		return json.RawMessage(emptySchema), nil, true
	}
	defs := map[string]any{}
	for _, key := range []string{"$defs", "definitions"} {
		m, _ := root[key].(map[string]any)
		for name, v := range m {
			defs["#/"+key+"/"+name] = v
		}
	}
	for _, desc := range []bool{true, false} {
		w := &rewriter{defs: defs, desc: desc}
		props, req := w.object(root, 0)
		if w.bad {
			return nil, nil, false
		}
		// At the top, unions cannot be kept: offer every member's properties.
		for _, key := range []string{"anyOf", "oneOf"} {
			members, _ := root[key].([]any)
			for _, member := range members {
				if m, isMap := member.(map[string]any); isMap {
					more, _ := w.object(m, 1)
					for k, v := range more {
						if _, dup := props[k]; !dup {
							props[k] = v
						}
					}
				}
			}
		}
		out := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			out["required"] = req
		}
		if b, err := encode(out, ""); err == nil && len(b) <= maxSchemaOut {
			return b, req, true
		}
	}
	return nil, nil, false
}

// object collects the properties and required names of n, following allOf and $ref.
func (w *rewriter) object(n map[string]any, depth int) (map[string]any, []string) {
	props, want := map[string]any{}, []string{}
	var walk func(n map[string]any, depth int)
	walk = func(n map[string]any, depth int) {
		if w.nodes++; depth > maxSchemaDepth || w.nodes > maxSchemaNodes {
			return
		}
		if ref, _ := n["$ref"].(string); ref != "" {
			if target, ok := w.defs[ref].(map[string]any); ok {
				walk(target, depth+1)
			}
		}
		all, _ := n["allOf"].([]any)
		for _, member := range all {
			if m, ok := member.(map[string]any); ok {
				walk(m, depth+1)
			}
		}
		own, _ := n["properties"].(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(own)) {
			if propKey.MatchString(k) {
				props[k] = w.node(own[k], depth+1)
			}
		}
		req, _ := n["required"].([]any)
		for _, v := range req {
			if k, ok := v.(string); ok {
				want = append(want, k)
			}
		}
	}
	walk(n, depth)
	var required []string
	for _, k := range want {
		if !propKey.MatchString(k) {
			w.bad = true
		} else if _, ok := props[k]; ok && !slices.Contains(required, k) {
			required = append(required, k)
		}
	}
	return props, required
}

// node rewrites one subschema. An empty result accepts any value.
func (w *rewriter) node(v any, depth int) map[string]any {
	out := map[string]any{}
	n, ok := v.(map[string]any)
	if w.nodes++; !ok || depth > maxSchemaDepth || w.nodes > maxSchemaNodes {
		return out
	}
	if ref, _ := n["$ref"].(string); ref != "" {
		if target, ok := w.defs[ref]; ok {
			out = w.node(target, depth+1)
		}
	}
	if d, _ := n["description"].(string); d != "" && w.desc {
		out["description"] = clip(clean(d), maxPropDesc)
	}
	for _, key := range []string{"anyOf", "oneOf"} {
		members, _ := n[key].([]any)
		var kept []map[string]any
		for _, m := range members {
			if mm, ok := m.(map[string]any); ok && mm["type"] != "null" {
				kept = append(kept, w.node(mm, depth+1))
			}
		}
		switch {
		case len(kept) == 1: // usually "X or null"
			for k, v := range kept[0] {
				out[k] = v
			}
		case len(kept) > 1:
			out["anyOf"] = kept
			return out
		}
	}
	typ, _ := n["type"].(string)
	if list, ok := n["type"].([]any); ok {
		var names []string
		for _, t := range list {
			if s, ok := t.(string); ok && s != "null" {
				names = append(names, s)
			}
		}
		if len(names) == 1 {
			typ = names[0]
		}
	}
	if typ == "" {
		typ, _ = out["type"].(string)
	}
	if typ == "" && n["properties"] != nil {
		typ = "object"
	}
	switch typ {
	case "object":
		// A map with arbitrary keys has no properties; providers want the field anyway.
		props, req := w.object(n, depth)
		if prev, ok := out["properties"].(map[string]any); !ok || len(props) > len(prev) {
			out["properties"] = props
			if len(req) > 0 {
				out["required"] = req
			}
		}
	case "array":
		if items, ok := n["items"]; ok {
			out["items"] = w.node(items, depth+1)
		} else if out["items"] == nil {
			out["items"] = map[string]any{}
		}
	case "string", "number", "integer", "boolean":
	default:
		return out
	}
	out["type"] = typ
	if values, ok := n["enum"].([]any); ok && typ == "string" {
		var names []string
		for _, e := range values {
			if s, ok := e.(string); ok && strings.TrimSpace(s) != "" {
				names = append(names, s)
			}
		}
		if len(names) > 0 {
			out["enum"] = names
		}
	}
	return out
}
