package app

import (
	"sort"
	"strconv"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

// The call graph behind the call hierarchy panel. It is a graph, not a tree:
// every function is one node however often it is reached, so cycles and shared
// callees stay single. The panel derives its tree from it; a graphical view can
// read Symbols and Edges directly. Nothing here knows about the UI, and it is
// only touched on the app loop.

// CallDirection selects the callers or the callees of a symbol.
type CallDirection int

const (
	CallIncoming CallDirection = iota // "Called By"
	CallOutgoing                      // "Calls"
)

// CallLoad is how far the neighbours of a symbol are known in one direction.
type CallLoad int

const (
	CallNotLoaded CallLoad = iota
	CallLoading
	CallLoaded
	CallFailed
)

// CallSite is a position in a file: Line is 1-based, Col a 1-based rune
// column. Path is a workspace path, or absolute outside the workspace.
type CallSite struct {
	Path string
	Line int
	Col  int
}

// CallSymbol is one function or method.
type CallSymbol struct {
	ID     string // stable within a graph: path:line:col of the name
	Name   string
	Detail string // server text, usually the package or signature
	Kind   int    // LSP SymbolKind
	CallSite

	item lsp.CallHierarchyItem // sent back to the server to expand
}

// CallEdge says Caller calls Callee. Sites are the call expressions, all in
// the caller's file.
type CallEdge struct {
	Caller string
	Callee string
	Sites  []CallSite
}

type callKey struct {
	id  string
	dir CallDirection
}

// CallGraph holds what has been loaded around Root so far.
type CallGraph struct {
	Root    string
	symbols map[string]*CallSymbol
	edges   map[[2]string]*CallEdge
	load    map[callKey]CallLoad
	errs    map[callKey]string
}

func newCallGraph(root CallSymbol) *CallGraph {
	g := &CallGraph{
		symbols: map[string]*CallSymbol{},
		edges:   map[[2]string]*CallEdge{},
		load:    map[callKey]CallLoad{},
		errs:    map[callKey]string{},
	}
	g.Root = g.addSymbol(root).ID

	return g
}

func callSymbolID(s CallSite) string {
	return s.Path + ":" + strconv.Itoa(s.Line) + ":" + strconv.Itoa(s.Col)
}

// addSymbol returns the existing node for the same position, else adds s.
func (g *CallGraph) addSymbol(s CallSymbol) *CallSymbol {
	s.ID = callSymbolID(s.CallSite)
	if old := g.symbols[s.ID]; old != nil {
		return old
	}

	g.symbols[s.ID] = &s

	return &s
}

// addEdge records a call; repeating it replaces the sites.
func (g *CallGraph) addEdge(caller, callee string, sites []CallSite) {
	g.edges[[2]string{caller, callee}] = &CallEdge{Caller: caller, Callee: callee, Sites: sites}
}

// Symbol returns the node with id, or nil.
func (g *CallGraph) Symbol(id string) *CallSymbol { return g.symbols[id] }

// Symbols returns every node, sorted by ID.
func (g *CallGraph) Symbols() []*CallSymbol {
	out := make([]*CallSymbol, 0, len(g.symbols))
	for _, s := range g.symbols {
		out = append(out, s)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	return out
}

// Edges returns every call, sorted by caller then callee.
func (g *CallGraph) Edges() []CallEdge {
	out := make([]CallEdge, 0, len(g.edges))
	for _, e := range g.edges {
		out = append(out, *e)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Caller != out[j].Caller {
			return out[i].Caller < out[j].Caller
		}

		return out[i].Callee < out[j].Callee
	})

	return out
}

// Neighbors returns the calls into (CallIncoming) or out of (CallOutgoing) id,
// ordered by the other end's name.
func (g *CallGraph) Neighbors(id string, dir CallDirection) []CallEdge {
	var out []CallEdge

	for _, e := range g.edges {
		if dir == CallIncoming && e.Callee == id || dir == CallOutgoing && e.Caller == id {
			out = append(out, *e)
		}
	}

	other := func(e CallEdge) *CallSymbol {
		if dir == CallIncoming {
			return g.symbols[e.Caller]
		}

		return g.symbols[e.Callee]
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := other(out[i]), other(out[j])
		if a.Name != b.Name {
			return a.Name < b.Name
		}

		return a.ID < b.ID
	})

	return out
}

// State reports whether the neighbours of id in dir are known, and the failure
// message when the request failed.
func (g *CallGraph) State(id string, dir CallDirection) (CallLoad, string) {
	k := callKey{id, dir}

	return g.load[k], g.errs[k]
}

func (g *CallGraph) setState(id string, dir CallDirection, s CallLoad, msg string) {
	k := callKey{id, dir}
	g.load[k], g.errs[k] = s, msg
}
