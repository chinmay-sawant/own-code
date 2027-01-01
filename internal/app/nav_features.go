package app

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/lsp"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

// Code navigation actions offered by the editor context menu. Each acts on the
// symbol at the primary editor caret. The three share one floating panel
// (nav_view.go); requests run through the same async path as the other LSP
// features, and a reply for a closed or replaced panel is dropped.

type navKind int

const (
	navNone navKind = iota
	navPeek
	navCalls
	navImpls
)

const (
	navAsking       = "Asking the language server…"
	navNoServer     = "No language server is running for this file."
	navPeekContext  = 3   // lines shown above a peeked definition
	navPeekMaxLines = 400 // lines of a peeked definition that can be scrolled
)

// navPlace is a hit with the text of its line.
type navPlace struct {
	CallSite
	Text string
}

type navState struct {
	kind   navKind
	seq    int    // bumps on every open and close; older replies are stale
	root   string // workspace root the panel belongs to
	origin string // document that asked
	srv    *lspServer
	word   string
	note   string // loading, empty or unavailable message
	busy   bool
	offset int // first visible row

	// peek
	targets []CallSite
	target  int
	first   int // 0-based line of lines[0]
	lines   [][]segment

	// implementations
	places []navPlace

	// call hierarchy
	graph    *CallGraph
	expanded map[string]bool // by tree position, so one symbol can repeat
}

// CallGraph returns the graph behind the open call hierarchy, or nil. It grows
// as entries are expanded.
func (a *App) CallGraph() *CallGraph {
	if a.peek.kind != navCalls {
		return nil
	}

	return a.peek.graph
}

// openNav replaces the panel with an empty one of kind.
func (a *App) openNav(kind navKind, word, origin string) int {
	seq := a.peek.seq + 1
	a.peek = navState{kind: kind, seq: seq, root: a.ws.Root, origin: origin, word: word, note: navAsking, busy: true}

	return seq
}

// closeNav hides the panel. It reports whether one was open.
func (a *App) closeNav() bool {
	if a.peek.kind == navNone {
		return false
	}

	a.peek = navState{seq: a.peek.seq + 1}
	a.refresh()

	return true
}

func (a *App) navRedraw(ctx context.Context) error {
	a.refresh()

	return a.page.Redraw(ctx)
}

// navSettle ends the loading state with a message ("" for none).
func (a *App) navSettle(note string) {
	a.peek.busy, a.peek.note = false, note
}

// navAsk sends a caret request for the open panel. work gets the server
// connection; done runs on the app loop only while the same panel is open.
func (a *App) navAsk(m *lspManager, ld *lspDoc, seq int,
	work func(ctx context.Context, c *lsp.Client, uri string, pos lsp.Position) (any, error),
	done func(ctx context.Context, res any, err error),
) {
	a.peek.srv = ld.server
	line, col := a.editCaretLineCol()

	m.callDoc(ld, line, col, work, func(ctx context.Context, res any, err error, _ bool) bool {
		if seq != a.peek.seq {
			return false
		}

		done(ctx, res, err)

		return true
	})
}

// ---- peek definition ----

func (a *App) peekDefinition(ctx context.Context) error {
	doc, word, ok, err := a.lspPrelude(ctx, "Peek definition")
	if !ok {
		return err
	}

	seq := a.openNav(navPeek, word, doc.Path)

	m, ld := a.syncedDoc(doc.Path)
	if m == nil {
		a.peekLocal(navNoServer)

		return a.navRedraw(ctx)
	}

	a.navAsk(m, ld, seq, func(ctx context.Context, c *lsp.Client, uri string, pos lsp.Position) (any, error) {
		return c.Definition(ctx, uri, pos)
	}, func(_ context.Context, res any, err error) {
		locs, _ := res.([]lsp.Location)
		sites := m.navSites(locs)

		switch {
		case err != nil:
			a.peekLocal("The language server request failed: " + err.Error())
		case len(sites) == 0:
			a.peekLocal("The language server found no definition.")
		default:
			a.peekShow(sites, "")
		}
	})

	return a.navRedraw(ctx)
}

// peekLocal answers from the outline and the workspace symbol index, saying
// why the server was not used.
func (a *App) peekLocal(reason string) {
	word, path := a.peek.word, a.peek.origin

	var sites []CallSite

	add := func(path string, line int) {
		raw := a.navFileLines(path)
		col := 1

		if line >= 0 && line < len(raw) {
			if i := strings.Index(raw[line], word); i >= 0 {
				col = utf8.RuneCountInString(raw[line][:i]) + 1
			}
		}

		sites = append(sites, CallSite{Path: path, Line: line + 1, Col: col})
	}

	if doc := a.docs[path]; doc != nil {
		for _, row := range outlineFull(doc.Lang, a.navFileLines(path)) {
			if row.Name == word {
				add(path, row.Line)
			}
		}
	}

	if len(sites) == 0 {
		for _, sym := range a.definitionCandidates(word, path) {
			add(sym.Path, sym.Line)
		}
	}

	if len(sites) == 0 {
		a.navSettle(reason + fmt.Sprintf(" No definition of %q in the local symbol index either.", word))

		return
	}

	a.peekShow(sites, reason+" Showing a local index match.")
}

