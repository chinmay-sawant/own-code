package lsp

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestParsePrepareRename(t *testing.T) {
	if _, ok := ParsePrepareRename(json.RawMessage(`null`)); ok {
		t.Fatal("null must refuse")
	}

	r, ok := ParsePrepareRename(json.RawMessage(`{"start":{"line":1,"character":2},"end":{"line":1,"character":5}}`))
	if !ok || r.Range == nil || r.Range.End.Character != 5 {
		t.Fatalf("bare range = %+v ok=%v", r, ok)
	}

	r, ok = ParsePrepareRename(json.RawMessage(`{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":3}},"placeholder":"foo"}`))
	if !ok || r.Placeholder != "foo" {
		t.Fatalf("placeholder = %+v", r)
	}

	if _, ok = ParsePrepareRename(json.RawMessage(`{"defaultBehavior":true}`)); !ok {
		t.Fatal("defaultBehavior must be accepted")
	}
}

func TestParseSignatureHelp(t *testing.T) {
	if ParseSignatureHelp(json.RawMessage(`null`)) != nil {
		t.Fatal("null")
	}

	h := ParseSignatureHelp(json.RawMessage(`{"signatures":[{"label":"f(a int, b string)","documentation":{"kind":"markdown","value":"doc"},"parameters":[{"label":"a int"},{"label":[9,17]}]}],"activeParameter":1}`))
	if h == nil || len(h.Signatures) != 1 || h.ActiveParameter != 1 || h.Signatures[0].Documentation != "doc" {
		t.Fatalf("help = %+v", h)
	}

	p := h.Signatures[0].Parameters
	if p[0].Start != 2 || p[0].End != 7 || p[1].Label != "b string" || p[1].Start != 9 {
		t.Fatalf("params = %+v", p)
	}
}

func TestParseCodeActions(t *testing.T) {
	raw := `[{"title":"Fix import","kind":"quickfix","isPreferred":true,"edit":{"changes":{"file:///a.go":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}},"newText":"x"}]}}},
	{"title":"Run","command":"do.it","arguments":[1]},
	{"title":"Nested","command":{"title":"Nested","command":"c2"}},
	{"title":"Off","disabled":{"reason":"no"}},{"kind":"x"}]`

	got := ParseCodeActions(json.RawMessage(raw))
	if len(got) != 4 {
		t.Fatalf("got %d: %+v", len(got), got)
	}

	if got[0].Edit == nil || !got[0].IsPreferred || got[1].Command == nil || got[1].Command.Command != "do.it" ||
		got[2].Command == nil || got[2].Command.Command != "c2" || !got[3].Disabled {
		t.Fatalf("actions = %+v", got)
	}
}

func TestCompletionResolveCapabilityAndDocs(t *testing.T) {
	c := &Client{}
	c.Result.Capabilities = json.RawMessage(`{"completionProvider":{"resolveProvider":true}}`)

	if !c.SupportsCompletionResolve() {
		t.Fatal("SupportsCompletionResolve must be true")
	}

	c.Result.Capabilities = json.RawMessage(`{"completionProvider":{"resolveProvider":false}}`)
	if c.SupportsCompletionResolve() {
		t.Fatal("SupportsCompletionResolve must be false")
	}

	items := ParseCompletion(json.RawMessage(`[
		{"label":"alpha","documentation":"plain doc","data":{"id":1}},
		{"label":"beta","documentation":{"kind":"markdown","value":"**md** doc"}}
	]`))
	if len(items) != 2 || items[0].Documentation != "plain doc" || items[1].Documentation != "**md** doc" {
		t.Fatalf("items = %+v", items)
	}

	if len(items[0].Raw) == 0 {
		t.Fatal("Raw must be preserved for completionItem/resolve")
	}
}

func TestResolveCompletionRoundTrip(t *testing.T) {
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	srv := NewConn(sr, sw)

	var seenParams json.RawMessage

	go func() {
		defer func() { _ = sw.Close() }()

		for {
			m, err := srv.Read()
			if err != nil {
				return
			}

			switch m.Method {
			case "completionItem/resolve":
				seenParams = m.Params

				var req struct {
					Label string `json:"label"`
				}
				_ = json.Unmarshal(m.Params, &req)

				if req.Label == "fail" {
					_ = srv.Write(&Message{ID: m.ID, Error: &ResponseError{Code: -32603, Message: "boom"}})
					continue
				}

				_ = srv.Write(&Message{
					ID: m.ID,
					Result: json.RawMessage(`{
						"label":"Println",
						"detail":"func(a ...any) (n int, err error)",
						"documentation":{"kind":"markdown","value":"Println formats using default formats."},
						"additionalTextEdits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"newText":"import \"fmt\"\n"}]
					}`),
				})
			case "shutdown":
				_ = srv.Write(&Message{ID: m.ID, Result: json.RawMessage("null")})
			case "exit":
				return
			}
		}
	}()

	c := NewClient(cr, cw, Options{})
	t.Cleanup(c.Close)

	items := ParseCompletion(json.RawMessage(`[{"label":"Println","kind":3,"insertText":"Println($1)","insertTextFormat":2,"data":{"id":"p1"},"extraField":"keep"}]`))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resolved, err := c.ResolveCompletion(ctx, items[0])
	if err != nil {
		t.Fatalf("ResolveCompletion: %v", err)
	}

	if !json.Valid(seenParams) || string(seenParams) == "" || !strings.Contains(string(seenParams), `"extraField":"keep"`) {
		t.Fatalf("resolve params did not round-trip Raw: %s", seenParams)
	}

	if resolved.Label != "Println" || resolved.Kind != 3 || resolved.InsertText != "Println($1)" {
		t.Fatalf("base fields lost: %+v", resolved)
	}

	if resolved.Detail != "func(a ...any) (n int, err error)" ||
		resolved.Documentation != "Println formats using default formats." ||
		len(resolved.AdditionalTextEdits) != 1 ||
		resolved.AdditionalTextEdits[0].NewText != "import \"fmt\"\n" {
		t.Fatalf("resolved fields = %+v", resolved)
	}

	orig := CompletionItem{Label: "fail", Detail: "orig"}
	gotErrItem, err := c.ResolveCompletion(ctx, orig)
	if err == nil || gotErrItem.Label != "fail" || gotErrItem.Detail != "orig" {
		t.Fatalf("error fallback = %+v err=%v", gotErrItem, err)
	}
}
