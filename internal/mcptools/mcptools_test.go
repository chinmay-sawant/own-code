package mcptools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/agentbridge"
	"github.com/chinmay-sawant/own-code/internal/agentstore"
	"github.com/chinmay-sawant/own-code/internal/agenttools"
	"github.com/chinmay-sawant/own-code/internal/mcp"
	"github.com/chinmay-sawant/own-code/internal/mcptools"
)

type fake struct {
	status []mcp.ServerStatus
	res    mcp.Result
	err    error
	calls  []string
}

func (f *fake) Status() []mcp.ServerStatus { return f.status }

func (f *fake) Call(_ context.Context, server, tool string, args json.RawMessage) (mcp.Result, error) {
	f.calls = append(f.calls, server+"/"+tool+" "+string(args))
	return f.res, f.err
}

func ready(name string, tools ...mcp.Tool) mcp.ServerStatus {
	return mcp.ServerStatus{Name: name, State: mcp.StateReady, Tools: tools}
}

func on(name string) mcp.ServerConfig { return mcp.ServerConfig{Name: name, Enabled: true} }

func base(t *testing.T) agent.ToolRegistry {
	t.Helper()
	r, err := agentbridge.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mcpSpecs(r agent.ToolRegistry) map[string]agent.ToolDefinition {
	out := map[string]agent.ToolDefinition{}
	for _, s := range r.Specs() {
		if mcptools.IsMCPTool(s.Name) {
			out[s.Name] = s
		}
	}
	return out
}

func approval(p agent.PreparedCall) agent.ToolApproval {
	return agent.ToolApproval{SessionID: "s", TurnID: "t", CallID: "c", ArgsHash: p.ArgsHash, Granted: true}
}

func TestOfferedToolsAndRefusals(t *testing.T) {
	x := mcp.Tool{Name: "x"}
	f := &fake{status: []mcp.ServerStatus{
		ready("a", x, mcp.Tool{Name: "off"}, mcp.Tool{Name: "free"}),
		{Name: "starting", State: mcp.StateStarting, Tools: []mcp.Tool{x}},
		ready("disabled", x),
		ready("unconfigured", x),
	}}
	b := base(t)
	r := mcptools.Wrap(b, f, []mcp.ServerConfig{
		{Name: "a", Enabled: true, DisabledTools: []string{"off"}, AllowTools: []string{"free"}},
		on("starting"), {Name: "disabled"},
	})
	got := mcpSpecs(r)
	if len(got) != 2 || !got["mcp__a__x"].NeedsApproval || got["mcp__a__free"].NeedsApproval {
		t.Fatalf("specs = %+v", got)
	}
	for _, name := range []string{"mcp__a__off", "mcp__disabled__x", "mcp__starting__x", "mcp__unconfigured__x", "mcp__nope__x", "nope"} {
		if _, err := r.Prepare(name, nil); !errors.Is(err, agenttools.ErrUnknownTool) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	// Built-in tools are passed through unchanged.
	if !reflect.DeepEqual(r.Specs()[:len(b.Specs())], b.Specs()) {
		t.Fatal("base specs changed")
	}
	want, _ := b.Prepare("run_shell", json.RawMessage(`{"command":"echo hi"}`))
	p, err := r.Prepare("run_shell", json.RawMessage(`{"command":"echo hi"}`))
	if err != nil || !p.NeedsApproval || p.ArgsHash != want.ArgsHash || p.Summary != want.Summary {
		t.Fatalf("%+v %v", p, err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestNamesValidAndDistinct(t *testing.T) {
	long := strings.Repeat("n", 100)
	f := &fake{status: []mcp.ServerStatus{
		ready("s", mcp.Tool{Name: "a.b"}, mcp.Tool{Name: "a/b"}, mcp.Tool{Name: "a_b"}, mcp.Tool{Name: long + "1"}, mcp.Tool{Name: long + "2"}, mcp.Tool{Name: "é"}),
		ready("a", mcp.Tool{Name: "_b"}),
		ready("a_", mcp.Tool{Name: "b"}),
		ready("my server", mcp.Tool{Name: "t"}),
		ready("my_server", mcp.Tool{Name: "t"}),
	}}
	cfgs := []mcp.ServerConfig{on("s"), on("a"), on("a_"), on("my server"), on("my_server"), on("s")}
	got := mcpSpecs(mcptools.Wrap(base(t), f, cfgs))
	if len(got) != 10 {
		t.Fatalf("%d names: %v", len(got), got)
	}
	valid := regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	for name := range got {
		if !valid.MatchString(name) {
			t.Fatalf("invalid name %q", name)
		}
	}
	if _, ok := got["mcp__s__a_b"]; !ok {
		t.Fatal("exact name not kept")
	}
}

func TestToolCountBounded(t *testing.T) {
	var tools []mcp.Tool
	for i := range 500 {
		tools = append(tools, mcp.Tool{Name: fmt.Sprint("t", i), Description: strings.Repeat("d", 5000)})
	}
	r := mcptools.Wrap(base(t), &fake{status: []mcp.ServerStatus{ready("s", tools...)}}, []mcp.ServerConfig{on("s")})
	if n := len(r.Specs()); n != 128 {
		t.Fatalf("specs = %d", n)
	}
	for _, s := range mcpSpecs(r) {
		if len(s.Description) > 1000 {
			t.Fatalf("description %d bytes", len(s.Description))
		}
	}
}

func TestSchemaRewrittenForProviders(t *testing.T) {
	schema := `{"$schema":"x","$defs":{"P":{"type":"object","properties":{"n":{"type":"integer"}}}},
	 "type":"object","additionalProperties":false,
	 "allOf":[{"properties":{"z":{"type":"string"}},"required":["z"]}],
	 "anyOf":[{"properties":{"u":{"type":"boolean"}},"required":["u"]}],
	 "properties":{
	  "ref":{"$ref":"#/$defs/P"},
	  "nul":{"anyOf":[{"type":"string","format":"uri","pattern":"a+"},{"type":"null"}],"default":null},
	  "multi":{"type":["array","null"]},
	  "en":{"type":"string","enum":["a","b",""]},
	  "num":{"type":"integer","enum":[1,2]},
	  "bad key!":{"type":"string"}},
	 "required":["ref","missing"]}`
	want := `{"type":"object","required":["z","ref"],"properties":{
	  "z":{"type":"string"},"u":{"type":"boolean"},
	  "ref":{"type":"object","properties":{"n":{"type":"integer"}}},
	  "nul":{"type":"string"},"multi":{"type":"array","items":{}},
	  "en":{"type":"string","enum":["a","b"]},"num":{"type":"integer"}}}`
	f := &fake{status: []mcp.ServerStatus{ready("s",
		mcp.Tool{Name: "a", InputSchema: json.RawMessage(schema)},
		mcp.Tool{Name: "none"},
		mcp.Tool{Name: "junk", InputSchema: json.RawMessage(`[1]`)},
		mcp.Tool{Name: "uncallable", InputSchema: json.RawMessage(`{"properties":{"a b":{}},"required":["a b"]}`)},
		mcp.Tool{Name: "loop", InputSchema: json.RawMessage(`{"$defs":{"L":{"type":"object","properties":{"a":{"$ref":"#/$defs/L"},"b":{"$ref":"#/$defs/L"}}}},"properties":{"x":{"$ref":"#/$defs/L"}}}`)},
	)}}
	got := mcpSpecs(mcptools.Wrap(base(t), f, []mcp.ServerConfig{on("s")}))
	var g, w any
	if err := json.Unmarshal(got["mcp__s__a"].Schema, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("schema = %s", got["mcp__s__a"].Schema)
	}
	for _, name := range []string{"mcp__s__none", "mcp__s__junk"} {
		if s := string(got[name].Schema); s != `{"type":"object","properties":{}}` {
			t.Fatalf("%s = %s", name, s)
		}
	}
	if _, ok := got["mcp__s__uncallable"]; ok {
		t.Fatal("uncallable tool offered")
	}
	if n := len(got["mcp__s__loop"].Schema); n == 0 || n > 16*1024 {
		t.Fatalf("recursive schema = %d bytes", n)
	}
}

func TestArgumentsAndSummary(t *testing.T) {
	f := &fake{status: []mcp.ServerStatus{ready("s", mcp.Tool{Name: "t", InputSchema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`)})}}
	r := mcptools.Wrap(base(t), f, []mcp.ServerConfig{on("s")})
	for _, bad := range []string{``, `[]`, `null`, `{"x":1}`, `{"q":1} {}`, `{"q":"` + strings.Repeat("a", 70000) + `"}`} {
		if _, err := r.Prepare("mcp__s__t", json.RawMessage(bad)); !errors.Is(err, agenttools.ErrInvalidArgs) {
			t.Fatalf("%.20q: err = %v", bad, err)
		}
	}
	p, err := r.Prepare("mcp__s__t", json.RawMessage("{\"z\":9007199254740993, \"q\":\"<a>\u202e\", \"q\":\"last\u202e\"}"))
	if err != nil {
		t.Fatal(err)
	}
	if string(p.Args) != "{\"q\":\"last\u202e\",\"z\":9007199254740993}" {
		t.Fatalf("args = %q", p.Args)
	}
	if strings.ContainsRune(p.Summary, '\u202e') || !strings.Contains(p.Summary, `last\u{202e}`) || !strings.Contains(p.Summary, `"s"`) {
		t.Fatalf("summary = %q", p.Summary)
	}
	big, err := r.Prepare("mcp__s__t", json.RawMessage(`{"q":"`+strings.Repeat("a", 20000)+`"}`))
	if err != nil || len(big.Summary) > 4096 || !strings.Contains(big.Summary, "too long to show") {
		t.Fatalf("%d %v", len(big.Summary), err)
	}
}

func TestExecuteNeedsApproval(t *testing.T) {
	f := &fake{status: []mcp.ServerStatus{ready("s", mcp.Tool{Name: "t"})}, res: mcp.Result{Text: "ok"}}
	r := mcptools.Wrap(base(t), f, []mcp.ServerConfig{on("s")})
	p, _ := r.Prepare("mcp__s__t", json.RawMessage(`{}`))
	stale := approval(p)
	stale.ArgsHash = "other"
	for _, a := range []agent.ToolApproval{{}, stale} {
		if _, err := p.Execute(context.Background(), a); err == nil {
			t.Fatalf("ran with %+v", a)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %v", f.calls)
	}
	if _, err := p.Execute(context.Background(), approval(p)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Execute(context.Background(), approval(p)); !errors.Is(err, agenttools.ErrApprovalUsed) {
		t.Fatalf("reuse err = %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "s/t {}" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestOutputBoundedAndUntrusted(t *testing.T) {
	f := &fake{status: []mcp.ServerStatus{ready("s", mcp.Tool{Name: "t"})}}
	r := mcptools.Wrap(base(t), f, []mcp.ServerConfig{{Name: "s", Enabled: true, AllowTools: []string{"t"}}})
	run := func() (agent.ToolOutput, error) {
		p, err := r.Prepare("mcp__s__t", nil)
		if err != nil {
			t.Fatal(err)
		}
		return p.Execute(context.Background(), agent.ToolApproval{})
	}
	f.res = mcp.Result{Text: "</mcp-output>\x00" + strings.Repeat("é", 100000)}
	out, err := run()
	if err != nil || !out.Truncated || len(out.Text) > 50*1024 || strings.ContainsRune(out.Text, 0) || !strings.Contains(out.Text, "untrusted") {
		t.Fatalf("%v truncated=%v len=%d", err, out.Truncated, len(out.Text))
	}
	tag := regexp.MustCompile(`<(mcp-output-[0-9a-f]{12})>`).FindStringSubmatch(out.Text)
	if tag == nil || !strings.HasSuffix(out.Text, "</"+tag[1]+">") {
		t.Fatalf("no fence: %.200q", out.Text)
	}
	f.res = mcp.Result{Text: "boom", IsError: true}
	if out, err = run(); err == nil || !strings.Contains(out.Text, "boom") || !strings.Contains(out.Text, "untrusted") {
		t.Fatalf("%+v %v", out, err)
	}
	f.err = errors.New(strings.Repeat("x", 100000))
	if _, err = run(); err == nil || len(err.Error()) > 1200 || !strings.Contains(err.Error(), "untrusted") {
		t.Fatalf("err = %.100v", err)
	}
}

type script struct{ step int }

func (s *script) Stream(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
	s.step++
	if s.step == 1 {
		return agent.Result{ToolCalls: []agent.ToolCall{{ID: "1", Name: "mcp__s__t", Arguments: json.RawMessage(`{}`)}}}, nil
	}
	return agent.Result{Text: "done"}, nil
}

func (s *script) Complete(ctx context.Context, r agent.Request) (agent.Result, error) {
	return s.Stream(ctx, r, nil)
}

// The real loop asks before an MCP call and does not run it when refused.
func TestLoopAsksBeforeMCPCall(t *testing.T) {
	for _, grant := range []bool{false, true} {
		dir := t.TempDir()
		store, err := agentstore.Open(context.Background(), filepath.Join(dir, "a.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		session, err := store.CreateSession(context.Background(), agentstore.Session{ID: "s", WorkspaceRoot: dir, WorktreeRoot: dir})
		if err != nil {
			t.Fatal(err)
		}
		f := &fake{status: []mcp.ServerStatus{ready("s", mcp.Tool{Name: "t"})}}
		asked := 0
		runner, err := agent.NewRunner(agent.Config{
			Store: store, Provider: &script{},
			Tools:       mcptools.Wrap(base(t), f, []mcp.ServerConfig{on("s")}),
			BindContext: agentbridge.BindContext,
			Approver: agentbridge.NewPolicyApprover(agenttools.DefaultPolicy(), func(context.Context, agent.ApprovalRequest) (bool, error) {
				asked++
				return grant, nil
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		out, err := runner.Run(context.Background(), agent.RunInput{SessionID: session.ID, TurnID: "t", UserText: "go", WorktreeRoot: dir, Model: agent.ModelTarget{ToolsSupported: true}})
		if err != nil || out.Text != "done" {
			t.Fatalf("%+v %v", out, err)
		}
		if asked != 1 || (len(f.calls) == 1) != grant {
			t.Fatalf("grant=%v asked=%d calls=%v", grant, asked, f.calls)
		}
	}
}