func (a *App) peekShow(sites []CallSite, note string) {
	a.peek.targets = sites
	a.navSettle(note)
	a.peekLoad(0)
}

// peekLoad reads and highlights target i.
func (a *App) peekLoad(i int) {
	n := &a.peek
	if i < 0 || i >= len(n.targets) {
		return
	}

	site := n.targets[i]
	n.target, n.lines, n.offset = i, nil, 0

	raw := a.navFileLines(site.Path)
	if site.Line > len(raw) {
		n.note = "Cannot read " + site.Path + "."

		return
	}

	for j := range raw {
		raw[j] = expandTabs(strings.TrimSuffix(raw[j], "\r"))
	}

	// Highlight from the top so block comments and strings are right.
	end := min(len(raw), site.Line-1+navPeekMaxLines)
	n.first = max(0, site.Line-1-navPeekContext)
	n.lines = tokenize(languageOf(site.Path), raw[:end])[n.first:]
}

// navFileLines returns the untouched lines (tabs kept, so positions from the
// server fit): the edit buffer, else the file on disk.
func (a *App) navFileLines(path string) []string {
	if a.edit != nil && a.edit.Path == path {
		return strings.Split(a.edit.Text(), "\n")
	}

	abs := a.lspAbsPath(path)
	if info, err := remote.Stat(abs); err == nil && !info.IsDir() && info.Size() <= maxEditableBytes {
		if data, err := remote.ReadFile(abs); err == nil && !isBinary(data) {
			return strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
		}
	}

	return a.lspFileLines(path, abs)
}

// ---- server positions ----

// navPlaceOf converts a server position into a call site plus its line. cache
// holds the lines already read for this reply.
func (m *lspManager) navPlaceOf(uri string, pos lsp.Position, cache map[string][]string) (navPlace, bool) {
	abs, err := lsp.PathFromURI(uri)
	if err != nil {
		return navPlace{}, false
	}

	path, inside := m.app.lspPathFor(abs)
	if !inside {
		if info, err := remote.Stat(abs); err != nil || info.IsDir() {
			return navPlace{}, false
		}
	}

	lines, ok := cache[path]
	if !ok {
		lines = m.app.navFileLines(path)
		cache[path] = lines
	}

	line := max(pos.Line, 0)
	raw := ""

	if line < len(lines) {
		raw = strings.TrimSuffix(lines[line], "\r")
	}

	return navPlace{
		CallSite: CallSite{Path: path, Line: line + 1, Col: lsp.RuneColFromPosition(raw, pos) + 1},
		Text:     strings.TrimSpace(expandTabs(raw)),
	}, true
}

func (m *lspManager) navSites(locs []lsp.Location) []CallSite {
	cache := map[string][]string{}

	var out []CallSite

	for _, loc := range locs {
		if p, ok := m.navPlaceOf(loc.URI, loc.Range.Start, cache); ok {
			out = append(out, p.CallSite)
		}
	}

	return out
}

// ---- implementations ----

type navImplReply struct {
	unsupported bool
	locs        []lsp.Location
}

func (a *App) findImplementations(ctx context.Context) error {
	doc, word, ok, err := a.lspPrelude(ctx, "Find implementations")
	if !ok {
		return err
	}

	seq := a.openNav(navImpls, word, doc.Path)

	m, ld := a.syncedDoc(doc.Path)
	if m == nil {
		a.navSettle(navNoServer)

		return a.navRedraw(ctx)
	}

	a.navAsk(m, ld, seq, func(ctx context.Context, c *lsp.Client, uri string, pos lsp.Position) (any, error) {
		if !c.SupportsImplementation() {
			return navImplReply{unsupported: true}, nil
		}

		locs, err := c.Implementation(ctx, uri, pos)

		return navImplReply{locs: locs}, err
	}, func(_ context.Context, res any, err error) {
		reply, _ := res.(navImplReply)
		cache := map[string][]string{}

		for _, loc := range reply.locs {
			if p, ok := m.navPlaceOf(loc.URI, loc.Range.Start, cache); ok {
				a.peek.places = append(a.peek.places, p)
			}
		}

		switch {
		case err != nil:
			a.navSettle("The language server request failed: " + err.Error())
		case reply.unsupported:
			a.navSettle("This language server does not support finding implementations.")
		case len(a.peek.places) == 0:
			a.navSettle(fmt.Sprintf("No implementations or implemented interfaces found for %q.", word))
		default:
			a.navSettle("")
		}
	})

	return a.navRedraw(ctx)
}

// ---- call hierarchy ----

type navPrepareReply struct {
	unsupported bool
	items       []lsp.CallHierarchyItem
}

func (a *App) showCallHierarchy(ctx context.Context) error {
	doc, word, ok, err := a.lspPrelude(ctx, "Call hierarchy")
	if !ok {
		return err
	}

	seq := a.openNav(navCalls, word, doc.Path)

	m, ld := a.syncedDoc(doc.Path)
	if m == nil {
		a.navSettle(navNoServer)

		return a.navRedraw(ctx)
	}

	a.navAsk(m, ld, seq, func(ctx context.Context, c *lsp.Client, uri string, pos lsp.Position) (any, error) {
		if !c.SupportsCallHierarchy() {
			return navPrepareReply{unsupported: true}, nil
		}

		items, err := c.PrepareCallHierarchy(ctx, uri, pos)

		return navPrepareReply{items: items}, err
	}, func(_ context.Context, res any, err error) {
		reply, _ := res.(navPrepareReply)

		var (
			root CallSymbol
			ok   bool
		)

		if len(reply.items) > 0 {
			root, ok = m.callSymbol(reply.items[0], map[string][]string{})
		}

		switch {
		case err != nil:
			a.navSettle("The language server request failed: " + err.Error())
		case reply.unsupported:
			a.navSettle("This language server does not support call hierarchy.")
		case !ok:
			a.navSettle(fmt.Sprintf("%q is not a function or method with a call hierarchy.", word))
		default:
			a.navSettle("")
			a.peek.graph = newCallGraph(root)
			a.peek.expanded = map[string]bool{}
			a.loadCalls(a.peek.graph.Root, CallIncoming)
			a.loadCalls(a.peek.graph.Root, CallOutgoing)
		}
	})

	return a.navRedraw(ctx)
}

// callSymbol converts a server item into a graph node.
func (m *lspManager) callSymbol(item lsp.CallHierarchyItem, cache map[string][]string) (CallSymbol, bool) {
	p, ok := m.navPlaceOf(item.URI, item.SelectionRange.Start, cache)

	return CallSymbol{Name: item.Name, Detail: item.Detail, Kind: item.Kind, CallSite: p.CallSite, item: item}, ok
}

// navCall is one neighbour of either direction as the server sent it.
type navCall struct {
	item   lsp.CallHierarchyItem
	ranges []lsp.Range
}

// loadCalls asks for the callers or callees of a node already in the graph.
func (a *App) loadCalls(id string, dir CallDirection) {
	g, m := a.peek.graph, a.lspm
	if g == nil || g.Symbol(id) == nil {
		return
	}

	if state, _ := g.State(id, dir); state == CallLoading || state == CallLoaded {
		return
	}

	var ld *lspDoc
	if m != nil {
		ld = m.docs[a.peek.origin]
	}

	if ld == nil || ld.server == nil {
		g.setState(id, dir, CallFailed, "The language server is no longer running.")

		return
	}

	g.setState(id, dir, CallLoading, "")

	a.peek.srv = ld.server
	seq, item := a.peek.seq, g.Symbol(id).item

	m.callServer(ld.server, ld.uri, func(ctx context.Context, c *lsp.Client, _ *lspSent) (any, error) {
		var out []navCall

		if dir == CallIncoming {
			calls, err := c.IncomingCalls(ctx, item)
			for _, call := range calls {
				out = append(out, navCall{call.From, call.FromRanges})
			}

			return out, err
		}

		calls, err := c.OutgoingCalls(ctx, item)
		for _, call := range calls {
			out = append(out, navCall{call.To, call.FromRanges})
		}

		return out, err
	}, func(_ context.Context, res any, err error) bool {
		if seq != a.peek.seq {
			return false
		}

		if err != nil {
			g.setState(id, dir, CallFailed, "The request failed: "+err.Error())

			return true
		}

		calls, _ := res.([]navCall)
		cache := map[string][]string{}

		for _, call := range calls {
			sym, ok := m.callSymbol(call.item, cache)
			if !ok {
				continue
			}

			other := g.addSymbol(sym)

			caller, callee := g.Symbol(id), other
			if dir == CallIncoming {
				caller, callee = other, g.Symbol(id)
			}

			// The ranges are in the caller's file.
			var sites []CallSite

			uri := lsp.URIFromPath(a.lspAbsPath(caller.Path))
			for _, r := range call.ranges {
				if p, ok := m.navPlaceOf(uri, r.Start, cache); ok {
					sites = append(sites, p.CallSite)
				}
			}

			g.addEdge(caller.ID, callee.ID, sites)
		}

		g.setState(id, dir, CallLoaded, "")

		return true
	})
}
